package agent

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The sandbox is this adapter's whole safety story: `-s read-only` must be on
// argv for EVERY request shape — fresh or resumed, with or without a caller
// tool list (which codex cannot express) — and nothing a caller passes can
// widen it. The prompt must never appear on argv (it rides stdin).
func TestCodexArgsAlwaysReadOnly(t *testing.T) {
	secret := "PROMPT WITH feeds and diffs"
	reqs := []Request{
		{Prompt: secret},
		{Prompt: secret, AllowedTools: []string{"Bash", "Write"}}, // cannot map — must not weaken the sandbox
		{Prompt: secret, MaxTurns: 999},
		{Prompt: secret, ResumeSessionID: "01a01929-ad92-7741-bbbd-b7034813be46"},
	}
	for _, req := range reqs {
		args, err := buildCodexArgs(req)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "-s read-only") {
			t.Errorf("args %q must carry -s read-only", joined)
		}
		if strings.Contains(joined, secret) {
			t.Errorf("prompt leaked onto argv: %q", joined)
		}
		if args[len(args)-1] != "-" {
			t.Errorf("argv must end with '-' (prompt from stdin): %q", joined)
		}
	}
}

// Options must precede the resume subcommand (the CLI rejects them after it),
// and a malformed session id — anything that could read as a flag — is an
// ERROR, never a silent drop: the continuation prompt carries no task, so a
// dropped resume would bill a fresh session for nothing.
func TestCodexArgsResume(t *testing.T) {
	args, err := buildCodexArgs(Request{Prompt: "p", ResumeSessionID: "01a01929-ad92-7741-bbbd-b7034813be46"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--skip-git-repo-check resume 01a01929-ad92-7741-bbbd-b7034813be46 -") {
		t.Fatalf("resume must follow the options and precede '-': %q", joined)
	}
	for _, bad := range []string{"--dangerously-bypass-approvals-and-sandbox", "-s", strings.Repeat("a", 129)} {
		if _, err := buildCodexArgs(Request{Prompt: "p", ResumeSessionID: bad}); err == nil {
			t.Errorf("malformed session id %q must be refused, not silently degraded to a fresh session", bad)
		}
	}
}

// Captured verbatim from codex-cli 0.148.0 (`codex exec --json -s read-only`):
// the two-message tool run. Asserts the final answer is the LAST agent
// message, the session id lands, the usage maps with input_tokens treated as
// INCLUDING the cached subset, and the event sequence carries init/tool/text.
func TestCodexParseStream(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"01a01929-ad92-7741-bbbd-b7034813be46"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"I’ll read both text files and combine their contents exactly as requested."}}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"rg --files -g '*.txt'\"","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"/bin/zsh -lc \"rg --files -g '*.txt'\"","aggregated_output":"a.txt\nb.txt\n","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"alpha+beta"}}
{"type":"turn.completed","usage":{"input_tokens":28890,"cached_input_tokens":24064,"cache_write_input_tokens":0,"output_tokens":216,"reasoning_output_tokens":61}}
`
	events := make(chan Event, 64)
	res, err := parseCodexStream(strings.NewReader(stream), events)
	close(events)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "alpha+beta" {
		t.Errorf("Text = %q, want the LAST agent message", res.Text)
	}
	if res.SessionID != "01a01929-ad92-7741-bbbd-b7034813be46" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if res.TokensIn != 28890-24064 || res.TokensCached != 24064 || res.TokensOut != 216 {
		t.Errorf("tokens = %d/%d/%d, want fresh=4826 cached=24064 out=216",
			res.TokensIn, res.TokensCached, res.TokensOut)
	}
	if res.CostUSD != 0 {
		t.Errorf("codex reports no dollars; CostUSD must stay 0 (got %v)", res.CostUSD)
	}
	if res.Model != "" {
		t.Errorf("no model in the stream; Model must stay unreported (got %q)", res.Model)
	}
	var types []EventType
	for e := range events {
		types = append(types, e.Type)
	}
	want := []EventType{EventInit, EventText, EventTool, EventText}
	if len(types) != len(want) {
		t.Fatalf("events = %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("events = %v, want %v", types, want)
		}
	}
}

// Captured verbatim from the bogus-model probe: a warning item, then a
// top-level error, then turn.failed. The failure surfaces as an error (not
// "no result text"), and a usage-limit refusal maps to the typed sentinel the
// engine pauses the queue on.
func TestCodexParseStreamTurnFailed(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"01a0192a-6afa-7f61-a178-2fee7fb1a63d"}
{"type":"item.completed","item":{"id":"item_0","type":"error","message":"Model metadata for ` + "`totally-bogus-model`" + ` not found. Defaulting to fallback metadata; this can degrade performance and cause issues."}}
{"type":"turn.started"}
{"type":"error","message":"{\"type\":\"error\",\"status\":400,\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The 'totally-bogus-model' model is not supported when using Codex with a ChatGPT account.\"}}"}
{"type":"turn.failed","error":{"message":"{\"type\":\"error\",\"status\":400,\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The 'totally-bogus-model' model is not supported when using Codex with a ChatGPT account.\"}}"}}
`
	events := make(chan Event, 64)
	_, err := parseCodexStream(strings.NewReader(stream), events)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("turn.failed must surface its message, got %v", err)
	}
	if errors.Is(err, ErrUsageLimit) {
		t.Fatalf("a model error is not a usage-limit refusal: %v", err)
	}

	if err := classifyCodexFailure("You've hit your usage limit. Try again later."); !errors.Is(err, ErrUsageLimit) {
		t.Fatalf("usage-limit message must map to ErrUsageLimit, got %v", err)
	}
}

// Only the ALLOWANCE pauses the queue. A rate limit is a transient 429 the
// retry-once handles; mapping it to ErrUsageLimit held every queued run until a
// manual Resume for a condition that clears in seconds.
func TestCodexClassifyFailure(t *testing.T) {
	if err := classifyCodexFailure("Rate limit exceeded, retry after 3s"); errors.Is(err, ErrUsageLimit) {
		t.Fatalf("a rate limit must not pause the queue: %v", err)
	}
	if err := classifyCodexFailure("Usage limit reached for this plan"); !errors.Is(err, ErrUsageLimit) {
		t.Fatalf("a usage limit must pause the queue: %v", err)
	}
	if err := classifyCodexFailure("model not supported"); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("an ordinary failure must carry its message: %v", err)
	}
}

// A usage-limit refusal that arrives only as a top-level error with the
// stream then dying (no turn.failed) must still classify as ErrUsageLimit —
// otherwise the queue wouldn't pause where the claude adapter's would.
func TestCodexParseStreamClassifiesDanglingError(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"01a0192a-6afa-7f61-a178-2fee7fb1a63d"}
{"type":"turn.started"}
{"type":"error","message":"You've hit your usage limit. Try again later."}
`
	events := make(chan Event, 64)
	_, err := parseCodexStream(strings.NewReader(stream), events)
	if !errors.Is(err, ErrUsageLimit) {
		t.Fatalf("dangling usage-limit error must map to ErrUsageLimit, got %v", err)
	}

	stream = `{"type":"thread.started","thread_id":"01a0192a-6afa-7f61-a178-2fee7fb1a63d"}
{"type":"turn.started"}
{"type":"error","message":"stream disconnected before completion"}
`
	events = make(chan Event, 64)
	_, err = parseCodexStream(strings.NewReader(stream), events)
	if err == nil || errors.Is(err, ErrUsageLimit) || !strings.Contains(err.Error(), "stream disconnected") {
		t.Fatalf("a generic dangling error must surface as-is, not pause the queue: %v", err)
	}

	// The preamble shape: codex emits an agent_message ("I'll read both
	// files…") BEFORE its commands, which sets res.Text — a fallback gated on
	// empty text would read the preamble as an answer and lose the usage-limit
	// classification (the queue never pauses, and on exit 0 the preamble would
	// reach the protocol parser as the run's output). The gate is "no turn
	// completed", not "no text".
	stream = `{"type":"thread.started","thread_id":"01a0192a-6afa-7f61-a178-2fee7fb1a63d"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"I'll read both text files and summarize them."}}
{"type":"error","message":"You've hit your usage limit. Try again later."}
`
	events = make(chan Event, 64)
	_, err = parseCodexStream(strings.NewReader(stream), events)
	if !errors.Is(err, ErrUsageLimit) {
		t.Fatalf("a dangling usage-limit error after a preamble must still classify, got %v", err)
	}

	// And the inverse: once a turn actually completed, a stray trailing error
	// event must not fail the run.
	stream = `{"type":"thread.started","thread_id":"01a0192a-6afa-7f61-a178-2fee7fb1a63d"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"the answer"}}
{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}
{"type":"error","message":"post-turn diagnostic noise"}
`
	events = make(chan Event, 64)
	res, err := parseCodexStream(strings.NewReader(stream), events)
	if err != nil || res.Text != "the answer" {
		t.Fatalf("a completed turn must survive a trailing error event: res=%q err=%v", res.Text, err)
	}
}

// The model comes from codex's own session rollout (the JSON stream never
// names it). Hermetic via CODEX_HOME; line shapes captured from a real 0.148.0
// rollout. A missing rollout, a reshaped line, or a malformed thread id all
// degrade to "" — "not reported", never a guess.
func TestCodexSessionModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	id := "01a01939-c7c7-78b0-ac12-b0f65584f021"
	dir := filepath.Join(home, "sessions", "2026", "08", "19")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := `{"timestamp":"2026-08-19T08:53:32.269Z","ordinal":0,"type":"session_meta","payload":{"session_id":"` + id + `","model_provider":"openai"}}
{"timestamp":"2026-08-19T08:53:32.300Z","ordinal":1,"type":"turn_context","payload":{"model":"gpt-5.6-terra","collaboration_mode":{"settings":{"model":"gpt-5.6-terra"}}}}
`
	path := filepath.Join(dir, "rollout-2026-08-19T10-53-32-"+id+".jsonl")
	if err := os.WriteFile(path, []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := codexSessionModel(id); got != "gpt-5.6-terra" {
		t.Errorf("model = %q, want gpt-5.6-terra", got)
	}
	if got := codexSessionModel("01a01939-0000-0000-0000-000000000000"); got != "" {
		t.Errorf("unknown thread must report no model, got %q", got)
	}
	if got := codexSessionModel("../../../etc/passwd"); got != "" {
		t.Errorf("malformed thread id must be refused, got %q", got)
	}
}

// The privacy tighten: codex writes 0644 rollouts embedding our full prompts,
// so the adapter narrows the sessions DIRECTORY to user-only after each run.
// A missing directory is silently fine (no codex run has happened).
func TestCodexTightenSessions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("asserts POSIX directory modes")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tightenCodexSessions()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Errorf("sessions dir = %o, want 0700", perm)
	}
	// Absent dir: must not error loudly (nothing to protect yet).
	t.Setenv("CODEX_HOME", filepath.Join(home, "nonexistent"))
	tightenCodexSessions()
}

// The model pin is an OPTION (-m), so it must precede any resume subcommand
// and the stdin marker; the same charset guard as the session id applies.
func TestCodexArgsModel(t *testing.T) {
	args, err := buildCodexArgs(Request{Prompt: "p", Model: "gpt-5-codex", ResumeSessionID: "01a01929-ad92-7741-bbbd-b7034813be46"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-m gpt-5-codex resume 01a01929-ad92-7741-bbbd-b7034813be46 -") {
		t.Fatalf("-m must sit with the options, before resume and '-': %q", joined)
	}
	plain, err := buildCodexArgs(Request{Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(plain, " "), " -m ") {
		t.Errorf("no pin must mean no -m: %v", plain)
	}
	for _, bad := range []string{"--dangerously-bypass-approvals-and-sandbox", "-s", "a b"} {
		if _, err := buildCodexArgs(Request{Prompt: "p", Model: bad}); err == nil {
			t.Errorf("malformed model %q must be refused, not put on argv", bad)
		}
	}
}

// The FULL argv, in order: options before the resume subcommand, "-" last.
func TestCodexArgsGolden(t *testing.T) {
	fresh, err := buildCodexArgs(Request{Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"exec", "--json", "-s", "read-only", "--skip-git-repo-check", "-"}; !reflect.DeepEqual(fresh, want) {
		t.Fatalf("fresh argv\n got %q\nwant %q", fresh, want)
	}
	resumed, err := buildCodexArgs(Request{Prompt: "p", Model: "gpt-5", ResumeSessionID: "thread-1"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"exec", "--json", "-s", "read-only", "--skip-git-repo-check", "-m", "gpt-5", "resume", "thread-1", "-"}; !reflect.DeepEqual(resumed, want) {
		t.Fatalf("resumed argv\n got %q\nwant %q", resumed, want)
	}
}
