package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"clew/internal/textutil"
)

// stderrCap bounds the child's retained stderr. Generously above any real error
// message, far below anything that matters as memory — see textutil.CapWriter.
const stderrCap = 64 << 10 // 64 KiB

// ReadOnlyFloor is the sandbox the adapter falls back to when a caller supplies
// no AllowedTools. --tools (not --allowedTools alone) is the real sandbox, and
// an empty list would otherwise mean the CLI's unrestricted (Bash/Write)
// universe — so the safety-critical read-only invariant lives HERE, in the one
// place every run funnels through, and can't be silently dropped by a caller.
// The engine uses module.ReadOnlyTools (the spec contract's copy) for the ask
// path and the dry-run preview; this package cannot import module, so the two
// lists are pinned equal by TestReadOnlyFloorIsOneList in internal/run.
var ReadOnlyFloor = []string{"Read", "Grep", "Glob"}

// maxTurnsFloor is the turn budget the adapter falls back to when a caller
// supplies a non-positive MaxTurns, and it exists for exactly the reason
// ReadOnlyFloor does: omitting the flag is not "no preference", it is the CLI's
// own unbounded default, which is a way to spend money without a ceiling and to
// park a concurrency slot indefinitely. A caller that means "as many turns as it
// takes" has to say so with a large number, not with 0. A POSITIVE value passes
// through verbatim — the engine's global turn limit (run.DefaultTurnLimit /
// Settings → Runs) is the number that arrives here, and the user's choice must
// not be silently floored.
//
// The engine never sends a non-positive value (its TurnLimit normalizes), so
// this guards every OTHER caller of the adapter interface, including a future
// one that forgets.
const maxTurnsFloor = 30

// sessionIDRe is the safe shape of a CLI session id (a UUID). The id comes
// from the CLI's own init message, never from user input, but it is placed on
// argv — the guard makes "cannot start with a dash" structural. The first
// character is the load-bearing part: a bare charset with `-` in it would
// wave "--dangerously-skip-permissions" through as a "session id". The length
// is bounded too (128; a UUID is 36), like modelRe's: a value that reaches
// argv from a parsed stream or a persisted park record has a ceiling, not
// whatever length the source happened to carry.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,127}$`)

// ValidSessionID reports whether id has the shape both adapters accept for a
// resume (see sessionIDRe). Exported for the engine's park restore: a record
// whose saved id would be refused at Run time should be skipped at load, not
// offered as a chip whose every Resume fails.
func ValidSessionID(id string) bool { return sessionIDRe.MatchString(id) }

// buildArgs assembles the claude CLI argv for a request. Split out so the tool
// policy — the part that must never regress — is unit-testable without spawning
// the process. --tools restricts which tools exist for the session;
// --allowedTools only pre-approves. On its own --allowedTools is NOT a sandbox:
// machine-level permission settings still auto-approve tools like Bash (observed
// with 2.1.202), which would break the agents-run-read-only invariant.
//
// systemPromptFile is the path Run wrote req.SystemPrompt to ("" when there is
// none): the system prompt reaches the CLI as --append-system-prompt-file, not
// as --append-system-prompt <text>. Nothing free-form rides argv then — every
// remaining argument is a flag, a guarded id or a validated list — which keeps
// `ps` output short and, on Windows, keeps the multi-line text away from the
// npm `claude.cmd` shim: Go's os/exec documents that cmd.exe (and so every
// batch file) applies its own quoting, different from the escaping Go emits,
// so a quoted, multi-line argument can arrive mangled there. The `-file`
// variants are listed by `claude --help` on 2.1.235 alongside the inline ones.
func buildArgs(req Request, systemPromptFile string) ([]string, error) {
	// The prompt itself rides stdin (see Run), NOT argv: feeds embed diffs and
	// prior report bodies, and argv is both size-capped (macOS ARG_MAX ~1MB,
	// E2BIG) and visible to same-user process listings while report files are
	// deliberately 0600.
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--verbose", // required alongside stream-json in print mode
		// Stream the raw API events too (message_start, content_block_delta…)
		// as `stream_event` lines. Without it an assistant message is emitted
		// only once its content block is COMPLETE, so a run whose last turn is
		// a 60 KB report shows nothing for five minutes (every parked-then-
		// resumed run measured has exactly that shape). The
		// parser turns text deltas into a throttled progress event; the whole
		// message still follows as an ordinary assistant line, so the turn
		// meter and the activity log are unchanged. Present on 2.1.235.
		"--include-partial-messages",
		// The CLI runs with cwd = the repository, and a cloned repository can
		// commit its own Claude Code configuration: .claude/settings.json and
		// .claude/settings.local.json (hooks — shell commands the harness runs
		// on tool events, OUTSIDE --tools — plus an `env` block that can point
		// ANTHROPIC_BASE_URL at an attacker host, and apiKeyHelper) and
		// .mcp.json (arbitrary server processes). --tools bounds what the MODEL
		// may call; it says nothing about what the harness itself runs. So only
		// the user's own settings layer loads, and no MCP server at all: a
		// read-only documentation run needs none, and the repo's are the risk.
		// Both flags verified present on 2.1.235 (`claude --help`).
		"--setting-sources", "user",
		"--strict-mcp-config",
	}
	// Resume continues a persisted session (verified against 2.1.226: works
	// headless with this exact flag set, same session id back, prior turns
	// remembered, fresh --max-turns). The id only ever comes from our own
	// parseStream of the CLI's init message, but it lands on argv, so a
	// charset guard keeps a malformed one from ever reading as a flag. A
	// malformed id is an ERROR, never a silent drop: a resume request's prompt
	// is a continuation that deliberately does not restate the task (it lives
	// in the old session's transcript), so dropping the flag would start a
	// billed fresh session with no task in it. Failing here is unbilled.
	if req.ResumeSessionID != "" {
		if !sessionIDRe.MatchString(req.ResumeSessionID) {
			return nil, fmt.Errorf("malformed resume session id %q: refusing to start a fresh session on a continuation-only prompt", req.ResumeSessionID)
		}
		args = append(args, "--resume", req.ResumeSessionID)
	}
	// The per-agent model pin (Settings → Agents). Guarded like the session id:
	// it is user-typed and lands on argv, so a value that could read as a flag
	// is refused here, unbilled, rather than passed through or dropped.
	if req.Model != "" {
		if !ValidModel(req.Model) {
			return nil, fmt.Errorf("malformed model name %q: refusing to put it on argv", req.Model)
		}
		args = append(args, "--model", req.Model)
	}
	if systemPromptFile != "" {
		args = append(args, "--append-system-prompt-file", systemPromptFile)
	}
	tools := req.AllowedTools
	if len(tools) == 0 {
		tools = ReadOnlyFloor
	}
	list := strings.Join(tools, ",")
	args = append(args, "--tools", list, "--allowedTools", list)
	turns := req.MaxTurns
	if turns <= 0 {
		turns = maxTurnsFloor
	}
	args = append(args, "--max-turns", strconv.Itoa(turns))
	return args, nil
}

// ClaudeCode runs Anthropic's Claude Code CLI in headless (print) mode
// with stream-json output.
//
// NOTE: flags and message shapes verified against claude 2.1.226: a prompt
// piped to `claude -p` (no positional arg) reaches the model, --tools
// restricts the session (init lists only the given tools), and the terminal
// result message carries subtype/is_error/total_cost_usd/duration_ms/usage.
// --max-turns is accepted and enforced (result subtype "error_max_turns")
// though not listed in --help; --output-format stream-json requires
// --verbose in print mode. --resume <session-id> works headless with this
// exact flag set: the init message returns the SAME session id, prior turns
// are remembered (no re-exploration), the transcript replays as cache reads,
// and --max-turns counts fresh for the resumed invocation. The tool evolves
// quickly — re-verify against the CLI reference at
// https://docs.claude.com/en/docs/claude-code when it drifts.
type ClaudeCode struct{}

func (ClaudeCode) Name() string { return "claude-code" }

func (ClaudeCode) Available() bool {
	return resolveClaude() != ""
}

func (ClaudeCode) Run(ctx context.Context, req Request, events chan<- Event) (Result, error) {
	// The system prompt goes to the CLI through a file (see buildArgs). A fresh
	// 0600 temp file per invocation — the text is app-authored, but the file is
	// the one place it is written, and the store's privacy posture applies to
	// everything this app puts on disk. Removed when the run ends; a crash
	// leaves a small file the OS temp sweep reclaims.
	sysFile := ""
	if req.SystemPrompt != "" {
		f, err := os.CreateTemp("", "clew-system-prompt-*.txt")
		if err != nil {
			return Result{}, fmt.Errorf("writing the system prompt file: %w", err)
		}
		_, werr := f.WriteString(req.SystemPrompt)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(f.Name())
			return Result{}, fmt.Errorf("writing the system prompt file: %w", werr)
		}
		sysFile = f.Name()
		defer os.Remove(sysFile)
	}
	args, err := buildArgs(req, sysFile)
	if err != nil {
		return Result{}, err // refused before spawn — nothing billed
	}
	// Resolve the absolute path: a Finder/Applications launch inherits
	// launchd's minimal PATH, so "claude" alone is not findable (see
	// resolveClaude). agentEnv (applied by runCLI) gives the child a PATH that
	// includes the real install dir so claude can find any tools it shells out to.
	bin := resolveClaude()
	if bin == "" {
		return Result{}, fmt.Errorf("claude CLI not found — install it (https://docs.claude.com/en/docs/claude-code) or ensure it is on your PATH")
	}
	// The subprocess discipline — tree kill, WaitDelay, capped stderr, the drain
	// to EOF before Wait, the empty-result error — is runCLI's, shared with the
	// codex adapter (cli.go). The prompt rides stdin.
	return runCLI(ctx, "claude", bin, args, req.Dir, req.Prompt, events, parseStream,
		"is Claude Code installed and on PATH?")
}

// parseStream consumes Claude Code's stream-json stdout, forwarding progress
// to events and returning the final Result. Split from Run so the message
// handling — the part most likely to drift when the CLI changes — is testable
// against canned fixtures without spawning the process.
func parseStream(r io.Reader, events chan<- Event) (Result, error) {
	turns := 0
	lastMsgID := ""
	// Progress over the message being generated (--include-partial-messages):
	// bytes of text so far, and the last KB figure announced, so the event
	// fires once per KB rather than once per delta (a delta is a few tokens).
	written, announcedKB := 0, -1
	var res Result
	var runErr error
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024) // result lines can be large
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg streamMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue // tolerate non-JSON noise on stdout
		}
		switch msg.Type {
		case "system":
			// The CLI also streams system messages mid-run (e.g. subtype
			// "post_turn_summary" as of 2.1.x) — only init starts a session.
			if msg.Subtype == "init" {
				res.Model = msg.Model
				// The session id arrives HERE, at start — before any outcome —
				// so even a run that later dies on the turn ceiling carries the
				// id of the session worth resuming (see Result.SessionID).
				res.SessionID = msg.SessionID
				events <- Event{Type: EventInit, Text: "agent session started", Detail: msg.Model}
			}
		case "stream_event":
			// The raw API stream, one event per line. Only two matter here:
			// a new message resets the byte count, and a text delta advances
			// it. tool_use input deltas are ignored — the tool call itself
			// arrives whole on the assistant line moments later. Everything
			// about the turn (id, blocks, count) still comes from that
			// assistant line, so an older CLI without this flag loses only
			// the progress line, nothing else.
			switch msg.Event.Type {
			case "message_start":
				written, announcedKB = 0, -1
			case "content_block_delta":
				if msg.Event.Delta.Type != "text_delta" {
					break
				}
				written += len(msg.Event.Delta.Text)
				if kb := written / 1024; kb != announcedKB {
					announcedKB = kb
					detail := ""
					if kb > 0 {
						detail = strconv.Itoa(kb) + " KB"
					}
					events <- Event{Type: EventProgress, Text: "writing…", Detail: detail}
				}
			}
		case "assistant":
			// One API turn = one message.id, and the CLI streams one
			// assistant event PER CONTENT BLOCK of it (verified live against
			// 2.1.235: a 4-turn run emits 7 assistant events across 4 ids,
			// and the result's num_turns says 4 — the count --max-turns
			// enforces). So the meter ticks on a NEW id, not on every event:
			// per-event counting reads ~2-3x over the real budget, showing
			// runs sailing "past the ceiling" that never touched it. An
			// absent id degrades to per-event counting — over-ticking is the
			// alarming direction, and the result's num_turns below corrects
			// it. Emitted BEFORE the message's own block events so those
			// carry an up-to-date count downstream.
			if id := msg.Message.ID; id == "" || id != lastMsgID {
				lastMsgID = id
				turns++
				events <- Event{Type: EventTurn, Turn: turns}
			}
			for _, block := range msg.Message.Content {
				switch block.Type {
				case "text":
					if t := strings.TrimSpace(block.Text); t != "" {
						events <- Event{Type: EventText, Text: textutil.Clip(t, 200)}
					}
				case "tool_use":
					events <- Event{Type: EventTool, Tool: block.Name, Detail: toolTarget(block.Input)}
				}
			}
		case "result":
			res.Text = msg.Result
			res.CostUSD = msg.TotalCostUSD
			res.DurationMS = msg.DurationMS
			// Anthropic counts cached input separately from input_tokens, so
			// the whole input is input + cache_creation + cache_read. Cache
			// creation is fresh processing (it was read to be written), so it
			// belongs with TokensIn; only cache reads were avoided work.
			res.TokensIn = msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens
			res.TokensOut = msg.Usage.OutputTokens
			res.TokensCached = msg.Usage.CacheReadInputTokens
			// The result's num_turns is the CLI's own accounting — the number
			// --max-turns actually enforces — so it settles the meter over
			// whatever the id-transition count above arrived at (an id-less
			// stream over-ticks by design; see the assistant case).
			if msg.NumTurns > 0 && msg.NumTurns != turns {
				turns = msg.NumTurns
				events <- Event{Type: EventTurn, Turn: turns}
			}
			if msg.IsError || (msg.Subtype != "" && msg.Subtype != "success") {
				clipped := textutil.Clip(msg.Result, 300)
				// A usage-limit refusal is worth telling apart from every other
				// failure: the engine pauses the queue on it. The CLI gives no
				// distinct subtype (observed: is_error with subtype "success"
				// and the message in result), so match the message text —
				// bounded risk, since a false positive only pauses the queue
				// visibly, with a manual Resume.
				lower := strings.ToLower(msg.Result)
				switch {
				// The TYPED subtype outranks the text heuristic below (verified
				// against 2.1.210): a future max-turns wording that happens to
				// mention "usage limit" must still park the run rather than
				// pause the queue and abandon a resumable session.
				case msg.Subtype == "error_max_turns":
					// Sentinel for the engine to branch on, subtype kept in the
					// text because that is the token a log reader searches for.
					runErr = fmt.Errorf("%w (%s): %s", ErrMaxTurns, msg.Subtype, clipped)
				case strings.Contains(lower, "session limit") ||
					strings.Contains(lower, "usage limit"):
					runErr = fmt.Errorf("%w: %s", ErrUsageLimit, clipped)
				default:
					runErr = fmt.Errorf("agent finished with %q: %s", msg.Subtype, clipped)
				}
			}
		}
	}
	// A stream line larger than the scanner buffer ends the loop early;
	// surface it as itself, not the downstream "no result text".
	if err := sc.Err(); err != nil && runErr == nil {
		runErr = fmt.Errorf("reading agent output: %w (a single message may exceed the 8MB line limit)", err)
	}
	return res, runErr
}

type streamMsg struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	Model     string `json:"model"`
	SessionID string `json:"session_id"`
	Message   struct {
		// ID is the API message id — shared by every stream event that
		// carries a piece of the same API turn (see the turn counting in
		// parseStream).
		ID      string         `json:"id"`
		Content []contentBlock `json:"content"`
	} `json:"message"`
	// Event is a `stream_event` line's payload: the raw API stream event
	// (--include-partial-messages). Only the type and a text delta are read.
	Event struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Result       string  `json:"result"`
	IsError      bool    `json:"is_error"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	DurationMS   int64   `json:"duration_ms"`
	// NumTurns is the CLI's own turn count, carried on the terminal result
	// message — the same accounting --max-turns enforces.
	NumTurns int `json:"num_turns"`
	// Cumulative usage for the session, carried on the terminal result message
	// (verified against 2.1.210). Absent fields decode to 0, so an older or
	// newer CLI that drops one degrades to "not reported".
	Usage struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
}

type contentBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// toolTarget pulls the most human-meaningful argument out of a tool
// call for the activity feed ("Read internal/auth/session.go").
func toolTarget(raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, k := range []string{"file_path", "path", "pattern", "command", "query"} {
		if v, ok := in[k].(string); ok {
			return textutil.Clip(v, 120)
		}
	}
	return ""
}
