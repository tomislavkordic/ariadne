package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"clew/internal/textutil"
)

// Codex runs OpenAI's Codex CLI headless (`codex exec --json`).
//
// NOTE: flags and event shapes verified against codex-cli 0.148.0 (ChatGPT
// subscription auth): a prompt piped to `codex exec ... -` reaches the model;
// options must precede the `resume` subcommand; `--json` emits JSONL events
// (thread.started{thread_id}, turn.started, item.started/item.completed with
// item.type agent_message|command_execution|error, turn.completed{usage},
// turn.failed{error}, top-level error{message}); `exec resume <thread_id> -`
// continues the session (same thread_id back, prior turns remembered, the
// replay lands as cached_input_tokens). Usage reports token counts only —
// input_tokens INCLUDES the cached_input_tokens subset — and never dollars,
// which is exactly the tokens-but-no-dollars adapter Result.CostUSD was
// shaped for: it stays 0 here, and every display treats 0 as "not reported".
// No model name appears in the JSON stream; it is recovered from codex's own
// session rollout file instead (codexSessionModel), degrading to "" — the
// model chip simply doesn't render — rather than guessing from config.
//
// Two contract points differ from the claude adapter, both structural to this
// CLI rather than choices:
//   - Tool policy: codex has no per-tool selection — its agent works through
//     sandboxed shell commands — so Request.AllowedTools cannot map onto it.
//     The clamp is the sandbox itself: `-s read-only` is ALWAYS on argv, not
//     a fallback a caller can widen (TestCodexArgsAlwaysReadOnly). Reads
//     only; no writes, no network.
//   - Turn budget: codex exec runs exactly one turn (one prompt → one agentic
//     loop) and exposes no turn-cap flag, so Request.MaxTurns cannot be
//     enforced and ErrMaxTurns is never returned — a run here is bounded by
//     the engine's wall-clock ceiling (max_run_minutes) and the spend cap,
//     not by turns. No EventTurn is emitted either: a meter pinned at 1 would
//     be noise, and 0 means "not reported" everywhere turns display.
//
// Repository-level instructions: codex reads the repository's own AGENTS.md
// as instructions when cwd is the repo, and nothing on argv disables that —
// the claude adapter's `--setting-sources user --strict-mcp-config` has no
// verified counterpart here (an upstream-documented `-c project_doc_max_bytes=0`
// override is unverified against a binary, so it is not passed) — so the only
// guard is SystemPrompt's data-vs-instructions boundary, prepended to the task
// over stdin.
type Codex struct{}

func (Codex) Name() string { return "codex" }

func (Codex) Available() bool { return resolveCodex() != "" }

// buildCodexArgs assembles the codex argv. Split out like buildArgs so the
// sandbox policy — the part that must never regress — is unit-testable
// without spawning the process.
func buildCodexArgs(req Request) ([]string, error) {
	args := []string{
		"exec",
		"--json",
		// The whole safety story for this adapter: the agent may only read.
		// Unconditional — there is no caller input that omits or widens it.
		"-s", "read-only",
		// The engine always points codex at a git repository, but the check
		// costs a refusal path we'd have to explain; reads are already bounded
		// by the sandbox, so running outside a repo is not a hazard here.
		"--skip-git-repo-check",
	}
	// The per-agent model pin, same guard as the claude adapter. An option, so
	// it goes here — before any `resume` subcommand (see below).
	if req.Model != "" {
		if !ValidModel(req.Model) {
			return nil, fmt.Errorf("malformed model name %q: refusing to put it on argv", req.Model)
		}
		args = append(args, "-m", req.Model)
	}
	// Options must precede the subcommand (verified: `-s` after `resume` is
	// rejected). The id only ever comes from our own parse of thread.started,
	// but it lands on argv, so the same charset guard the claude adapter uses
	// keeps a malformed one from ever reading as a flag or subcommand — and a
	// malformed id is an ERROR, never a silent drop, for the claude adapter's
	// reason: the continuation prompt carries no task, so a dropped resume
	// would bill a fresh session for nothing. Failing here is unbilled.
	if req.ResumeSessionID != "" {
		if !sessionIDRe.MatchString(req.ResumeSessionID) {
			return nil, fmt.Errorf("malformed resume session id %q: refusing to start a fresh session on a continuation-only prompt", req.ResumeSessionID)
		}
		args = append(args, "resume", req.ResumeSessionID)
	}
	// "-" = read the prompt from stdin. Same reasoning as the claude adapter:
	// feeds embed diffs and whole prior reports, and argv is size-capped and
	// world-visible in ps while report files are deliberately 0600.
	return append(args, "-"), nil
}

func (Codex) Run(ctx context.Context, req Request, events chan<- Event) (Result, error) {
	args, err := buildCodexArgs(req)
	if err != nil {
		return Result{}, err // refused before spawn — nothing billed
	}

	bin := resolveCodex()
	if bin == "" {
		return Result{}, fmt.Errorf("codex CLI not found — install it (npm install -g @openai/codex) or ensure it is on your PATH")
	}
	start := time.Now()
	// codex has no system-prompt flag, so the system prompt (the
	// data-vs-instructions boundary and the grounding disciplines — content
	// that must reach the model) is prepended to the task over stdin. A
	// leading position is the closest available approximation of a system
	// slot.
	prompt := req.Prompt
	if req.SystemPrompt != "" {
		prompt = req.SystemPrompt + "\n\n" + req.Prompt
	}
	// Tighten BEFORE the child starts too, not only after it exits: on a
	// machine where codex ran before Ariadne ever did, the sessions dir is
	// already 0755 with 0644 rollouts — the rollout THIS run writes (full
	// prompt: diffs, whole prior reports) would sit world-readable for the
	// run's whole multi-minute duration before the post-run tighten fired.
	// The post-run call still covers the dir codex creates on first ever use.
	tightenCodexSessions()
	// The subprocess discipline (tree kill, WaitDelay, capped stderr, drain
	// before Wait, empty-result error) is runCLI's, shared with the claude
	// adapter — see cli.go.
	res, runErr := runCLI(ctx, "codex", bin, args, req.Dir, prompt, events, parseCodexStream,
		"is the Codex CLI installed and on PATH?")
	// codex reports no duration; the invocation's wall time is the same
	// quantity the claude adapter's duration_ms measures.
	res.DurationMS = time.Since(start).Milliseconds()
	// The JSON stream never names the model, but codex's own session rollout
	// does — read the CLI's record rather than guessing from config (a profile
	// or -c override would make a config read lie). Best-effort: a missing or
	// reshaped rollout degrades to "" = "not reported", never a wrong claim.
	if res.Model == "" && res.SessionID != "" {
		res.Model = codexSessionModel(res.SessionID)
	}
	tightenCodexSessions()
	return res, runErr
}

// tightenCodexSessions narrows codex's session directory to user-only after a
// run. The rollouts codex writes there are 0644 and embed the FULL prompt we
// sent — feeds, repo diffs, whole prior reports — the same content class this
// app stores at 0600 precisely because it embeds code (see
// docs/invariants/16-storage-and-crash-safety.md); claude's equivalent
// transcripts already sit under a
// 0700 directory. Tightening the DIRECTORY covers every rollout, past and
// future, without touching codex's data. Best-effort: a failure is logged
// once and never fails the run that triggered it.
func tightenCodexSessions() {
	home := codexHome()
	if home == "" {
		return // no $CODEX_HOME and no resolvable home dir — never chmod a cwd-relative "sessions"
	}
	dir := filepath.Join(home, "sessions")
	if err := os.Chmod(dir, 0o700); err != nil && !os.IsNotExist(err) {
		codexChmodOnce.Do(func() {
			log.Printf("clew: could not restrict codex session transcripts (%s): %v", dir, err)
		})
	}
}

var codexChmodOnce sync.Once

// codexHome is codex's own data directory ($CODEX_HOME, default ~/.codex), or
// "" when it cannot be resolved to an ABSOLUTE path — both callers skip on ""
// rather than operate cwd-relative. A relative $CODEX_HOME is treated as
// unresolvable for the same reason: this process's cwd is not codex's, so
// chmod/glob against it would touch a "sessions" tree that has nothing to do
// with codex (under `wails dev`, one inside the repo).
func codexHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		if filepath.IsAbs(h) {
			return h
		}
		return ""
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(userHome, ".codex")
}

// codexSessionModel returns the model codex recorded in its session rollout
// (`$CODEX_HOME/sessions/YYYY/MM/DD/rollout-<ts>-<thread_id>.jsonl`, the
// `turn_context` line's payload.model — verified against codex-cli 0.148.0),
// or "" when anything about that is missing or reshaped. Bounded read
// (bounded-ingest invariant): the rollout embeds whole prompts, so the scan
// is capped in total bytes and per line, and stops at the first hit.
func codexSessionModel(threadID string) string {
	if !sessionIDRe.MatchString(threadID) {
		return ""
	}
	home := codexHome()
	if home == "" {
		return "" // never glob a cwd-relative sessions tree
	}
	matches, err := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+threadID+".jsonl"))
	if err != nil || len(matches) == 0 {
		return ""
	}
	f, err := os.Open(matches[len(matches)-1])
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 4<<20))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var line struct {
			Type    string `json:"type"`
			Payload struct {
				Model string `json:"model"`
			} `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		if line.Type == "turn_context" && line.Payload.Model != "" {
			return line.Payload.Model
		}
	}
	return ""
}

// parseCodexStream consumes `codex exec --json` JSONL, forwarding progress to
// events and returning the final Result. Split from Run so the message
// handling is testable against canned fixtures captured from the real CLI.
func parseCodexStream(r io.Reader, events chan<- Event) (Result, error) {
	var res Result
	var runErr error
	// A top-level error event usually precedes turn.failed with the same
	// message; kept as the fallback for a stream that dies without one.
	var pendingErr string
	// Whether any turn actually finished — the fallback's gate. res.Text is
	// NOT that gate: codex emits a preamble agent_message ("I'll read both
	// files…") before its commands, so text alone doesn't mean an answer.
	var turnCompleted bool
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg codexMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue // tolerate non-JSON noise on stdout
		}
		switch msg.Type {
		case "thread.started":
			// The session id arrives at start, before any outcome, so even a
			// failed run carries the id worth resuming (see Result.SessionID).
			res.SessionID = msg.ThreadID
			events <- Event{Type: EventInit, Text: "agent session started"}
		case "item.started":
			// The command's START is the activity line; its completion (exit
			// code, output) is deliberately not surfaced — under -s read-only a
			// failed command is the agent's problem to route around, and one
			// line per command keeps the feed at the claude adapter's density.
			if msg.Item.Type == "command_execution" {
				events <- Event{Type: EventTool, Tool: "shell", Detail: textutil.Clip(msg.Item.Command, 120)}
			}
		case "item.completed":
			switch msg.Item.Type {
			case "agent_message":
				// The final answer is the LAST agent message; earlier ones are
				// preamble ("I'll read both files...").
				res.Text = msg.Item.Text
				if t := strings.TrimSpace(msg.Item.Text); t != "" {
					events <- Event{Type: EventText, Text: textutil.Clip(t, 200)}
				}
			case "error":
				// Non-fatal in-stream diagnostics (e.g. unknown-model metadata
				// warnings); fatal ones arrive again as turn.failed.
				events <- Event{Type: EventError, Text: textutil.Clip(msg.Item.Message, 200)}
			}
		case "turn.completed":
			// input_tokens includes the cached subset (verified: 14429 total /
			// 9984 cached on a trivial prompt), unlike Anthropic's disjoint
			// fields — so fresh input is the difference. Accumulated rather
			// than assigned defensively; observed streams carry exactly one
			// turn.completed per exec.
			fresh := msg.Usage.InputTokens - msg.Usage.CachedInputTokens
			if fresh > 0 {
				res.TokensIn += fresh
			}
			res.TokensCached += msg.Usage.CachedInputTokens
			res.TokensOut += msg.Usage.OutputTokens
			turnCompleted = true
		case "turn.failed":
			m := msg.Error.Message
			if m == "" {
				m = pendingErr
			}
			runErr = classifyCodexFailure(m)
		case "error":
			pendingErr = msg.Message
		}
	}
	if err := sc.Err(); err != nil && runErr == nil {
		runErr = fmt.Errorf("reading agent output: %w (a single message may exceed the 8MB line limit)", err)
	}
	if runErr == nil && pendingErr != "" && !turnCompleted {
		// An error event with no turn.failed and no COMPLETED turn: the stream
		// died mid-turn. Gated on turnCompleted, not res.Text — a preamble
		// agent_message ("I'll read both files…") sets res.Text before any
		// command runs, and treating that as an answer would swallow a
		// usage-limit refusal (the queue never pauses; worse, exit 0 would
		// hand the preamble to the protocol parser as the run's output).
		// Classify like turn.failed first — a usage-limit refusal that arrives
		// only this way must still pause the queue — otherwise surface the
		// message rather than "no result text".
		if err := classifyCodexFailure(pendingErr); errors.Is(err, ErrUsageLimit) {
			runErr = err
		} else {
			runErr = fmt.Errorf("agent error: %s", textutil.Clip(pendingErr, 300))
		}
	}
	return res, runErr
}

// classifyCodexFailure maps a turn.failed message onto the Agent contract's
// typed errors. Like the claude adapter's usage-limit match this is a text
// heuristic with bounded risk: a false positive only pauses the queue
// visibly, with a manual Resume. ErrMaxTurns is deliberately absent — codex
// has no turn ceiling to hit.
//
// "usage limit" only — not "rate limit", which it once matched too: a rate
// limit is a transient 429 that clears in seconds and is what the engine's
// retry-once is for, while a usage limit is the account's allowance, gone
// until it resets. Pausing the whole queue until a manual Resume is right for
// the second and heavy for the first (TestCodexClassifyFailure).
func classifyCodexFailure(msg string) error {
	clipped := textutil.Clip(msg, 300)
	if strings.Contains(strings.ToLower(msg), "usage limit") {
		return fmt.Errorf("%w: %s", ErrUsageLimit, clipped)
	}
	return fmt.Errorf("agent turn failed: %s", clipped)
}

// codexMsg is the subset of `codex exec --json` events the adapter reads.
// Absent fields decode to 0/"", so a CLI that drops one degrades to "not
// reported" rather than failing the run.
type codexMsg struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"` // top-level error events
	Item     struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Command string `json:"command"`
		Message string `json:"message"`
	} `json:"item"`
	Usage struct {
		InputTokens       int64 `json:"input_tokens"`
		CachedInputTokens int64 `json:"cached_input_tokens"`
		OutputTokens      int64 `json:"output_tokens"`
	} `json:"usage"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// The codex binary is located by codexResolver (resolve.go): the same pin +
// detection logic as claude, one type for both adapters.
