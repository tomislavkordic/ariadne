package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The CLI reports a usage-limit refusal with is_error and the message in
// result — no distinct subtype (observed live: subtype stays "success"). The
// adapter must classify it as ErrUsageLimit so the engine can pause the queue
// instead of burning every queued run against the same wall; any other
// is_error result must NOT match, or a routine failure would freeze the queue.
func TestParseStreamClassifiesUsageLimit(t *testing.T) {
	_, _, err := collect(`{"type":"result","subtype":"success","is_error":true,` +
		`"result":"You've hit your session limit · resets 11pm (Europe/Sarajevo)"}`)
	if !errors.Is(err, ErrUsageLimit) {
		t.Fatalf("session-limit refusal not classified: %v", err)
	}

	_, _, err = collect(`{"type":"result","subtype":"error_max_turns","is_error":true,` +
		`"result":"stopped after reaching the turn limit"}`)
	if err == nil || errors.Is(err, ErrUsageLimit) {
		t.Fatalf("an ordinary failure must not classify as a usage limit: %v", err)
	}

	// The TYPED subtype outranks the text heuristic: a max-turns result whose
	// wording happens to mention the usage limit must still park the run
	// (ErrMaxTurns), not pause the queue and abandon a resumable session.
	_, _, err = collect(`{"type":"result","subtype":"error_max_turns","is_error":true,` +
		`"result":"stopped: usage limit for turns reached"}`)
	if !errors.Is(err, ErrMaxTurns) || errors.Is(err, ErrUsageLimit) {
		t.Fatalf("subtype must outrank the text heuristic: %v", err)
	}
}

// hasFlag reports whether args contains flag immediately followed by value.
func hasFlag(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

// Resume rides argv as --resume <id>, alongside the SAME clamps every fresh
// invocation gets — tools and turns are per-invocation, so a continuation
// cannot shed the read-only floor or the budget. A malformed id (anything
// outside a UUID's charset — in particular a leading dash, which argv would
// read as a flag) is an ERROR, never a silent drop: the continuation prompt
// deliberately does not restate the task, so dropping the flag would bill a
// fresh session for a prompt with no task in it.
func TestBuildArgsResume(t *testing.T) {
	args, err := buildArgs(Request{Prompt: "continue", ResumeSessionID: "9da2f9d1-ab55-4391-9f1f-8abdd7b09603", MaxTurns: 40}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasFlag(args, "--resume", "9da2f9d1-ab55-4391-9f1f-8abdd7b09603") {
		t.Errorf("want --resume <id>, got %v", args)
	}
	if !hasFlag(args, "--tools", "Read,Grep,Glob") || !hasFlag(args, "--max-turns", "40") {
		t.Errorf("a resumed invocation must keep the per-invocation clamps: %v", args)
	}
	// 128 characters is the ceiling (sessionIDRe): a UUID is 36, so the bound
	// is headroom, and one past it is refused like a bad charset.
	if _, err := buildArgs(Request{Prompt: "continue", ResumeSessionID: strings.Repeat("a", 128)}, ""); err != nil {
		t.Errorf("a 128-char session id is within the bound: %v", err)
	}
	for _, bad := range []string{"-rf", "--dangerously-skip-permissions", "a b", "x;y", strings.Repeat("a", 129)} {
		if _, err := buildArgs(Request{Prompt: "continue", ResumeSessionID: bad}, ""); err == nil {
			t.Errorf("malformed session id %q must be refused, not silently degraded to a fresh session", textutilClipForTest(bad))
		}
	}
}

// textutilClipForTest keeps a failure message readable when the offending id
// is the long one.
func textutilClipForTest(s string) string {
	if len(s) > 40 {
		return fmt.Sprintf("%s…(%d chars)", s[:40], len(s))
	}
	return s
}

// The session id arrives on the init message — before any outcome — so it is
// captured even when the run later dies (a turn-exhausted attempt's session is
// exactly the one worth resuming).
func TestParseStreamCapturesSessionID(t *testing.T) {
	res, _, err := collect(`{"type":"system","subtype":"init","model":"m1","session_id":"sess-abc"}` + "\n" +
		`{"type":"result","subtype":"success","result":"ok","total_cost_usd":0.01}`)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID != "sess-abc" {
		t.Errorf("SessionID = %q, want sess-abc", res.SessionID)
	}

	// And on the failing path: error_max_turns still carries the id.
	res, _, err = collect(`{"type":"system","subtype":"init","model":"m1","session_id":"sess-dead"}` + "\n" +
		`{"type":"result","subtype":"error_max_turns","is_error":true,"total_cost_usd":0.04}`)
	if !errors.Is(err, ErrMaxTurns) {
		t.Fatalf("want ErrMaxTurns, got %v", err)
	}
	if res.SessionID != "sess-dead" {
		t.Errorf("SessionID on the failed run = %q, want sess-dead — without it the engine cannot resume the attempt most worth resuming", res.SessionID)
	}
}

func TestBuildArgsAlwaysRestrictsTools(t *testing.T) {
	empty, err := buildArgs(Request{Prompt: "hi"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasFlag(empty, "--tools", "Read,Grep,Glob") {
		t.Errorf("empty AllowedTools: want --tools Read,Grep,Glob floor, got %v", empty)
	}
	if !hasFlag(empty, "--allowedTools", "Read,Grep,Glob") {
		t.Errorf("empty AllowedTools: want --allowedTools Read,Grep,Glob, got %v", empty)
	}
	custom, err := buildArgs(Request{Prompt: "hi", AllowedTools: []string{"Read"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasFlag(custom, "--tools", "Read") {
		t.Errorf("custom AllowedTools: want --tools Read, got %v", custom)
	}
}

// The turn budget must never depend on a caller passing a sensible number.
// Omitting --max-turns is not "no preference" — it hands the session the CLI's
// own unbounded default, which is a way to spend without a ceiling and to hold a
// concurrency slot indefinitely. So a non-positive MaxTurns floors rather than
// dropping the flag, exactly as an empty AllowedTools floors to read-only.
//
// This is the adapter-side floor; the number a real run carries is the
// engine's global limit (Engine.TurnLimit normalizes non-positive and clamps
// the ceiling), so this floor fires only for callers of the raw interface.
func TestBuildArgsAlwaysBoundsTurns(t *testing.T) {
	for _, turns := range []int{0, -1} {
		args, err := buildArgs(Request{Prompt: "hi", MaxTurns: turns}, "")
		if err != nil {
			t.Fatal(err)
		}
		if !hasFlag(args, "--max-turns", "30") {
			t.Errorf("MaxTurns=%d: want the %d-turn floor on argv, got %v", turns, maxTurnsFloor, args)
		}
	}
	if args, _ := buildArgs(Request{Prompt: "hi", MaxTurns: 5}, ""); !hasFlag(args, "--max-turns", "5") {
		t.Errorf("an explicit budget must pass through, got %v", args)
	}
}

// The prompt rides stdin, never argv: argv is size-capped (E2BIG) and visible
// to same-user process listings, while prompts embed diffs and report bodies.
func TestBuildArgsKeepsPromptOffArgv(t *testing.T) {
	prompt := "secret-diff-content"
	sys := "the system prompt text"
	args, err := buildArgs(Request{Prompt: prompt, SystemPrompt: sys}, "/tmp/sys.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range args {
		if strings.Contains(a, prompt) {
			t.Fatalf("prompt leaked into argv: %v", a)
		}
		// The system prompt travels as a FILE PATH, never as its text — nothing
		// free-form rides argv (buildArgs explains the Windows shim hazard).
		if strings.Contains(a, sys) {
			t.Fatalf("system prompt text leaked into argv: %v", a)
		}
	}
	if !hasFlag(args, "--append-system-prompt-file", "/tmp/sys.txt") {
		t.Fatalf("system prompt file not passed, got %v", args)
	}
}

// Truncation itself is tested in internal/textutil (Clip); the adapter just uses
// it. What matters here is that streamed text IS clipped rather than forwarded
// whole, so one enormous assistant message can't flood the activity feed.
func TestParseStreamClipsLongText(t *testing.T) {
	long := strings.Repeat("x", 1000)
	_, events, err := collect(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}` +
		"\n" + `{"type":"result","subtype":"success","result":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	// The assistant message emits its turn tick first, then the clipped text.
	if len(events) != 2 || events[0].Type != EventTurn || events[1].Type != EventText {
		t.Fatalf("events = %+v", events)
	}
	if n := utf8.RuneCountInString(events[1].Text); n > 201 { // 200 + ellipsis
		t.Errorf("streamed text not clipped: %d runes", n)
	}
}

// collect drives parseStream against a canned stream-json fixture, draining
// the event channel so the parser never blocks.
func collect(fixture string) (Result, []Event, error) {
	events := make(chan Event, 64)
	var got []Event
	done := make(chan struct{})
	go func() {
		for e := range events {
			got = append(got, e)
		}
		close(done)
	}()
	res, err := parseStream(strings.NewReader(fixture), events)
	close(events)
	<-done
	return res, got, err
}

func TestParseStreamHappyPath(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"system","subtype":"init","model":"claude-opus-4-8"}`,
		`{"type":"assistant","message":{"id":"msg_a","content":[{"type":"text","text":"looking into it"}]}}`,
		`{"type":"assistant","message":{"id":"msg_b","content":[{"type":"tool_use","name":"Read","input":{"file_path":"internal/api/api.go"}}]}}`,
		`garbage-not-json`, // tolerated
		`{"type":"result","subtype":"success","result":"# Report\nbody","total_cost_usd":0.05,"duration_ms":1234,"num_turns":2}`,
	}, "\n")

	res, events, err := collect(fixture)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Model != "claude-opus-4-8" || res.Text != "# Report\nbody" || res.CostUSD != 0.05 || res.DurationMS != 1234 {
		t.Fatalf("result = %+v", res)
	}
	// init → (turn 1) text → (turn 2) tool, in order: a NEW message id ticks
	// the turn meter BEFORE its content events, so the events that follow
	// carry an up-to-date count downstream. num_turns agrees (2), so the
	// result emits no correction.
	if len(events) != 5 ||
		events[0].Type != EventInit || events[0].Detail != "claude-opus-4-8" ||
		events[1].Type != EventTurn || events[1].Turn != 1 ||
		events[2].Type != EventText || events[2].Text != "looking into it" ||
		events[3].Type != EventTurn || events[3].Turn != 2 ||
		events[4].Type != EventTool || events[4].Tool != "Read" || events[4].Detail != "internal/api/api.go" {
		t.Fatalf("events = %+v", events)
	}
}

// The CLI streams one assistant event PER CONTENT BLOCK of an API turn, all
// sharing that turn's message.id, while --max-turns counts API turns (the
// result's num_turns) — observed live on 2.1.235: a 4-turn run emitted 7
// assistant events across 4 ids. Counting events instead of ids reads ~2-3x
// over the real budget, which presents as runs sailing past the turn limit
// without parking.
func TestParseStreamCountsTurnsByMessageID(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"assistant","message":{"id":"msg_a","content":[{"type":"text","text":"reading"}]}}`,
		`{"type":"assistant","message":{"id":"msg_a","content":[{"type":"tool_use","name":"Read","input":{"file_path":"go.mod"}}]}}`,
		`{"type":"assistant","message":{"id":"msg_b","content":[{"type":"text","text":"done"}]}}`,
		`{"type":"result","subtype":"success","result":"ok","num_turns":2}`,
	}, "\n")
	_, events, err := collect(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var ticks []int
	for _, e := range events {
		if e.Type == EventTurn {
			ticks = append(ticks, e.Turn)
		}
	}
	// One tick per id, none for msg_a's second block, no correction at the end.
	if len(ticks) != 2 || ticks[0] != 1 || ticks[1] != 2 {
		t.Fatalf("turn ticks = %v, want [1 2]", ticks)
	}

	// An id-less stream degrades to per-event counting (over-ticking is the
	// alarming direction, never the reassuring one) and the result's
	// num_turns — the enforced accounting — settles the meter.
	fixture = strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"a"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"b"}]}}`,
		`{"type":"result","subtype":"success","result":"ok","num_turns":1}`,
	}, "\n")
	_, events, err = collect(fixture)
	if err != nil {
		t.Fatal(err)
	}
	ticks = nil
	for _, e := range events {
		if e.Type == EventTurn {
			ticks = append(ticks, e.Turn)
		}
	}
	if len(ticks) != 3 || ticks[0] != 1 || ticks[1] != 2 || ticks[2] != 1 {
		t.Fatalf("turn ticks = %v, want [1 2 1] (two fallback ticks, then the num_turns correction)", ticks)
	}
}

// The terminal result message carries cumulative usage. Anthropic counts cached
// input separately, so the whole input is input+cache_creation+cache_read: cache
// creation was freshly processed (TokensIn), only cache reads were avoided work
// (TokensCached). Fixture fields copied from a real 2.1.210 result message.
func TestParseStreamReadsUsage(t *testing.T) {
	res, _, err := collect(`{"type":"result","subtype":"success","result":"ok",` +
		`"total_cost_usd":0.026,"duration_ms":2678,` +
		`"usage":{"input_tokens":2,"cache_creation_input_tokens":2458,` +
		`"cache_read_input_tokens":2800,"output_tokens":4}}`)
	if err != nil {
		t.Fatal(err)
	}
	if res.TokensIn != 2460 { // 2 fresh + 2458 written to cache
		t.Errorf("TokensIn = %d, want 2460 (input + cache_creation)", res.TokensIn)
	}
	if res.TokensOut != 4 {
		t.Errorf("TokensOut = %d, want 4", res.TokensOut)
	}
	if res.TokensCached != 2800 {
		t.Errorf("TokensCached = %d, want 2800 (cache_read)", res.TokensCached)
	}
	if res.DurationMS != 2678 || res.CostUSD != 0.026 {
		t.Errorf("cost/duration lost: %v / %v", res.CostUSD, res.DurationMS)
	}

	// A CLI that omits usage degrades to zeros — "not reported", not an error.
	res, _, err = collect(`{"type":"result","subtype":"success","result":"ok"}`)
	if err != nil {
		t.Fatal(err)
	}
	if res.TokensIn != 0 || res.TokensOut != 0 || res.TokensCached != 0 {
		t.Errorf("missing usage should decode to zeros, got %+v", res)
	}
}

func TestParseStreamResultErrors(t *testing.T) {
	// is_error=true. Exhausting the turn budget must be TYPED, not just worded:
	// the engine branches on it to escalate the budget instead of repeating an
	// attempt that would hit the same ceiling and bill twice for nothing. The
	// subtype stays in the message because that is what a log reader greps.
	_, _, err := collect(`{"type":"result","subtype":"error_max_turns","result":"hit the turn limit","is_error":true}`)
	if !errors.Is(err, ErrMaxTurns) {
		t.Errorf("is_error result: got err %v, want it to wrap ErrMaxTurns", err)
	}
	if err == nil || !strings.Contains(err.Error(), "error_max_turns") {
		t.Errorf("is_error result: got err %v, want one mentioning error_max_turns", err)
	}
	// Non-"success" subtype, even without is_error.
	if _, _, err := collect(`{"type":"result","subtype":"error_during_execution","result":"boom"}`); err == nil {
		t.Error("non-success subtype should be an error")
	}
	// Clean success is not an error.
	if _, _, err := collect(`{"type":"result","subtype":"success","result":"ok"}`); err != nil {
		t.Errorf("success result should not error: %v", err)
	}
}

// Only the init system message starts a session; the CLI's mid-run system
// messages (e.g. post_turn_summary) must not overwrite the model or re-init.
func TestParseStreamIgnoresMidRunSystem(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"system","subtype":"init","model":"claude-opus-4-8"}`,
		`{"type":"system","subtype":"post_turn_summary","model":"something-else"}`,
		`{"type":"result","subtype":"success","result":"done"}`,
	}, "\n")
	res, events, err := collect(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if res.Model != "claude-opus-4-8" {
		t.Errorf("model = %q, want the init model unchanged", res.Model)
	}
	inits := 0
	for _, e := range events {
		if e.Type == EventInit {
			inits++
		}
	}
	if inits != 1 {
		t.Errorf("got %d init events, want exactly 1", inits)
	}
}

// An oversized stream line must not WEDGE the run.
//
// parseStream stops early when a single line exceeds its 8MB scanner limit, and
// stdout is then left unread. Anything the child writes after that fills the pipe
// buffer and parks it in write(2) — so cmd.Wait blocks, and nothing necessarily
// rescues it: WaitDelay bounds post-exit and post-cancel I/O (the child has
// neither exited nor been canceled), and with max_run_minutes=0 there is no
// deadline either. The run would hold its concurrency slot indefinitely because a
// repository emitted one enormous tool result.
//
// So Run drains the remainder to io.Discard before Wait. The real assertion here
// is that Run RETURNS at all; that it returns the line-limit error rather than
// the downstream "no result text" is the second half of the same contract.
func TestRunDoesNotWedgeOnAnOversizedLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("drives a /bin/sh fake binary")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-claude.sh")
	// One line past the 8MB limit, then MORE than a pipe buffer's worth (macOS is
	// typically 64KB) so an undrained stdout genuinely blocks this child rather
	// than fitting in the kernel buffer and hiding the bug.
	script := `#!/bin/sh
printf '{"type":"system","subtype":"init","model":"fake"}\n'
head -c 9000000 /dev/zero | tr '\0' 'x'
printf '\n'
i=0
while [ $i -lt 40 ]; do
  head -c 65536 /dev/zero | tr '\0' 'y'
  printf '\n'
  i=$((i + 1))
done
printf '{"type":"result","subtype":"success","result":"done","total_cost_usd":0.01}\n'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	SetClaudePath(fake)
	t.Cleanup(func() { SetClaudePath("") }) // package-level override

	events := make(chan Event, 256)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for range events {
		}
	}()

	type outcome struct {
		res Result
		err error
	}
	got := make(chan outcome, 1)
	go func() {
		// t.Context() so a WEDGED child is killed when the test ends rather than
		// outliving the suite — the failure below must not leak a process.
		res, err := ClaudeCode{}.Run(t.Context(), Request{Dir: dir, Prompt: "hi"}, events)
		close(events)
		got <- outcome{res, err}
	}()

	select {
	case o := <-got:
		<-drained
		if o.err == nil {
			t.Fatal("want the oversized-line error, got nil")
		}
		if !strings.Contains(o.err.Error(), "8MB line limit") {
			t.Errorf("the failure must surface as itself, got: %v", o.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return: stdout was left undrained, so cmd.Wait is blocked on a child parked in write(2)")
	}
}

// TestBuildArgsNeutralizesRepoConfig pins the OTHER half of the read-only
// invariant: --tools bounds the model, but the CLI also reads configuration from
// its working directory — the cloned repo — and that configuration can run shell
// hooks and redirect the API endpoint. Only the user's settings layer may load,
// and no MCP server may come from anywhere but our (absent) --mcp-config.
func TestBuildArgsNeutralizesRepoConfig(t *testing.T) {
	for _, req := range []Request{
		{Prompt: "hi"},
		{Prompt: "hi", ResumeSessionID: "0123abcd-0123-4abc-8abc-0123456789ab"},
	} {
		args, err := buildArgs(req, "")
		if err != nil {
			t.Fatal(err)
		}
		if !hasFlag(args, "--setting-sources", "user") {
			t.Errorf("want --setting-sources user (repo .claude/settings*.json must not load), got %v", args)
		}
		strict := false
		for _, a := range args {
			if a == "--strict-mcp-config" {
				strict = true
			}
		}
		if !strict {
			t.Errorf("want --strict-mcp-config (repo .mcp.json must not load), got %v", args)
		}
		for _, a := range args {
			if a == "--mcp-config" {
				t.Errorf("no --mcp-config should be passed: with --strict-mcp-config that means NO servers, got %v", args)
			}
		}
	}
}

// The per-agent model pin reaches argv as --model, and only when it is a plain
// model id: it is user-typed, so a value that could read as a flag is refused
// (unbilled) rather than passed through or silently dropped.
func TestBuildArgsModel(t *testing.T) {
	args, err := buildArgs(Request{Prompt: "p", Model: "claude-sonnet-4-5", MaxTurns: 40}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasFlag(args, "--model", "claude-sonnet-4-5") {
		t.Errorf("want --model <id>, got %v", args)
	}
	plain, err := buildArgs(Request{Prompt: "p", MaxTurns: 40}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range plain {
		if a == "--model" {
			t.Errorf("no pin must mean no --model flag (the CLI's own default): %v", plain)
		}
	}
	for _, bad := range []string{"-rf", "--dangerously-skip-permissions", "a b", "x;y", "opus\n"} {
		if _, err := buildArgs(Request{Prompt: "p", Model: bad}, ""); err == nil {
			t.Errorf("malformed model %q must be refused, not put on argv", bad)
		}
	}
	// The bracketed effort suffix the CLI itself reports is a legal pin.
	if _, err := buildArgs(Request{Prompt: "p", Model: "opus[1m]"}, ""); err != nil {
		t.Errorf("opus[1m] should be a valid model id: %v", err)
	}
}

// --include-partial-messages streams the raw API events; the parser turns text
// deltas into a progress event once per KB — so a long final write is visible —
// while the turn meter and the text/tool events still come from the whole
// assistant line that follows (nothing is counted twice).
func TestParseStreamProgressFromPartialMessages(t *testing.T) {
	chunk := strings.Repeat("x", 600)
	fixture := strings.Join([]string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_a"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + chunk + `"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + chunk + `"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"file_path\":"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
		`{"type":"assistant","message":{"id":"msg_a","content":[{"type":"text","text":"the report"}]}}`,
		`{"type":"result","subtype":"success","result":"ok","num_turns":1}`,
	}, "\n")
	_, events, err := collect(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var progress []string
	var ticks []int
	texts := 0
	for _, e := range events {
		switch e.Type {
		case EventProgress:
			progress = append(progress, e.Text+"|"+e.Detail)
		case EventTurn:
			ticks = append(ticks, e.Turn)
		case EventText:
			texts++
		}
	}
	// First delta announces at once (under a KB, no size), the second crosses
	// 1 KB; the tool-input delta announces nothing.
	if len(progress) != 2 || progress[0] != "writing…|" || progress[1] != "writing…|1 KB" {
		t.Fatalf("progress events = %v, want [writing…| writing…|1 KB]", progress)
	}
	if len(ticks) != 1 || ticks[0] != 1 {
		t.Fatalf("turn ticks = %v, want [1] — deltas must not tick the meter", ticks)
	}
	if texts != 1 {
		t.Fatalf("text events = %d, want 1 — deltas must not duplicate the assistant text", texts)
	}
}

func TestBuildArgsIncludesPartialMessages(t *testing.T) {
	for _, req := range []Request{
		{Prompt: "hi"},
		{Prompt: "hi", ResumeSessionID: "0123abcd-0123-4abc-8abc-0123456789ab"},
	} {
		args, err := buildArgs(req, "")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, a := range args {
			if a == "--include-partial-messages" {
				found = true
			}
		}
		if !found {
			t.Errorf("want --include-partial-messages (the progress line depends on it), got %v", args)
		}
	}
}

// The FULL argv, in order — the substring checks above each pin one flag, so
// dropping --verbose (which stream-json requires) or --append-system-prompt-file
// passed every one of them.
func TestBuildArgsGolden(t *testing.T) {
	fresh, err := buildArgs(Request{Prompt: "p", SystemPrompt: "sys", AllowedTools: []string{"Read", "Grep"}, MaxTurns: 40}, "/tmp/sys.txt")
	if err != nil {
		t.Fatal(err)
	}
	wantFresh := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--setting-sources", "user", "--strict-mcp-config",
		"--append-system-prompt-file", "/tmp/sys.txt",
		"--tools", "Read,Grep", "--allowedTools", "Read,Grep",
		"--max-turns", "40",
	}
	if !reflect.DeepEqual(fresh, wantFresh) {
		t.Fatalf("fresh argv\n got %q\nwant %q", fresh, wantFresh)
	}
	resumed, err := buildArgs(Request{Prompt: "p", ResumeSessionID: "sess-1", Model: "claude-sonnet-4-5", MaxTurns: 7}, "")
	if err != nil {
		t.Fatal(err)
	}
	wantResumed := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--setting-sources", "user", "--strict-mcp-config",
		"--resume", "sess-1", "--model", "claude-sonnet-4-5",
		"--tools", "Read,Grep,Glob", "--allowedTools", "Read,Grep,Glob",
		"--max-turns", "7",
	}
	if !reflect.DeepEqual(resumed, wantResumed) {
		t.Fatalf("resumed argv\n got %q\nwant %q", resumed, wantResumed)
	}
}

// A child whose output the parser has abandoned is killed, not waited for:
// once parse returns an error nothing the child emits can become a result,
// so a child that keeps running only bills. Here the child sleeps for 30s
// after the oversized line; Run must return the parser's own error long
// before that sleep ends — the drain to EOF runs against a killed tree.
func TestRunCancelsChildAfterParserAbort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("drives a /bin/sh fake binary")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-claude.sh")
	script := `#!/bin/sh
printf '{"type":"system","subtype":"init","model":"fake"}\n'
head -c 9000000 /dev/zero | tr '\0' 'x'
printf '\n'
sleep 30
printf '{"type":"result","subtype":"success","result":"done","total_cost_usd":0.01}\n'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	SetClaudePath(fake)
	t.Cleanup(func() { SetClaudePath("") })

	events := make(chan Event, 256)
	go func() {
		for range events {
		}
	}()
	start := time.Now()
	_, err := ClaudeCode{}.Run(t.Context(), Request{Dir: dir, Prompt: "hi"}, events)
	close(events)
	took := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "8MB line limit") {
		t.Fatalf("want the parser's own error, got %v", err)
	}
	if took > 10*time.Second {
		t.Fatalf("Run took %v: the child was left running after the parser gave up", took)
	}
}
