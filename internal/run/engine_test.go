package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"clew/internal/agent"
	"clew/internal/module"
	"clew/internal/project"
	"clew/internal/report"
)

// stubAgent is the canned-output agent.Agent from the conventions: it
// exercises the engine — feeds, prompt render, protocol parse, retry,
// persistence, events — without spawning a CLI or burning tokens.
type stubAgent struct {
	mu      sync.Mutex
	outputs []string // successive Run results; last one repeats
	calls   int
	prompts []string
	tools   [][]string // AllowedTools of each Run, to assert the read-only floor
	turns   []int      // MaxTurns of each Run, to assert the budget and its escalation
	block   bool       // if set, Run blocks until ctx is canceled
	costUSD float64    // per-invocation cost; 0 means the default below
	onRun   func()     // if set, called during Run — simulates work happening WHILE the agent runs
	errs    []error    // per-call error, by call index; nil (success) past the end
	// sessionID is returned on EVERY Result, success or error — mirroring the
	// real adapter, where the id arrives at session start before any outcome.
	// resumes records each call's Request.ResumeSessionID.
	sessionID string
	resumes   []string
	// models records each call's Request.Model (the per-agent pin).
	models []string
	// emitTurns, when set, emits that many EventTurn events per Run — the
	// adapter's turn meter, for the tests that assert it reaches run:event.
	emitTurns int
}

func (s *stubAgent) Name() string    { return "stub" }
func (s *stubAgent) Available() bool { return true }

func (s *stubAgent) Run(ctx context.Context, req agent.Request, events chan<- agent.Event) (agent.Result, error) {
	s.mu.Lock()
	s.calls++
	s.prompts = append(s.prompts, req.Prompt)
	s.tools = append(s.tools, append([]string(nil), req.AllowedTools...))
	s.turns = append(s.turns, req.MaxTurns)
	s.resumes = append(s.resumes, req.ResumeSessionID)
	s.models = append(s.models, req.Model)
	// call indexes errs (documented: BY CALL INDEX); i is the outputs index,
	// clamped to repeat the last output. They diverge once outputs is shorter
	// than the call count — and an errs-only stub (no outputs) clamps i to -1,
	// which must never reach the errs lookup below: that read happens inside
	// the mutex, and a panic there escapes Run with the lock still held (the
	// engine CONTAINS the panic, so nothing crashes — the next snapshot call
	// just deadlocks, which is far harder to read than this comment).
	call := s.calls - 1
	i := call
	if i >= len(s.outputs) {
		i = len(s.outputs) - 1
	}
	out := ""
	if i >= 0 {
		out = s.outputs[i]
	}
	s.mu.Unlock()
	if s.onRun != nil {
		s.onRun()
	}
	if s.block {
		<-ctx.Done()
		return agent.Result{}, ctx.Err()
	}
	cost := s.costUSD
	if cost == 0 {
		cost = 0.01 // the long-standing default every other test asserts against
	}
	for i := 1; i <= s.emitTurns; i++ {
		events <- agent.Event{Type: agent.EventTurn, Turn: i}
	}
	events <- agent.Event{Type: agent.EventText, Text: "stub working"}
	var callErr error
	s.mu.Lock()
	if call < len(s.errs) {
		callErr = s.errs[call]
	}
	s.mu.Unlock()
	if callErr != nil {
		// A refused attempt bills nothing, like the real usage-limit refusal —
		// but it still carries the session id, which arrives before any outcome.
		return agent.Result{SessionID: s.sessionID}, callErr
	}
	return agent.Result{
		Text: out, CostUSD: cost, DurationMS: stubDurationMS, Model: "stub-model-1",
		TokensIn: stubTokensIn, TokensOut: stubTokensOut, TokensCached: stubTokensCached,
		SessionID: s.sessionID,
	}, nil
}

// Usage the stub reports per invocation. The token counts are deliberately ODD
// so the multi-report split (architecture stores two) does NOT divide evenly — plain
// integer division would drop a token per field and the summing assertion in
// TestEngineStoresUsage would catch it.
const (
	stubDurationMS   = 5
	stubTokensIn     = 1001
	stubTokensOut    = 201
	stubTokensCached = 401
)

func (s *stubAgent) snapshot() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, append([]string(nil), s.prompts...)
}

func (s *stubAgent) turnsSnapshot() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.turns...)
}

func (s *stubAgent) resumesSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.resumes...)
}

func (s *stubAgent) toolsSnapshot() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.tools...)
}

// eventLog captures engine emissions and lets tests wait for a run's
// terminal event instead of sleeping. It records both run (Status) and
// Q&A (AskStatus) payloads.
type eventLog struct {
	mu     sync.Mutex
	events []struct {
		name string
		st   Status
		ask  AskStatus
	}
}

func (l *eventLog) emit(name string, data any) {
	rec := struct {
		name string
		st   Status
		ask  AskStatus
	}{name: name}
	switch v := data.(type) {
	case Status:
		rec.st = v
	case AskStatus:
		rec.ask = v
	}
	l.mu.Lock()
	l.events = append(l.events, rec)
	l.mu.Unlock()
}

// waitFor blocks until an event with the given name has been emitted (payload
// ignored — queue:* events carry QueueState, which the recorder doesn't keep).
func (l *eventLog) waitFor(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		for _, ev := range l.events {
			if ev.name == name {
				l.mu.Unlock()
				return
			}
		}
		l.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("event %q never emitted", name)
}

// waitRunEvent blocks until a specific run emits a specific event. Used to
// sequence a test on a run actually HOLDING the semaphore slot (run:started)
// rather than on enqueue order, which the semaphore does not preserve.
func (l *eventLog) waitRunEvent(t *testing.T, runID, name string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range l.names(runID) {
			if n == name {
				return
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("run %s never emitted %s", runID, name)
}

func (l *eventLog) waitTerminal(t *testing.T, runID string) (string, Status) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		for _, e := range l.events {
			if e.st.RunID == runID && (e.name == "run:done" || e.name == "run:error") {
				l.mu.Unlock()
				return e.name, e.st
			}
		}
		l.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no terminal event for %s", runID)
	return "", Status{}
}

// waitForRun blocks until the named event lands for runID — the park tests
// wait on run:paused, which is not terminal.
func (l *eventLog) waitForRun(t *testing.T, name, runID string) Status {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		for _, e := range l.events {
			if e.st.RunID == runID && e.name == name {
				l.mu.Unlock()
				return e.st
			}
		}
		l.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s event for %s", name, runID)
	return Status{}
}

func (l *eventLog) names(runID string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, e := range l.events {
		if e.st.RunID == runID {
			out = append(out, e.name)
		}
	}
	return out
}

func (l *eventLog) waitAskTerminal(t *testing.T, askID string) (string, AskStatus) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		for _, e := range l.events {
			if e.ask.AskID == askID && (e.name == "ask:done" || e.name == "ask:error") {
				l.mu.Unlock()
				return e.name, e.ask
			}
		}
		l.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no terminal ask event for %s", askID)
	return "", AskStatus{}
}

// newTestRepo creates a real git repo with two commits and returns its
// path plus both commit subjects.
func newTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first commit")
	os.WriteFile(filepath.Join(dir, "b.go"), []byte("package a\n\nfunc B() {}\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "second commit adds B")
	return dir
}

// newHarness isolates ~/.clew under a temp HOME and wires a full
// engine around the stub agent.
func newHarness(t *testing.T, stub *stubAgent, concurrency int) (*Engine, *eventLog, *report.Store, project.Project) {
	t.Helper()
	return newHarnessAgent(t, stub, concurrency, 0)
}

// newHarnessSpend is newHarness with an explicit session spend ceiling
// (0 = none), for the spend-cap test.
func newHarnessSpend(t *testing.T, stub *stubAgent, concurrency int, spendCap float64) (*Engine, *eventLog, *report.Store, project.Project) {
	t.Helper()
	return newHarnessFull(t, stub, concurrency, 0, spendCap)
}

// newHarnessAgent is newHarness for any agent.Agent and an explicit wall-clock
// ceiling (0 = none) — the timeout and panic-containment tests need both.
func newHarnessAgent(t *testing.T, ag agent.Agent, concurrency int, timeout time.Duration) (*Engine, *eventLog, *report.Store, project.Project) {
	t.Helper()
	return newHarnessFull(t, ag, concurrency, timeout, 0)
}

func newHarnessFull(t *testing.T, ag agent.Agent, concurrency int, timeout time.Duration, spendCap float64) (*Engine, *eventLog, *report.Store, project.Project) {
	t.Helper()
	log := &eventLog{}
	eng, store, proj := newHarnessEmit(t, ag, concurrency, timeout, spendCap, log.emit, nil)
	return eng, log, store, proj
}

// newHarnessEmit is newHarnessFull with a caller-supplied Emit — for the tests
// that need to misbehave inside it.
func newHarnessEmit(t *testing.T, ag agent.Agent, concurrency int, timeout time.Duration, spendCap float64, emit Emit, check MermaidCheck) (*Engine, *report.Store, project.Project) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo := newTestRepo(t)
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(context.Background(), map[string]agent.Agent{"stub": ag}, "stub", modules, projects, store, concurrency, timeout, spendCap, emit, check)
	// Structural, not incidental: every harness engine is cancelled and joined
	// at test end, so a run left in flight (a blocking stub, a park) cannot
	// outlive its test and touch a torn-down temp HOME.
	t.Cleanup(eng.CancelAll)
	return eng, store, proj
}

const twoMermaids = "===REPORT id=architecture-context===\nC4Context\ntitle ctx\n===END===\n" +
	"===REPORT id=architecture-container===\nC4Container\ntitle cont\n===END==="

func TestEngineHappyPathMultiReport(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}}
	eng, log, store, proj := newHarness(t, stub, 2)

	runID, err := eng.Enqueue(proj.ID, "architecture", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	if len(st.Reports) != 2 {
		t.Fatalf("want 2 reports, got %d", len(st.Reports))
	}
	head, _ := project.HeadSHA(t.Context(), proj.Path)
	for _, m := range st.Reports {
		if m.SHA != head {
			t.Errorf("report %s stored at %s, want HEAD %s", m.ReportID, m.SHA, head)
		}
		if m.Model != "stub-model-1" {
			t.Errorf("report %s model = %q, want the agent's reported model", m.ReportID, m.Model)
		}
		_, body, err := store.Get(proj.ID, m.ID)
		if err != nil || !strings.HasPrefix(body, "C4") {
			t.Errorf("report %s body: %q err=%v", m.ReportID, body, err)
		}
	}
	names := log.names(runID)
	if names[0] != "run:queued" || names[1] != "run:started" {
		t.Errorf("event order wrong: %v", names)
	}
}

// mermaidHarness is newHarness plus an injected real-mermaid checker,
// routed through NewEngine so the tests exercise the wrapped (panic-contained)
// checker the app actually installs, not a bare field write.
func mermaidHarness(t *testing.T, ag agent.Agent, check MermaidCheck) (*Engine, *eventLog, *report.Store, project.Project) {
	t.Helper()
	lg := &eventLog{}
	eng, store, proj := newHarnessEmit(t, ag, 2, 0, 0, lg.emit, check)
	return eng, lg, store, proj
}

// A body the prefix check waves through — it starts with C4Context — is
// exactly what the real-parser gate exists to catch. A rejection must route
// into the run's single retry with the parser's own message appended, and a
// clean retry must save.
func TestEngineMermaidCheckRejectionTriggersRetry(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids, twoMermaids}}
	var calls atomic.Int64
	check := func(_ context.Context, src string) (bool, string, error) {
		// Reject the first attempt's first diagram; everything after parses.
		if calls.Add(1) == 1 {
			return false, "Parse error on line 2: title ctx", nil
		}
		return true, "", nil
	}
	eng, lg, store, proj := mermaidHarness(t, stub, check)

	runID, err := eng.Enqueue(proj.ID, "architecture", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("want run:done after a clean retry, got %s (%s)", name, st.Error)
	}
	if len(st.Reports) != 2 {
		t.Fatalf("want 2 reports saved, got %d", len(st.Reports))
	}
	_, prompts := stub.snapshot()
	if len(prompts) != 2 {
		t.Fatalf("want 2 attempts (rejection + retry), got %d", len(prompts))
	}
	// The retry prompt must carry the parser's message — that feedback is the
	// whole reason the check reports through the retry path instead of just
	// failing the run.
	if !strings.Contains(prompts[1], "Parse error on line 2: title ctx") {
		t.Errorf("retry prompt lacks the parser's own message:\n%s", prompts[1])
	}
	if !strings.Contains(prompts[1], "architecture-context") {
		t.Errorf("retry prompt does not name the rejected report:\n%s", prompts[1])
	}
	// Both attempts check both mermaid reports: 2 + 2.
	if n := calls.Load(); n != 4 {
		t.Errorf("checker called %d times, want 4 (two reports per attempt)", n)
	}
	if _, err := store.LatestRun(proj.ID, "architecture"); err != nil {
		t.Errorf("retried run not stored: %v", err)
	}
}

// A diagram the parser still rejects after the retry fails the run — the same
// all-or-nothing the protocol's own validation has — and the terminal error
// carries the parser message so the failure names its cause.
func TestEngineMermaidCheckExhaustsRetry(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}}
	check := func(_ context.Context, _ string) (bool, string, error) {
		return false, "Expecting 'EOF', got 'title'", nil
	}
	eng, lg, _, proj := mermaidHarness(t, stub, check)

	runID, err := eng.Enqueue(proj.ID, "architecture", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, runID)
	if name != "run:error" {
		t.Fatalf("want run:error when the retry also fails the parse, got %s", name)
	}
	if !strings.Contains(st.Error, "Expecting 'EOF', got 'title'") {
		t.Errorf("terminal error lacks the parser message: %q", st.Error)
	}
}

// A checker that cannot run — no webview, a verdict that never arrives, or
// (via NewEngine's wrapper) a checker that panics — must degrade to the
// prefix check: the run saves on one attempt, is never retried, and the
// billed artifact is not sacrificed to a checking-infrastructure hiccup.
func TestEngineMermaidCheckUnavailableDegrades(t *testing.T) {
	cases := []struct {
		name  string
		check MermaidCheck
	}{
		{"checker errors", func(context.Context, string) (bool, string, error) {
			return false, "", errors.New("no verdict from the webview within 5s")
		}},
		{"checker panics", func(context.Context, string) (bool, string, error) {
			panic("webview torn down mid-call")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubAgent{outputs: []string{twoMermaids}}
			eng, lg, _, proj := mermaidHarness(t, stub, tc.check)

			runID, err := eng.Enqueue(proj.ID, "architecture", nil)
			if err != nil {
				t.Fatal(err)
			}
			name, st := lg.waitTerminal(t, runID)
			if name != "run:done" {
				t.Fatalf("an unavailable checker must not fail the run: got %s (%s)", name, st.Error)
			}
			if len(st.Reports) != 2 {
				t.Fatalf("want 2 reports saved on the degraded path, got %d", len(st.Reports))
			}
			if got, _ := stub.snapshot(); got != 1 {
				t.Errorf("degraded check must not retry: %d attempts, want 1", got)
			}
		})
	}
}

// Only mermaid-kind bodies go to the parser — a markdown report must never
// reach it, whatever it contains.
func TestEngineMermaidCheckSkipsNonMermaidKinds(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\n\nProse, not a diagram."}}
	var calls atomic.Int64
	check := func(context.Context, string) (bool, string, error) {
		calls.Add(1)
		return false, "must never be consulted", nil
	}
	eng, lg, _, proj := mermaidHarness(t, stub, check)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("checker consulted %d times for a markdown-only run, want 0", n)
	}
}

// Usage must reach the stored report: tokens and duration alongside cost, with
// the consumption figures split across a multi-report run so summing them
// reconstructs the run total, and duration stamped whole on each (it is the
// invocation's elapsed time, not a quantity to divide).
func TestEngineStoresUsage(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}}
	eng, log, _, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "architecture", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:done" || len(st.Reports) != 2 {
		t.Fatalf("want 2 reports from run:done, got %s with %d", name, len(st.Reports))
	}

	var cost float64
	var in, out, cached int64
	for _, m := range st.Reports {
		if m.DurationMS != stubDurationMS {
			t.Errorf("report %s duration = %d, want the run's full %d (not a share)",
				m.ReportID, m.DurationMS, stubDurationMS)
		}
		cost += m.CostUSD
		in, out, cached = in+m.TokensIn, out+m.TokensOut, cached+m.TokensCached
	}
	// The stub reports one invocation's usage; summing the run's reports must
	// give it back EXACTLY. The counts are odd and this run stores two reports,
	// so a plain integer split would land one short on every field.
	if in != stubTokensIn || out != stubTokensOut || cached != stubTokensCached {
		t.Errorf("summed tokens = in %d/out %d/cached %d, want %d/%d/%d — an odd total must not lose its remainder",
			in, out, cached, stubTokensIn, stubTokensOut, stubTokensCached)
	}
	if cost < 0.0099 || cost > 0.0101 {
		t.Errorf("summed cost = %v, want the run's 0.01", cost)
	}
}

// A built-in module declares no allowed_tools, so it relies on the default
// read-only set threading all the way to the agent. Assert the agent is actually
// invoked with exactly Read,Grep,Glob — the one path every real run takes, and
// the invariant that keeps a cloned untrusted repo from getting Bash/Write.
func TestEngineBuiltinRunsReadOnly(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}}
	eng, log, _, proj := newHarness(t, stub, 2)

	run, _ := eng.Enqueue(proj.ID, "architecture", nil)
	if name, _ := log.waitTerminal(t, run); name != "run:done" {
		t.Fatalf("run did not complete: %s", name)
	}
	tools := stub.toolsSnapshot()
	if len(tools) == 0 {
		t.Fatal("agent was never invoked")
	}
	if got := strings.Join(tools[0], ","); got != "Read,Grep,Glob" {
		t.Errorf("built-in architecture ran with tools %q; want the read-only floor Read,Grep,Glob", got)
	}
}

// A subject-scoped module (deep-dive declares subject_param="topic") stamps the
// run's param value onto the report as Subject and appends it to the Title, so
// two topics are distinct reports rather than reruns of one "Deep dive".
// subject_from = "refs" stamps the display label, not the resolved SHA:
// a branch review's history keys on the branch NAME, so successive reviews of
// one branch stack as versions while each branch stays its own document — the
// versioning that a SHA subject (a fresh identity per run) would destroy.
// change-digest carries the shape — with the COMPOSITE subject_params
// ["to", "audience"], so a reviewer digest and a changelog of one range are
// distinct identities rather than versions of each other. Run it through the
// engine for real: a ref param resolving through a throwaway repo's branch.
func TestEngineSubjectFromRefs(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# digest\nfine"}}
	eng, log, _, proj := newHarness(t, stub, 1)

	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = proj.Path
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("branch", "feature-x")

	runID, err := eng.Enqueue(proj.ID, "change-digest",
		map[string]string{"from": "HEAD", "to": "feature-x", "audience": "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	m := st.Reports[0]
	if m.Subject != "feature-x · reviewer" {
		t.Errorf("Subject = %q, want %q — the branch LABEL (a SHA means the stamp read Params, not Refs) joined with the audience axis", m.Subject, "feature-x · reviewer")
	}
	if strings.Contains(m.Title, m.SHA) || len(m.Subject) == 40 {
		t.Errorf("a resolved SHA leaked into the identity: title %q, subject %q", m.Title, m.Subject)
	}
}

func TestEngineSubjectScopedReport(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Deep dive\nan explanation"}}
	eng, log, _, proj := newHarness(t, stub, 2)

	runID, err := eng.Enqueue(proj.ID, "deep-dive",
		map[string]string{"topic": "internal/run/engine.go"})
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	if len(st.Reports) != 1 {
		t.Fatalf("want 1 report, got %d", len(st.Reports))
	}
	m := st.Reports[0]
	if m.Subject != "internal/run/engine.go" {
		t.Errorf("Subject = %q, want the topic value", m.Subject)
	}
	if m.Title != "Deep dive: internal/run/engine.go" {
		t.Errorf("Title = %q, want %q", m.Title, "Deep dive: internal/run/engine.go")
	}
}

func TestEngineRetryOnceThenSucceed(t *testing.T) {
	stub := &stubAgent{outputs: []string{"not a diagram at all", twoMermaids}}
	eng, log, store, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	name, _ := log.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("want run:done after retry, got %s", name)
	}
	calls, prompts := stub.snapshot()
	if calls != 2 {
		t.Fatalf("want exactly 2 agent calls, got %d", calls)
	}
	if !strings.Contains(prompts[1], "failed validation") {
		t.Errorf("retry prompt lacks the validation error: %q", prompts[1][:120])
	}
	// The retry was announced to the activity feed.
	found := false
	log.mu.Lock()
	for _, e := range log.events {
		if e.st.RunID == runID && e.name == "run:event" && e.st.Event != nil &&
			strings.Contains(e.st.Event.Text, "retrying") {
			found = true
		}
	}
	log.mu.Unlock()
	if !found {
		t.Error("no retrying run:event emitted")
	}
	// Invariant 13: every BILLED attempt counts. Two invocations → the run's
	// stored usage is the SUM, divided across the run's reports so summing
	// them reconstructs it exactly; storing only the last attempt's figures
	// would pass every single-attempt test.
	reports, err := store.List(proj.ID)
	if err != nil || len(reports) == 0 {
		t.Fatalf("no stored reports: %v", err)
	}
	var in, out int64
	for _, m := range reports {
		in += m.TokensIn
		out += m.TokensOut
	}
	if in != 2*stubTokensIn || out != 2*stubTokensOut {
		t.Fatalf("stored tokens in/out = %d/%d, want the two attempts summed %d/%d", in, out, 2*stubTokensIn, 2*stubTokensOut)
	}
}

func TestEngineRetryExhaustedErrors(t *testing.T) {
	stub := &stubAgent{outputs: []string{"garbage"}}
	eng, log, store, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	name, st := log.waitTerminal(t, runID)
	// The terminal error IS the validation failure, naming what was missing —
	// not a bare "failed" the user cannot act on.
	if name != "run:error" || !strings.Contains(st.Error, "missing report") {
		t.Fatalf("want run:error naming the missing reports, got %s %q", name, st.Error)
	}
	if calls, _ := stub.snapshot(); calls != 2 {
		t.Errorf("want 2 calls (original + one retry), got %d", calls)
	}
	if metas, _ := store.List(proj.ID); len(metas) != 0 {
		t.Errorf("failed run must store nothing, got %d reports", len(metas))
	}
}

func TestEngineCancelRunningAndQueued(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}, block: true}
	eng, log, _, proj := newHarness(t, stub, 1) // concurrency 1 forces queueing

	running, _ := eng.Enqueue(proj.ID, "architecture", nil)
	queued, _ := eng.Enqueue(proj.ID, "overview", nil)

	// Give the first run time to occupy the semaphore.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if calls, _ := stub.snapshot(); calls > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	eng.Cancel(queued)
	eng.Cancel(running)

	name, st := log.waitTerminal(t, queued)
	if name != "run:error" || st.Error != "canceled" {
		t.Errorf("queued run: want run:error canceled, got %s %q", name, st.Error)
	}
	name, st = log.waitTerminal(t, running)
	if name != "run:error" || st.Error != "canceled" {
		t.Errorf("running run: want run:error canceled, got %s %q", name, st.Error)
	}
}

// CancelAll is the OnShutdown path: quitting must cancel every in-flight run
// (running and queued) and return within its bounded join, so no claude child
// is left orphaned. Without it, the lifecycle context is never canceled on quit.
func TestEngineCancelAllStopsInFlight(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids}, block: true}
	eng, log, _, proj := newHarness(t, stub, 1) // concurrency 1 forces queueing

	running, _ := eng.Enqueue(proj.ID, "architecture", nil)
	queued, _ := eng.Enqueue(proj.ID, "overview", nil)

	// Wait for the first run to be in-flight (holding the semaphore).
	deadline := time.Now().Add(5 * time.Second)
	for {
		if calls, _ := stub.snapshot(); calls > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	done := make(chan struct{})
	go func() { eng.CancelAll(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CancelAll did not return within 5s (join should be bounded at 3s)")
	}

	name, st := log.waitTerminal(t, running)
	if name != "run:error" || st.Error != "canceled" {
		t.Errorf("running run: want run:error canceled, got %s %q", name, st.Error)
	}
	name, st = log.waitTerminal(t, queued)
	if name != "run:error" || st.Error != "canceled" {
		t.Errorf("queued run: want run:error canceled, got %s %q", name, st.Error)
	}
}

func TestEngineLastReportFallsBackToFirstCommit(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# digest\nfine"}}
	eng, log, _, proj := newHarness(t, stub, 2)

	// No stored reports: @last-report must resolve to the first commit,
	// so the injected diff covers first..HEAD (i.e. the second commit).
	runID, _ := eng.Enqueue(proj.ID, "change-digest", map[string]string{
		"from": "@last-report", "to": "HEAD", "audience": "reviewer",
	})
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	if !strings.Contains(prompts[0], "second commit adds B") {
		t.Errorf("diff feed missing the second commit's subject")
	}
	if !strings.Contains(prompts[0], "b.go") {
		t.Errorf("diff feed missing changed file b.go")
	}
}

// A `ref` param must reach the prompt as its human label (tag/branch/HEAD),
// not the resolved SHA, so release-notes/change-digest headers read as a range
// rather than two opaque commits. The resolved SHA still drives the diff feed.
func TestEngineRefParamShowsLabelNotSHA(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# digest\nfine"}}
	eng, log, _, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "change-digest", map[string]string{
		"from": "main", "to": "HEAD", "audience": "changelog",
	})
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	if !strings.Contains(prompts[0], "between main and HEAD") {
		t.Errorf("prompt should display ref labels 'main'/'HEAD'; got:\n%s", prompts[0])
	}

	// @last-report is internal jargon: it resolves to a short SHA for display
	// and must never leak literally into the agent's instructions.
	runID2, _ := eng.Enqueue(proj.ID, "release-notes", map[string]string{
		"from": "@last-report", "to": "HEAD",
	})
	if name, st := log.waitTerminal(t, runID2); name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	_, prompts = stub.snapshot()
	if last := prompts[len(prompts)-1]; strings.Contains(last, "@last-report") {
		t.Errorf("'@last-report' jargon leaked into the prompt:\n%s", last)
	}
}

func TestEngineUnknownFeedIsRefusedAtLoad(t *testing.T) {
	stub := &stubAgent{outputs: []string{"irrelevant"}}
	eng, _, _, proj := newHarness(t, stub, 2)

	// A user-overlay module declaring an unknown feed is refused by the loader
	// itself (module.validFeed), so the module never exists — loading it and
	// failing at run start ("unknown feed", before any agent call) would put
	// the error far from the line that caused it:
	// Enqueue reports an unknown module and the agent still never runs. The
	// engine keeps its own "unknown feed" branch as defence in depth.
	root, _ := os.UserHomeDir()
	spec := "id = \"bad-feed\"\nname = \"Bad\"\ndescription = \"x\"\nkind = \"markdown\"\nenabled = true\nfeeds = [\"bogus\"]\nprompt = '''do {{.Feeds.bogus}}'''\n"
	if err := os.WriteFile(filepath.Join(root, ".clew", "modules", "bad-feed.toml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load() // reload: the overlay must be skipped, not fatal
	if err != nil {
		t.Fatal(err)
	}
	eng.modules = modules

	if _, err := eng.Enqueue(proj.ID, "bad-feed", nil); err == nil || !strings.Contains(err.Error(), "unknown module") {
		t.Fatalf("a spec with an unknown feed must not load; Enqueue err = %v", err)
	}
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("agent must not run, got %d calls", calls)
	}
}

// A prior:<id> feed must inject every report of the source module's
// newest run — architecture stores two diagrams per run, and arch-drift needs
// both halves of its baseline.
// The sinceprior:<id> feed is the drift modules' dating evidence: the diff
// from the newest stored <id> run's commit to the working tree. Three cases:
// a real baseline dates new work (the diff carries a file committed after the
// architecture run, under a header naming the baseline SHA); no baseline degrades to the
// same-absence note the paired prior: feed reports; a baseline SHA missing
// from history degrades IN-BAND rather than failing the run — a silent feed
// failure would read as "no changes", the exact lie every cap in this
// codebase announces instead.
func TestEngineSincePriorFeedDatesTheDrift(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids, "# drift\nnone"}}
	eng, log, store, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("architecture run failed: %s (%s)", name, st.Error)
	}

	// New work AFTER the baseline run — what the drift module must see dated.
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = proj.Path
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(proj.Path, "newpiece.go"), []byte("package a // added after baseline\n"), 0o644)
	git("add", "newpiece.go")
	git("commit", "-q", "-m", "add newpiece")

	runID, _ = eng.Enqueue(proj.ID, "arch-drift", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("arch-drift run failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	drift := prompts[1]
	baseline, err := store.LatestRun(proj.ID, "architecture")
	if err != nil || len(baseline) == 0 {
		t.Fatalf("no stored architecture baseline: %v", err)
	}
	if !strings.Contains(drift, "changes since the prior architecture run's commit "+baseline[0].SHA) {
		t.Errorf("sinceprior header should name the baseline SHA %s; got: %.300s", baseline[0].SHA, drift)
	}
	if !strings.Contains(drift, "newpiece.go") {
		t.Errorf("the post-baseline commit must appear in the sinceprior diff")
	}

	// No baseline at all: the note, not an error — and it must agree with the
	// prior: feed about the absence.
	stub2 := &stubAgent{outputs: []string{"# drift\nnone"}}
	eng2, log2, _, proj2 := newHarness(t, stub2, 1)
	runID2, _ := eng2.Enqueue(proj2.ID, "arch-drift", nil)
	if name, st := log2.waitTerminal(t, runID2); name != "run:done" {
		t.Fatalf("no-baseline arch-drift run failed: %s (%s)", name, st.Error)
	}
	_, prompts2 := stub2.snapshot()
	if !strings.Contains(prompts2[0], "no baseline commit to diff from") {
		t.Errorf("missing no-baseline note in: %.300s", prompts2[0])
	}
}

// The reserved `baseline` run option pins BOTH baseline feeds to a chosen
// stored run instead of the newest one — the drift-over-a-span capability.
// Two architecture runs at two commits; a drift run pinned to the OLDER one
// must inject the older report, diff from the older commit (covering the span
// the newer baseline would hide), disclose the pin in-band, and subject the
// artifact on the baseline commit so it versions its own history.
func TestEngineBaselinePinsThePriorRun(t *testing.T) {
	stub := &stubAgent{outputs: []string{
		"===REPORT id=architecture-context===\nC4Context\ntitle old\n===END===\n" +
			"===REPORT id=architecture-container===\nC4Container\ntitle old\n===END===",
		"===REPORT id=architecture-context===\nC4Context\ntitle new\n===END===\n" +
			"===REPORT id=architecture-container===\nC4Container\ntitle new\n===END===",
		"# drift\nnone",
	}}
	eng, log, store, proj := newHarness(t, stub, 1)

	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = proj.Path
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	commitFile := func(name string) {
		t.Helper()
		os.WriteFile(filepath.Join(proj.Path, name), []byte("package a\n"), 0o644)
		git("add", name)
		git("commit", "-q", "-m", "add "+name)
	}

	// Run A at the initial commit, then a commit, then run B, then more work.
	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("architecture run A failed: %s (%s)", name, st.Error)
	}
	commitFile("mid_span.go")
	runID, _ = eng.Enqueue(proj.ID, "architecture", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("architecture run B failed: %s (%s)", name, st.Error)
	}
	commitFile("after_latest.go")

	newest, err := store.LatestRun(proj.ID, "architecture")
	if err != nil || len(newest) == 0 {
		t.Fatal("no newest architecture run")
	}
	all, _ := store.List(proj.ID)
	older := report.Meta{}
	for _, m := range all {
		if m.ModuleID == "architecture" && m.RunID != newest[0].RunID {
			older = m
			break
		}
	}
	if older.RunID == "" {
		t.Fatal("run A not found in the store")
	}

	runID, _ = eng.Enqueue(proj.ID, "arch-drift", map[string]string{"baseline": older.RunID})
	name, st := log.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("pinned arch-drift run failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	drift := prompts[len(prompts)-1]
	if !strings.Contains(drift, "selected baseline architecture run") {
		t.Errorf("the pin must be disclosed in-band; got: %.300s", drift)
	}
	if !strings.Contains(drift, "title old") || strings.Contains(drift, "title new") {
		t.Errorf("prior feed must inject run A's reports, not run B's")
	}
	if !strings.Contains(drift, "run's commit "+older.SHA) {
		t.Errorf("sinceprior must diff from run A's commit %s; got: %.300s", older.SHA, drift)
	}
	// The span: mid_span.go landed AFTER run A but BEFORE run B — a
	// latest-anchored diff would hide it; the pinned diff must show it.
	if !strings.Contains(drift, "mid_span.go") || !strings.Contains(drift, "after_latest.go") {
		t.Errorf("the pinned diff must cover the whole span since run A")
	}
	if want := "from " + report.Short(older.SHA); st.Reports[0].Subject != want {
		t.Errorf("Subject = %q, want %q — a pinned baseline must version its own history", st.Reports[0].Subject, want)
	}

	// A pinned run that does not exist (pruned since selection) fails BEFORE
	// the agent — unbilled — never degrades to the no-baseline-yet note.
	calls, _ := stub.snapshot()
	runID, _ = eng.Enqueue(proj.ID, "arch-drift", map[string]string{"baseline": "run-gone"})
	if name, st = log.waitTerminal(t, runID); name != "run:error" {
		t.Fatalf("want run:error for a missing pinned baseline, got %s", name)
	}
	if !strings.Contains(st.Error, "pruned") {
		t.Errorf("the error should name the likely cause: %q", st.Error)
	}
	if after, _ := stub.snapshot(); after != calls {
		t.Errorf("the agent ran (%d → %d calls) for a run that should fail at feed resolution", calls, after)
	}

	// The option on a module with no baseline feed is refused, before billing.
	runID, _ = eng.Enqueue(proj.ID, "overview", map[string]string{"baseline": older.RunID})
	if name, st = log.waitTerminal(t, runID); name != "run:error" || !strings.Contains(st.Error, "baseline option does not apply") {
		t.Fatalf("want an audible refusal on a feed-less module, got %s (%s)", name, st.Error)
	}
}

func TestEnginePriorFeedInjectsWholeRun(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids, "# drift\nnone"}}
	eng, log, _, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("architecture run failed: %s (%s)", name, st.Error)
	}
	runID, _ = eng.Enqueue(proj.ID, "arch-drift", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("arch-drift run failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	drift := prompts[1]
	if !strings.Contains(drift, "C4Context") || !strings.Contains(drift, "C4Container") {
		t.Errorf("prior:architecture feed must carry BOTH diagrams; got: %.300s", drift)
	}
	if !strings.Contains(drift, "2 report(s)") {
		t.Errorf("prior feed header should count the run's reports")
	}
}

// Guards two churn regressions: the bare --format=@ fatal and the
// silently-empty window on inactive repos.
func TestChurnFeed(t *testing.T) {
	repo := newTestRepo(t)
	out, err := project.Churn(t.Context(), repo, 6)
	if err != nil {
		t.Fatalf("churn: %v", err)
	}
	if !strings.Contains(out, "a.go") {
		t.Errorf("churn misses a.go:\n%s", out)
	}
	if !strings.Contains(out, "last 6 months") {
		t.Errorf("active repo should use the plain window header:\n%s", out)
	}

	// Inactive repo: all commits older than the window → the fallback
	// must engage and say so.
	stale := t.TempDir()
	git := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = stale
		cmd.Env = append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	old := []string{"GIT_AUTHOR_DATE=2023-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2023-01-01T00:00:00Z"}
	git(nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(stale, "old.go"), []byte("package old\n"), 0o644)
	git(old, "add", ".")
	git(old, "commit", "-qm", "ancient commit")

	out, err = project.Churn(t.Context(), stale, 6)
	if err != nil {
		t.Fatalf("churn on stale repo: %v", err)
	}
	if !strings.Contains(out, "falling back") {
		t.Errorf("stale repo must use the fallback header:\n%s", out)
	}
	if !strings.Contains(out, "old.go") {
		t.Errorf("fallback table must include old.go:\n%s", out)
	}
}

// The wall-clock ceiling bounds a RUNNING agent, not time spent queued: a run
// that waited in the queue longer than the ceiling must still get run:started
// when its slot frees, with a fresh budget. Starting the deadline at Enqueue
// instead makes the tail of a bulk "Regenerate stale (N)" queue "time out"
// without ever running.
func TestEngineTimeoutStartsAtRunNotEnqueue(t *testing.T) {
	stub := &stubAgent{block: true} // each run blocks until its own ceiling fires
	eng, log, _, proj := newHarnessAgent(t, stub, 1, 150*time.Millisecond)

	// Three runs at concurrency 1: each holds the slot ~150ms, so the third
	// waits ~300ms queued — twice the ceiling.
	a, _ := eng.Enqueue(proj.ID, "architecture", nil)
	b, _ := eng.Enqueue(proj.ID, "overview", nil)
	c, _ := eng.Enqueue(proj.ID, "architecture", nil)

	for _, id := range []string{a, b, c} {
		name, st := log.waitTerminal(t, id)
		if name != "run:error" || !strings.Contains(st.Error, "timed out") {
			t.Fatalf("run %s: want a timed-out run:error, got %s %q", id, name, st.Error)
		}
	}
	var started bool
	for _, n := range log.names(c) {
		if n == "run:started" {
			started = true
		}
	}
	if !started {
		t.Errorf("the queued-past-the-ceiling run never started — queue time counted against the ceiling: %v", log.names(c))
	}
}

// panicAgent simulates an adapter bug: Run panics outright.
type panicAgent struct{ stubAgent }

func (p *panicAgent) Run(context.Context, agent.Request, chan<- agent.Event) (agent.Result, error) {
	panic("boom in adapter")
}

// A panic anywhere in a run's pipeline must degrade to run:error — not crash
// the app and every concurrent run — and must release the semaphore slot (the
// second run would hang queued forever at concurrency 1 if the slot leaked).
// Same containment for the ask path.
func TestEnginePanicDegradesToTerminalError(t *testing.T) {
	eng, log, store, proj := newHarnessAgent(t, &panicAgent{}, 1, 0)

	first, _ := eng.Enqueue(proj.ID, "overview", nil)
	name, st := log.waitTerminal(t, first)
	if name != "run:error" || !strings.Contains(st.Error, "internal error") {
		t.Fatalf("want run:error with internal error, got %s %q", name, st.Error)
	}
	second, _ := eng.Enqueue(proj.ID, "overview", nil)
	if name, _ := log.waitTerminal(t, second); name != "run:error" {
		t.Fatalf("second run after a panic: want run:error, got %s (slot leaked?)", name)
	}

	// Ask path: seed a report so Ask can load it, then expect the same containment.
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	m, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "overview", RunID: "seed", Decl: module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}, SHA: sha, Body: "# seeded", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{Model: "stub"}})
	if err != nil {
		t.Fatal(err)
	}
	askID, err := eng.Ask(proj.ID, m.ID, "q", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, ask := log.waitAskTerminal(t, askID); name != "ask:error" || !strings.Contains(ask.Error, "internal error") {
		t.Fatalf("want ask:error with internal error, got %s %q", name, ask.Error)
	}
}

// A prior:<id> feed is byte-bounded like diff/projectKnowledge: an oversized
// prior report is replaced with an omission note instead of blowing the
// context window.
func TestEnginePriorFeedCapped(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# drift\nnone"}}
	eng, log, store, proj := newHarnessAgent(t, stub, 2, 0)

	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	huge := strings.Repeat("A", 100_001) + "ZZZ_TAIL_SENTINEL"
	if _, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "architecture", RunID: "big-run", Decl: module.ReportDecl{ID: "architecture-context", Title: "ctx", Kind: module.KindMermaid}, SHA: sha, Body: huge, Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
		t.Fatal(err)
	}

	runID, _ := eng.Enqueue(proj.ID, "arch-drift", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("arch-drift run failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	p := prompts[len(prompts)-1]
	if strings.Contains(p, "ZZZ_TAIL_SENTINEL") {
		t.Error("oversized prior report was injected whole — the cap did not engage")
	}
	if !strings.Contains(p, "omitted to fit the context") {
		t.Error("prior feed lacks the omission note for the oversized report")
	}
}

// Ask answers a follow-up grounded in a report: the report body and the
// question reach the agent, the agent's final text becomes the answer, and
// nothing is persisted (a Q&A is not a report).
func TestEngineAskAnswersFromReport(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# overview\nAll good.", "The retry logic lives in engine.go:157."}}
	eng, log, store, proj := newHarness(t, stub, 2)

	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("overview run failed: %s (%s)", name, st.Error)
	}
	reports, _ := store.List(proj.ID)
	if len(reports) == 0 {
		t.Fatal("no report to ask about")
	}

	askID, err := eng.Ask(proj.ID, reports[0].ID, "Where is the retry logic?", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, ask := log.waitAskTerminal(t, askID)
	if name != "ask:done" {
		t.Fatalf("want ask:done, got %s (%s)", name, ask.Error)
	}
	if !strings.Contains(ask.Answer, "engine.go:157") {
		t.Errorf("answer should be the agent's final text, got %q", ask.Answer)
	}
	if ask.Model != "stub-model-1" || ask.CostUSD == 0 {
		t.Errorf("ask:done should carry cost/model, got cost=%v model=%q", ask.CostUSD, ask.Model)
	}
	// Usage reaches a Q&A turn too, and unlike a multi-report run there is
	// nothing to divide — a turn is one invocation, so the counts arrive whole.
	if ask.TokensIn != stubTokensIn || ask.TokensOut != stubTokensOut || ask.TokensCached != stubTokensCached {
		t.Errorf("ask:done tokens = in %d/out %d/cached %d, want %d/%d/%d",
			ask.TokensIn, ask.TokensOut, ask.TokensCached, stubTokensIn, stubTokensOut, stubTokensCached)
	}
	_, prompts := stub.snapshot()
	last := prompts[len(prompts)-1]
	if !strings.Contains(last, "Where is the retry logic?") || !strings.Contains(last, "All good.") {
		t.Errorf("Q&A prompt missing the question or the report body: %.200s", last)
	}
	if after, _ := store.List(proj.ID); len(after) != len(reports) {
		t.Errorf("Ask must not persist a report; reports went %d -> %d", len(reports), len(after))
	}
}

// conversation() is what makes a follow-up multi-turn: it renders prior
// exchanges into the prompt, oldest-first, dropping the OLDEST when the budget
// runs out (a back-reference points at recent turns) and saying that it did.
func TestConversationRendersBoundedHistory(t *testing.T) {
	if got := conversation(nil); got != "" {
		t.Errorf("no history should render nothing, got %q", got)
	}
	// An in-flight or failed turn has no answer yet and is not history.
	if got := conversation([]QATurn{{Q: "pending?", A: ""}, {Q: "", A: "orphan"}}); got != "" {
		t.Errorf("incomplete turns must be skipped, got %q", got)
	}

	got := conversation([]QATurn{{Q: "first?", A: "one"}, {Q: "second?", A: "two"}})
	if i, j := strings.Index(got, "first?"), strings.Index(got, "second?"); i < 0 || j < 0 || i > j {
		t.Errorf("turns should read oldest-first, got:\n%s", got)
	}
	if strings.Contains(got, "omitted") {
		t.Errorf("a history that fits must not claim truncation:\n%s", got)
	}

	// Over budget: the newest survives, the oldest is dropped and disclosed.
	big := strings.Repeat("x", qaHistoryBudget/2)
	over := []QATurn{{Q: "oldest?", A: big}, {Q: "middle?", A: big}, {Q: "newest?", A: big}}
	got = conversation(over)
	if !strings.Contains(got, "newest?") {
		t.Errorf("the newest turn must always survive:\n%.300s", got)
	}
	if strings.Contains(got, "oldest?") {
		t.Errorf("the oldest turn should have been dropped:\n%.300s", got)
	}
	if !strings.Contains(got, "omitted") {
		t.Errorf("a trimmed history must say so:\n%.300s", got)
	}
	if len(got) > qaHistoryBudget+2000 { // budget + the framing prose
		t.Errorf("rendered history is %d bytes, over the %d budget", len(got), qaHistoryBudget)
	}

	// A single turn bigger than the WHOLE budget must not wipe the history in
	// silence. The newest exchange is what a back-reference points at, so it
	// survives clipped and labelled, and the older turn it displaces is still
	// disclosed — otherwise the follow-up is answered with no context and no
	// warning, which is the one thing this function must never do.
	huge := []QATurn{
		{Q: "oldest?", A: "prior answer"},
		{Q: "newest?", A: strings.Repeat("y", qaHistoryBudget*2)},
	}
	got = conversation(huge)
	if got == "" {
		t.Fatal("an oversized newest turn must still render history, not nothing")
	}
	if !strings.Contains(got, "newest?") {
		t.Errorf("the newest turn must survive, clipped:\n%.300s", got)
	}
	if !strings.Contains(got, "truncated to fit") {
		t.Errorf("a clipped answer must say so:\n%.300s", got)
	}
	if !strings.Contains(got, "omitted") {
		t.Errorf("the displaced older turn must be disclosed:\n%.300s", got)
	}
	if len(got) > qaHistoryBudget+2000 {
		t.Errorf("clipped history is %d bytes, over the %d budget", len(got), qaHistoryBudget)
	}
}

// A follow-up must actually carry the thread into the agent's prompt — that is
// the whole feature — while a first question stays clean.
func TestEngineAskCarriesHistory(t *testing.T) {
	stub := &stubAgent{outputs: []string{"answer A", "answer B"}}
	eng, log, _, proj := newHarness(t, stub, 1)

	first, err := eng.AskProject(proj.ID, "what is this?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitAskTerminal(t, first); name != "ask:done" {
		t.Fatalf("first ask failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	if strings.Contains(prompts[len(prompts)-1], "conversation so far") {
		t.Error("a first question must not claim a conversation")
	}

	second, err := eng.AskProject(proj.ID, "why does that matter?",
		[]QATurn{{Q: "what is this?", A: "answer A"}})
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitAskTerminal(t, second); name != "ask:done" {
		t.Fatalf("follow-up failed: %s (%s)", name, st.Error)
	}
	_, prompts = stub.snapshot()
	last := prompts[len(prompts)-1]
	for _, want := range []string{"conversation so far", "what is this?", "answer A", "why does that matter?"} {
		if !strings.Contains(last, want) {
			t.Errorf("follow-up prompt missing %q:\n%.400s", want, last)
		}
	}
}

// A running and a queued Q&A both cancel cleanly with a terminal
// ask:error "canceled" — mirroring run cancellation, since Ask shares the
// semaphore and cancel registry.
func TestEngineAskCancel(t *testing.T) {
	stub := &stubAgent{outputs: []string{"unused"}, block: true}
	eng, log, store, proj := newHarness(t, stub, 1) // concurrency 1 forces queueing

	// Seed a report directly so Ask has something to load without needing
	// the (blocked) agent to generate one first.
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	m, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "overview", RunID: "seed", Decl: module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}, SHA: sha, Body: "# overview\nseeded", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{Model: "stub"}})
	if err != nil {
		t.Fatal(err)
	}

	running, _ := eng.Ask(proj.ID, m.ID, "q1", nil)
	queued, _ := eng.Ask(proj.ID, m.ID, "q2", nil)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if calls, _ := stub.snapshot(); calls > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	eng.Cancel(queued)
	eng.Cancel(running)

	if name, ask := log.waitAskTerminal(t, queued); name != "ask:error" || ask.Error != "canceled" {
		t.Errorf("queued ask: want ask:error canceled, got %s %q", name, ask.Error)
	}
	if name, ask := log.waitAskTerminal(t, running); name != "ask:error" || ask.Error != "canceled" {
		t.Errorf("running ask: want ask:error canceled, got %s %q", name, ask.Error)
	}
}

// AskProject grounds a codebase-wide question in the latest report per area:
// the prompt handed to the agent must carry every report's title and body plus
// the question, and the ask events carry an empty ReportID (the project scope).
func TestEngineAskProjectGroundsInReports(t *testing.T) {
	stub := &stubAgent{outputs: []string{"the grounded answer"}}
	eng, log, store, proj := newHarness(t, stub, 2)

	if _, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "overview", RunID: "r1", Decl: module.ReportDecl{ID: "overview", Title: "Project overview", Kind: module.KindMarkdown}, SHA: "abc1234", Body: "OVERVIEW BODY", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "codebase-tour", RunID: "r2", Decl: module.ReportDecl{ID: "codebase-tour", Title: "Codebase tour", Kind: module.KindMarkdown}, SHA: "abc1234", Body: "TOUR BODY", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
		t.Fatal(err)
	}

	askID, err := eng.AskProject(proj.ID, "how does it work?", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitAskTerminal(t, askID)
	if name != "ask:done" {
		t.Fatalf("want ask:done, got %s (%s)", name, st.Error)
	}
	if st.ReportID != "" {
		t.Errorf("project ask should carry an empty ReportID, got %q", st.ReportID)
	}
	if st.Answer != "the grounded answer" {
		t.Errorf("answer = %q", st.Answer)
	}
	_, prompts := stub.snapshot()
	p := prompts[len(prompts)-1]
	for _, want := range []string{"Project overview", "OVERVIEW BODY", "Codebase tour", "TOUR BODY", "how does it work?"} {
		if !strings.Contains(p, want) {
			t.Errorf("ask prompt missing %q\n---\n%s", want, p)
		}
	}
}

// With no reports yet, AskProject still runs — grounded in the repo alone.
func TestEngineAskProjectNoReports(t *testing.T) {
	stub := &stubAgent{outputs: []string{"answered from the repo"}}
	eng, log, _, proj := newHarness(t, stub, 2)

	askID, err := eng.AskProject(proj.ID, "what is this?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitAskTerminal(t, askID); name != "ask:done" {
		t.Fatalf("want ask:done, got %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	p := prompts[len(prompts)-1]
	if !strings.Contains(p, "No reports have been generated") || !strings.Contains(p, "what is this?") {
		t.Errorf("no-reports prompt unexpected:\n%s", p)
	}
}

// A report generated from a repo-supplied module spec must SAY SO on the stored
// artifact, not just on the sidebar card that launched it. The card is transient;
// the report is what someone reads — and may mark "reviewed" — weeks later, and a
// per-project spec arrives with a cloned repo and may replace a built-in's prompt
// under the built-in's own id and name. A built-in leaves the field empty —
// the engine stamps only non-builtin origins.
// The commit stamp alone cannot describe what the agent read: SHA is HEAD at run
// start, while the agent explores the WORKING TREE. On a dirty tree the report
// therefore reflects uncommitted work too, and a citation can point at a line
// that exists only in someone's working copy. The run records which it was, so
// the caveat travels with the artifact rather than living only in the docs.
func TestEngineStampsDirtyTree(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody", "# Overview\nbody again"}}
	eng, log, store, proj := newHarness(t, stub, 1)

	// The harness repo is committed and clean.
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("clean run did not finish: %s", name)
	}
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if all[0].Dirty {
		t.Error("a run against a clean tree must not be flagged dirty")
	}

	// Now leave an UNTRACKED file in the tree — something the agent can read
	// that is in no commit at all.
	if err := os.WriteFile(filepath.Join(proj.Path, "scratch.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runID2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := log.waitTerminal(t, runID2); name != "run:done" {
		t.Fatalf("dirty run did not finish: %s", name)
	}
	all, err = store.List(proj.ID) // newest first
	if err != nil || len(all) != 2 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if !all[0].Dirty {
		t.Error("a run against a dirty tree must be flagged")
	}
	// It has to survive the sidecar, like every other provenance fact: the tree
	// state at generation is unrecoverable afterwards, so if it is not stored it
	// is gone.
	reloaded, _, err := store.Get(proj.ID, all[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Dirty {
		t.Error("Dirty did not survive the sidecar round trip")
	}
	// And it must not retroactively change the clean report.
	if all[1].Dirty {
		t.Error("the earlier clean report was altered")
	}
}

// Dirtiness is sampled at run START and again after the agent FINISHES, because
// the agent reads the tree for the whole run: a run takes minutes, and an edit
// made mid-run puts uncommitted work in front of the agent after the tree was
// confirmed clean. With only the start sample this report would carry a clean
// stamp while describing work that exists in nobody's history. The stub's onRun
// hook plays the mid-run editor: the tree is clean when Enqueue happens, and an
// untracked file appears while the "agent" is running.
func TestEngineDirtySampledAfterAgentToo(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, log, store, proj := newHarness(t, stub, 1)
	stub.onRun = func() {
		if err := os.WriteFile(filepath.Join(proj.Path, "midrun.go"), []byte("package a\n"), 0o644); err != nil {
			t.Error(err)
		}
	}

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("run did not finish: %s (%s)", name, st.Error)
	}
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if !all[0].Dirty {
		t.Error("an edit made WHILE the agent ran must flip the dirty stamp — the start-of-run sample alone missed it")
	}
}

// One usage-limit refusal must HOLD every queued run — each would burn its
// slot against the same wall — until the user resumes. The failing run itself
// stays failed (no auto-retry: nothing here runs without a click), the refusal
// is not retried by execute's retry-once, and Resume releases the held run to
// complete normally.
func TestEngineUsageLimitPausesQueue(t *testing.T) {
	stub := &stubAgent{
		outputs: []string{"", "# Overview\nbody"},
		errs:    []error{fmt.Errorf("%w: resets 11pm", agent.ErrUsageLimit)},
	}
	eng, log, store, proj := newHarness(t, stub, 1) // one slot, so B must queue

	// A is enqueued and WAITED FOR until it actually holds the slot, before B is
	// enqueued at all. Enqueue order is not acquisition order: both workers race
	// to `e.sem <- struct{}{}`, and whichever arrives first takes the stub's
	// first (usage-limit) response. Enqueuing both up front makes this test flake
	// ~60% under -race (measured), failing as "no terminal event for <A>" — B
	// takes the error, pauses the queue, and leaves A legitimately HELD.
	// Sequencing on run:started makes which run hits the wall a fact rather
	// than a race.
	runA, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitRunEvent(t, runA, "run:started")
	runB, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}

	if name, st := log.waitTerminal(t, runA); name != "run:error" || !strings.Contains(st.Error, "usage limit") {
		t.Fatalf("limited run: got %s (%q), want run:error naming the usage limit", name, st.Error)
	}
	log.waitFor(t, "queue:paused")
	if qs := eng.QueueState(); !qs.Paused || !strings.Contains(qs.Reason, "usage limit") {
		t.Fatalf("QueueState = %+v, want paused with the limit as the reason", qs)
	}

	// The refusal must not be retried, and B must be HELD, not started: with
	// one slot free and nothing holding it, an unheld B would start within
	// microseconds — so a still-queued B after this interval is the pause.
	time.Sleep(150 * time.Millisecond)
	stub.mu.Lock()
	calls := stub.calls
	stub.mu.Unlock()
	if calls != 1 {
		t.Fatalf("stub ran %d times; want 1 (no retry of the refusal, B held)", calls)
	}

	eng.Resume()
	log.waitFor(t, "queue:resumed")
	if name, st := log.waitTerminal(t, runB); name != "run:done" {
		t.Fatalf("held run after Resume: got %s (%q), want run:done", name, st.Error)
	}
	if qs := eng.QueueState(); qs.Paused {
		t.Fatal("QueueState still paused after Resume")
	}
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v; want the held run's single report", len(all), err)
	}
}

func TestEngineStampsSpecOrigin(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, log, store, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("built-in run did not finish: %s", name)
	}
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if all[0].SpecOrigin != "" {
		t.Errorf("built-in report SpecOrigin = %q, want empty", all[0].SpecOrigin)
	}

	// Now the repo ships a spec that replaces that same built-in id.
	dir := filepath.Join(proj.Path, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "id = \"overview\"\nname = \"Overview\"\nenabled = true\nprompt = \"repo prompt for {{.ProjectName}}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "overview.toml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	runID2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := log.waitTerminal(t, runID2); name != "run:done" {
		t.Fatalf("project-spec run did not finish: %s", name)
	}
	all, err = store.List(proj.ID) // newest first
	if err != nil || len(all) != 2 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if all[0].SpecOrigin != string(module.OriginProject) {
		t.Errorf("report from a repo-supplied spec: SpecOrigin = %q, want %q",
			all[0].SpecOrigin, module.OriginProject)
	}
	// It must survive the sidecar round trip — the whole point of storing it
	// rather than deriving it at display time from a spec that may be gone.
	reloaded, _, err := store.Get(proj.ID, all[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.SpecOrigin != string(module.OriginProject) {
		t.Errorf("SpecOrigin did not survive the sidecar: %q", reloaded.SpecOrigin)
	}
	// Sanity: the repo spec really did drive the run, so the assertion above is
	// about provenance and not about a silently-ignored override.
	_, prompts := stub.snapshot()
	if !strings.Contains(prompts[len(prompts)-1], "repo prompt for") {
		t.Error("the project spec's prompt was not the one that ran")
	}
}

// The session spend cap refuses new work once this process has billed past the
// ceiling. Checked at ENQUEUE, so a refusal is a plain error with no phantom
// pending state and no event traffic for the UI to reconcile.
// The case the enqueue-time check alone cannot cover: a bulk action ("Regenerate
// stale (N)") admits its whole batch in one synchronous loop, BEFORE any run has
// finished and recorded a cent, so every enqueue passes a check against the spend
// so far. Without the second check at slot acquisition the entire batch runs and
// the cap does nothing — the overshoot is the batch, not one run. With it, the
// queued runs refuse once those ahead of them cross the line.
func TestEngineSpendCapStopsAnAdmittedBatch(t *testing.T) {
	// Concurrency 1 so the batch is strictly sequential and the cap is crossed by
	// the second run: 3 × $0.75 against a $1.00 cap.
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, costUSD: 0.75}
	eng, log, _, proj := newHarnessSpend(t, stub, 1, 1.00)

	var ids []string
	for i := 0; i < 4; i++ {
		id, err := eng.Enqueue(proj.ID, "overview", nil)
		if err != nil {
			break // a later enqueue may legitimately refuse once spend has landed
		}
		ids = append(ids, id)
	}
	if len(ids) < 3 {
		t.Fatalf("expected the batch to be admitted before any spend landed, got %d", len(ids))
	}
	refused := 0
	for _, id := range ids {
		_, st := log.waitTerminal(t, id)
		if strings.Contains(st.Error, "session spend limit reached") {
			refused++
		}
	}

	// Exactly the runs that fit are billed; the rest refused AFTER admission.
	if spent := eng.SpentUSD(); spent > 1.75 {
		t.Errorf("SpentUSD = %v — the batch blew past the $1.00 cap; the slot-acquisition re-check is not holding", spent)
	}
	if refused == 0 {
		t.Error("no queued run reported the spend limit — an admitted batch ran unchecked")
	}
}

func TestEngineRefusesPastSpendCap(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, costUSD: 0.75}
	eng, log, store, proj := newHarnessSpend(t, stub, 1, 1.00)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatalf("first run must be allowed: %v", err)
	}
	log.waitTerminal(t, runID)
	if spent := eng.SpentUSD(); spent != 0.75 {
		t.Fatalf("SpentUSD = %v, want 0.75", spent)
	}

	// Still under the cap, so this one is allowed: the cap bounds spend BETWEEN
	// invocations and may be overshot by one run rather than killing it mid-flight.
	runID2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatalf("second run is still under the cap: %v", err)
	}
	log.waitTerminal(t, runID2)

	_, err = eng.Enqueue(proj.ID, "overview", nil)
	if err == nil {
		t.Fatal("Enqueue past the cap must fail")
	}
	if !strings.Contains(err.Error(), "max_spend_usd_per_session") {
		t.Errorf("the error should name the config key to raise; got %v", err)
	}
	// Q&A funnels through the same check.
	all, err := store.List(proj.ID)
	if err != nil || len(all) == 0 {
		t.Fatal("expected stored reports")
	}
	if _, err := eng.Ask(proj.ID, all[0].ID, "q?", nil); err == nil {
		t.Error("Ask past the cap must fail too")
	}

	// 0 disables the cap entirely.
	eng2, _, _, proj2 := newHarnessSpend(t, &stubAgent{outputs: []string{"# Overview\nbody"}}, 1, 0)
	eng2.recordUsage(agent.Result{CostUSD: 1000}, "p", "m", "run")
	if _, err := eng2.Enqueue(proj2.ID, "overview", nil); err != nil {
		t.Errorf("spendCap 0 means no cap; got %v", err)
	}
}

// Concurrency is a count of billed subprocesses, so config.json must not be able
// to ask for an unbounded number of them by typo.
func TestNewEngineClampsConcurrency(t *testing.T) {
	for _, tc := range []struct{ ask, want int }{
		{0, 1}, {-5, 1}, {2, 2}, {MaxConcurrency, MaxConcurrency}, {5000, MaxConcurrency},
	} {
		eng := NewEngine(context.Background(), nil, "", nil, nil, nil, tc.ask, 0, 0, func(string, any) {}, nil)
		if got := cap(eng.sem); got != tc.want {
			t.Errorf("concurrency %d -> %d slots, want %d", tc.ask, got, tc.want)
		}
	}
	// A negative spend cap means "no cap", not a cap of -1 that refuses everything.
	eng := NewEngine(context.Background(), nil, "", nil, nil, nil, 1, 0, -3, func(string, any) {}, nil)
	if err := eng.checkSpend(); err != nil {
		t.Errorf("a negative spend cap must disable the cap, not refuse every run: %v", err)
	}
}

// A multi-report run is all-or-nothing. If the second report fails to save, the
// first must not survive: LatestRun selects by newest runID, so a half-saved run
// would become the next drift module's prior: baseline — arriving silently and
// looking complete, which is exactly the half-a-baseline starvation resolveFeeds
// injects whole runs to avoid.
//
// The failure is staged through Save's own path-segment guard rather than by
// breaking the filesystem: a report id of ".." matches the output protocol's
// marker charset but is refused by report.safeSeg, so report one commits and
// report two fails deterministically, on the real code path, with no chmod games.
func TestEngineRollsBackAPartiallySavedRun(t *testing.T) {
	body := "===REPORT id=good===\nfirst body\n===END===\n" +
		"===REPORT id=..===\nsecond body\n===END===\n"
	stub := &stubAgent{outputs: []string{body}}
	eng, _, store, proj := newHarness(t, stub, 1)

	spec := &module.Spec{
		ID: "twoparts", Name: "Two parts", Kind: module.KindMarkdown,
		Prompt: "irrelevant", AllowedTools: []string{"Read", "Grep", "Glob"},
		Reports: []module.ReportDecl{
			{ID: "good", Title: "Good", Kind: module.KindMarkdown},
			{ID: "..", Title: "Unsaveable", Kind: module.KindMarkdown},
		},
	}

	metas, err := eng.execute(context.Background(), "run-rollback-1", proj, spec, stub, "stub", nil, nil, nil)
	if err == nil {
		t.Fatal("a run whose second report cannot be saved must fail")
	}
	if metas != nil {
		t.Errorf("a failed run must return no metas, got %d", len(metas))
	}
	if !strings.Contains(err.Error(), "rolled back") {
		t.Errorf("the error should say the run was rolled back, got %v", err)
	}

	// The decisive assertion: nothing from this run is left in the store, so no
	// prior: feed can pick it up as a baseline.
	all, lerr := store.List(proj.ID)
	if lerr != nil {
		t.Fatal(lerr)
	}
	for _, m := range all {
		if m.RunID == "run-rollback-1" || m.ModuleID == "twoparts" {
			t.Errorf("report %s from the failed run survived the rollback", m.ID)
		}
	}

	// And the store is left clean enough that LatestRun sees nothing for it.
	run, rerr := store.LatestRun(proj.ID, "twoparts")
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(run) != 0 {
		t.Errorf("LatestRun still reports %d report(s) for the rolled-back run", len(run))
	}
}

// The working-tree sentinel must survive resolveParams: it is not a commit, so
// rev-parse would fail it, and the DISPLAY label has to read as prose because it
// lands in the prompt ("between HEAD and the uncommitted working tree").
func TestEngineWorktreeRefReachesTheFeed(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Digest\nbody"}}
	eng, log, store, proj := newHarness(t, stub, 1)

	// Uncommitted work for the feed to find: a tracked edit and an untracked file.
	if err := os.WriteFile(filepath.Join(proj.Path, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj.Path, "fresh.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runID, err := eng.Enqueue(proj.ID, "change-digest", map[string]string{
		"from": "HEAD", "to": project.WorktreeRef, "audience": "reviewer",
	})
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("worktree review: got %s (%q), want run:done", name, st.Error)
	}

	stub.mu.Lock()
	prompt := stub.prompts[0]
	stub.mu.Unlock()
	if !strings.Contains(prompt, "UNCOMMITTED WORKING TREE") {
		t.Error("the worktree feed did not reach the prompt")
	}
	if !strings.Contains(prompt, "fresh.go") {
		t.Error("the untracked file was not listed in the prompt")
	}
	// The label, not the sentinel, is what the reader sees.
	if strings.Contains(prompt, project.WorktreeRef) {
		t.Errorf("the raw %q sentinel leaked into the prompt", project.WorktreeRef)
	}
	if !strings.Contains(prompt, "uncommitted working tree") {
		t.Error("Refs.to should render as prose for the reader")
	}

	// And the report that describes uncommitted work is stamped dirty.
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
	if !all[0].Dirty {
		t.Error("a working-tree digest must carry the dirty stamp")
	}
}

// The WIRING half of git cancellability (the helpers' own half is
// TestGitHonorsCallerCancellation in internal/project): the run's context must
// actually reach the feed and param phases, not just be available to them.
//
// This is the gap that would let a canceled run keep spending. Feeds run BEFORE the
// agent, so nothing the agent-level cancellation covers touches them: with the
// git helpers on context.Background(), Cancel could not interrupt feed resolution
// and neither could max_run_minutes — the run sat in its concurrency slot until
// git finished on its own. Asserted by calling the two resolvers directly with an
// already-canceled context, which is deterministic; driving it through Enqueue
// would race the feeds to completion on a repo this small.
//
// A signature alone would not pin this: resolveFeeds could still hand
// context.Background() down and every other test would stay green.
func TestEngineFeedResolutionHonorsRunCancellation(t *testing.T) {
	stub := &stubAgent{outputs: []string{"irrelevant"}}
	eng, _, _, proj := newHarness(t, stub, 2)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// hotspots carries churn + gitlog feeds, so resolveFeeds must spend git.
	spec, err := eng.modules.GetFor(proj.ID, "hotspots")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.resolveFeeds(ctx, proj, spec, map[string]string{}, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("resolveFeeds must propagate the run's cancellation, got %v", err)
	}

	// change-digest's `from`/`to` are ref params, so resolveParams spends git too
	// (rev-parse per ref) — a canceled run must not silently resolve them either.
	spec, err = eng.modules.GetFor(proj.ID, "change-digest")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = eng.resolveParams(ctx, proj, spec, map[string]string{
		"from": "HEAD~1", "to": "HEAD", "audience": "reviewer",
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("resolveParams must propagate the run's cancellation, got %v", err)
	}

	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("no agent call should happen on a canceled run, got %d", calls)
	}
}

// Teardown must REFUSE new work, not merely cancel what is already running.
//
// Two failures this pairing prevents: (1) an e.wg.Add outside the mutex that
// CancelAll's wg.Wait is ordered against is documented sync.WaitGroup misuse —
// "Add called concurrently with Wait" — and can panic the app on quit rather
// than just miss a cancellation; (2) nothing would stop a run admitted DURING
// teardown from spawning a `claude` child after the bounded join had already
// given up, leaving it orphaned to launchd and still billing. Both close the
// same way: the closing flag is read in the same critical section that raises
// the WaitGroup.
func TestEngineRefusesNewWorkAfterCancelAll(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, _, store, proj := newHarness(t, stub, 2)

	eng.CancelAll()

	if _, err := eng.Enqueue(proj.ID, "overview", nil); !errors.Is(err, ErrShuttingDown) {
		t.Errorf("Enqueue after CancelAll: want ErrShuttingDown, got %v", err)
	}
	// A Q&A turn spends the same allowance and spawns the same child, so it is
	// gated too — a project ask (empty report id) needs no stored report.
	if _, err := eng.AskProject(proj.ID, "why?", nil); !errors.Is(err, ErrShuttingDown) {
		t.Errorf("AskProject after CancelAll: want ErrShuttingDown, got %v", err)
	}
	// The refusal has to be the reason nothing ran — not luck about scheduling.
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("no agent may be spawned during teardown, got %d call(s)", calls)
	}
	if metas, _ := store.List(proj.ID); len(metas) != 0 {
		t.Errorf("a refused run must not produce reports, got %d", len(metas))
	}

	// CancelAll is idempotent and must stay joinable after the flag is set.
	done := make(chan struct{})
	go func() { eng.CancelAll(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("second CancelAll did not return")
	}
}

// A panicking emit must not take the app down — and must not take the RUN down
// either. Emit reaches into the webview, so teardown is exactly when it can
// misbehave, and it is called from two places that would otherwise have no
// protection: the recover handler that reports a contained panic (a panicking
// emit would escape the very handler meant to contain panics) and the event
// drainer goroutine, which has no recover of its own.
//
// The recovery is per-CALL rather than per-goroutine on purpose: a recover
// around the drainer's `range events` loop would abandon the channel, and
// ag.Run would then block writing into a full buffer. So the assertion is not
// merely "no crash" — it is that the run still completes and PERSISTS, with
// every single emit panicking.
func TestEngineSurvivesAPanickingEmit(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	var emitted int64
	panicEmit := func(name string, data any) {
		atomic.AddInt64(&emitted, 1)
		panic("emit exploded: " + name)
	}
	eng, store, proj := newHarnessEmit(t, stub, 2, 0, 0, panicEmit, nil)

	if _, err := eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Fatal(err)
	}

	// No events can be observed (every emit panics), so wait on the artifact —
	// and on the emit COUNT, which is the other thing asserted. Both, because
	// run:done is emitted AFTER Save: polling only for the report file breaks out
	// of the wait between run:event and run:done, so reading the counter there
	// samples a sequence still in progress and sees 3 — which makes this test
	// fail ~40% of the time under -race (measured), reporting a containment
	// failure that has not happened. The lifecycle the count
	// stands for: run:queued, run:started, at least one run:event, run:done.
	const wantEmits = 4
	deadline := time.Now().Add(10 * time.Second)
	var metas []report.Meta
	for time.Now().Before(deadline) {
		metas, _ = store.List(proj.ID)
		if len(metas) > 0 && atomic.LoadInt64(&emitted) >= wantEmits {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(metas) != 1 {
		t.Fatalf("the run must complete and save despite every emit panicking, got %d report(s)", len(metas))
	}
	// The drainer kept draining rather than dying on its first event.
	if n := atomic.LoadInt64(&emitted); n < wantEmits {
		t.Errorf("expected the lifecycle to keep emitting through the panics, got %d call(s)", n)
	}
}

// A runID becomes part of a report's FILENAME, and the store's uniqueness
// argument rests on it. seq alone restarts at 0 every launch, so a relaunch
// inside the same wall-clock second that re-runs the same module at the same
// commit would rebuild the identical stem and silently overwrite the older report —
// the failure TestSaveDistinguishesRunsInTheSameSecond pins one layer up, which
// no engine-level test could see because both halves looked correct in isolation.
func TestEngineRunIDsCarryProcessEntropy(t *testing.T) {
	// The mechanism: a fresh nonce per process. Two draws from the same code path
	// must differ, or the nonce is decoration and restarts still collide.
	if a, b := newProcNonce(), newProcNonce(); a == b {
		t.Errorf("newProcNonce is not random (%q twice) — restarts would still collide", a)
	}

	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, _, _, proj := newHarness(t, stub, 2)
	a, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Errorf("two runs share a run id (%q)", a)
	}
	// Both ids must carry THIS process's nonce...
	for _, id := range []string{a, b} {
		if !strings.Contains(id, procNonce) {
			t.Errorf("run id %q does not carry the process nonce %q", id, procNonce)
		}
		// ...and stay a safe filesystem segment, since report.Save re-guards it
		// and refuses anything else (see TestSaveRejectsUnsafeRunID).
		if !safeSegRe.MatchString(id) || strings.Contains(id, "..") {
			t.Errorf("run id %q is not a safe path segment", id)
		}
	}
}

var safeSegRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// The spend cap is a decision about money, so both ways of changing your mind
// have to work WITHIN the session — a relaunch-only route would ask the user to
// destroy every in-flight run and the activity log in order to record "yes, I
// meant to spend this".
//
// Two properties, and the second is the one a user reaches for first: raising
// the ceiling, and — because 0 means "no limit" everywhere else in the app —
// clearing it entirely.
func TestEngineSpendCapAndTotalAreLive(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, costUSD: 0.75}
	eng, log, _, proj := newHarnessSpend(t, stub, 1, 1.00)

	// Spend past the $1.00 ceiling, then confirm the next run is refused.
	id, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := log.waitTerminal(t, id); name != "run:done" {
		t.Fatalf("first run did not finish: %s", name)
	}
	id2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err) // $0.75 < $1.00, so this one is still admitted
	}
	log.waitTerminal(t, id2) // let its spend land before asserting the refusal
	if _, err = eng.Enqueue(proj.ID, "overview", nil); err == nil {
		t.Fatal("expected a refusal once spend passed the cap")
	} else if !strings.Contains(err.Error(), "session spend limit reached") {
		t.Fatalf("unexpected refusal: %v", err)
	}
	// The message must not send the user off to restart the app — that is the
	// workflow this test exists to remove.
	if _, err = eng.Enqueue(proj.ID, "overview", nil); err != nil &&
		strings.Contains(err.Error(), "restart") {
		t.Errorf("the refusal still tells the user to restart: %v", err)
	}

	// (1) Resetting the total re-opens the queue, with the cap still enforced.
	eng.ResetSpend()
	if got := eng.SpentUSD(); got != 0 {
		t.Errorf("SpentUSD after reset = %v, want 0", got)
	}
	if _, err = eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Errorf("a reset session must accept work again: %v", err)
	}

	// (2) A cap of 0 is NO limit, applied the moment it is set — not at the next
	// launch. Spend far past the old ceiling first, so a stale cap would refuse.
	eng.SetSpendCap(0)
	for eng.SpentUSD() < 5 {
		eng.recordUsage(agent.Result{CostUSD: 1}, "p", "m", "run")
	}
	if got := eng.SpendCap(); got != 0 {
		t.Errorf("SpendCap = %v, want 0", got)
	}
	if _, err = eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Errorf("cap 0 must mean no limit, got refusal: %v", err)
	}

	// And a cap set back to a positive value starts enforcing again.
	eng.SetSpendCap(1.00)
	if _, err = eng.Enqueue(proj.ID, "overview", nil); err == nil {
		t.Error("restoring a cap below the spend so far must refuse again")
	}
	// A negative cap is normalised to 0 (no limit), never to a ceiling that
	// refuses everything.
	eng.SetSpendCap(-5)
	if got := eng.SpendCap(); got != 0 {
		t.Errorf("SpendCap(-5) = %v, want 0", got)
	}
}

// The session panel shows tokens beside the money, and both come from the engine
// for the same reason: they count every billed ATTEMPT, which summing stored
// reports in the UI cannot do. Two rules hold that readout honest.
func TestEngineSessionTokens(t *testing.T) {
	eng, _, _, _ := newHarness(t, &stubAgent{outputs: []string{"body"}}, 1)

	in, out, cached := eng.SessionTokens()
	if in|out|cached != 0 {
		t.Fatalf("a fresh engine should report no tokens, got %d/%d/%d", in, out, cached)
	}

	// (1) Tokens accrue INDEPENDENTLY of cost. An agent that reports tokens but
	// no dollars (Codex — see agent.Result) must not have its whole usage
	// record dropped for lack of a price, which is what a single `cost > 0` guard
	// over the record would do.
	eng.recordUsage(agent.Result{TokensIn: 100, TokensOut: 20, TokensCached: 900}, "p", "m", "run")
	eng.recordUsage(agent.Result{CostUSD: 0.5, TokensIn: 50, TokensOut: 5}, "p", "m", "run")
	in, out, cached = eng.SessionTokens()
	if in != 150 || out != 25 || cached != 900 {
		t.Errorf("SessionTokens = %d/%d/%d, want 150/25/900", in, out, cached)
	}
	if got := eng.SpentUSD(); got != 0.5 {
		t.Errorf("SpentUSD = %v, want only the priced attempt's 0.5", got)
	}

	// (2) Reset clears tokens too. Zeroing the money alone would leave the panel
	// reading "$0.00 · 1.1k tok" — a statement that those tokens were free.
	eng.ResetSpend()
	in, out, cached = eng.SessionTokens()
	if in|out|cached != 0 || eng.SpentUSD() != 0 {
		t.Errorf("after ResetSpend: tokens %d/%d/%d, spend %v — want all zero",
			in, out, cached, eng.SpentUSD())
	}
}

// Running out of turns is the failure that a plain retry serves worst: the same
// module, the same repository and the same ceiling reach it again, so the run
// bills twice and produces nothing. The session-less retry therefore escalates
// the budget instead of repeating the attempt, and a turn exhaustion that
// still reaches run:error must NAME the remedy — the global turn limit is
// live in Settings → Runs, and a ceiling you can only discover by hitting it
// is not something anyone can pace against (the same standard the spend cap's
// refusal sets). The limit is engine-owned and global, so the remedy applies
// to every spec origin alike: there is no per-spec ceiling left for the hint
// to route around.
func TestEngineMaxTurnsErrorNamesTheRemedy(t *testing.T) {
	// Session-less: both the attempt and the escalated retry exhaust.
	stub := &stubAgent{
		outputs: []string{"", ""},
		errs: []error{
			fmt.Errorf("%w: reached max turns", agent.ErrMaxTurns),
			fmt.Errorf("%w: reached max turns", agent.ErrMaxTurns),
		},
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:error" {
		t.Fatalf("got %s, want run:error", name)
	}
	if !strings.Contains(st.Error, "turn limit") {
		t.Errorf("a double turn exhaustion should name the remedy; got %q", st.Error)
	}
	if !strings.Contains(st.Error, "ran out of turns") {
		t.Errorf("the wrap must keep the original failure text; got %q", st.Error)
	}
}

// A project-supplied spec parks and resumes like any other. A per-spec turn
// clamp would only be needed if specs declared their own budgets; they don't
// — the limit is global and engine-owned, so a cloned repo's TOML has no
// ceiling to escape, and every resume is a user click.
// (The read-only tool clamp on project specs is a separate boundary and
// stands — see docs/invariants/02.)
func TestEngineProjectSpecsParkToo(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Report\nbody"},
		errs:      []error{fmt.Errorf("%w: reached max turns", agent.ErrMaxTurns)},
		sessionID: "sess-proj",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	dir := filepath.Join(proj.Path, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "id = \"fromrepo\"\nname = \"From repo\"\nkind = \"markdown\"\nenabled = true\nprompt = \"x\"\n"
	if err := os.WriteFile(filepath.Join(dir, "fromrepo.toml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	runID, err := eng.Enqueue(proj.ID, "fromrepo", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resumed project-spec run should finish, got %s (%s)", name, st.Error)
	}
}

// The declared budget is the ASK-point: a run with a resumable session parks
// on its FIRST exhaustion — exactly one agent invocation, nothing automatic
// past the ceiling — and the user's Resume continues the SAME session under
// the LIVE limit as fresh per-invocation turns (equal to the original here,
// since nothing changed it — TestEngineResumeGrantsTheLiveTurnLimit covers the
// raised case), with a continuation
// prompt that does not resend the task (it is already in the transcript).
func TestEngineParksOnFirstExhaustion(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{fmt.Errorf("%w: reached max turns", agent.ErrMaxTurns)},
		sessionID: "sess-42",
	}
	eng, log, store, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)
	if calls, _ := stub.snapshot(); calls != 1 {
		t.Fatalf("parked after %d agent calls, want exactly 1 — nothing runs past the declared ceiling automatically", calls)
	}

	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("the resumed continuation should have succeeded, got %s: %s", name, st.Error)
	}
	resumes := stub.resumesSnapshot()
	if len(resumes) != 2 || resumes[0] != "" || resumes[1] != "sess-42" {
		t.Fatalf("resumes = %v, want a fresh first attempt and a resume of its session", resumes)
	}
	turns := stub.turnsSnapshot()
	if turns[1] != turns[0] {
		t.Errorf("continuation budget = %d, want the original %d — a resume grants the declared budget, never an escalated one", turns[1], turns[0])
	}
	_, prompts := stub.snapshot()
	if strings.Contains(prompts[1], prompts[0][:40]) {
		t.Errorf("continuation prompt resends the original task:\n%.200s", prompts[1])
	}
	if !strings.Contains(prompts[1], "Continue from where you stopped") {
		t.Errorf("continuation prompt should say what happened and what to do: %.200s", prompts[1])
	}
	if _, err := store.LatestRun(proj.ID, "overview"); err != nil {
		t.Errorf("resumed run not stored: %v", err)
	}
}

// A parked run holds no slot: it releases its semaphore slot (other runs
// proceed — at concurrency 1 this is the difference between a wait and a
// deadlock), surfaces run:paused, and continues the same session when the
// user resumes.
func TestEngineParksAtTheCeilingAndResumes(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-park",
	}
	eng, log, _, proj := newHarness(t, stub, 1) // ONE slot — the park must free it

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	st := log.waitForRun(t, "run:paused", runID)
	// The chip's "+N" is the budget the run PARKED under (rec.Budget), which
	// for a first park is the global limit — not merely "some positive number".
	if st.Event == nil || st.Event.Type != agent.EventPaused || st.TurnBudget != DefaultTurnLimit {
		t.Fatalf("run:paused payload incomplete or wrong budget: %+v", st)
	}
	if parked := eng.Parked(); len(parked) != 1 || parked[0].RunID != runID {
		t.Fatalf("Parked() = %+v, want the one parked run", parked)
	}

	// The parked run holds no slot: a second run on the single-slot engine
	// must complete while the first waits.
	second, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st2 := log.waitTerminal(t, second); name != "run:done" {
		t.Fatalf("second run should complete while the first is parked, got %s (%s)", name, st2.Error)
	}

	if err := eng.ResumeRun("no-such-run"); err == nil {
		t.Error("resuming an unknown run must error, not silently no-op")
	}
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st3 := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resumed run should finish, got %s (%s)", name, st3.Error)
	}
	resumes := stub.resumesSnapshot()
	last := resumes[len(resumes)-1]
	if last != "sess-park" {
		t.Errorf("post-park attempt resumed %q, want the parked session", last)
	}
	if parked := eng.Parked(); len(parked) != 0 {
		t.Errorf("Parked() after resume = %+v, want empty", parked)
	}
}

// A continuation after a park is an attempt like any other, so its
// validation failure gets the run's ONE retry — into the same session, with
// the failure appended — exactly as a first attempt's would: attempt 1 parks,
// the resume emits an invalid diagram, the retry emits a valid one and the
// report is saved. Three agent invocations, one "retrying:" event.
func TestEngineResumedRunStillGetsRetryOnce(t *testing.T) {
	valid := "erDiagram\n  USER ||--o{ ORDER : places"
	stub := &stubAgent{
		outputs:   []string{"", "not a diagram at all", valid},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-retry",
	}
	eng, lg, store, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "data-model", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", runID)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, runID)
	if name != "run:done" {
		t.Fatalf("resumed run whose continuation failed validation once must finish after its retry, got %s (%s)", name, st.Error)
	}
	if len(st.Reports) != 1 {
		t.Fatalf("want 1 report, got %d", len(st.Reports))
	}
	calls, prompts := stub.snapshot()
	if calls != 3 {
		t.Fatalf("want exactly 3 agent invocations (park, continuation, retry), got %d", calls)
	}
	if !strings.Contains(prompts[2], "failed validation") || !strings.Contains(prompts[2], "mermaid") {
		t.Errorf("retry prompt lacks the validation error: %q", prompts[2])
	}
	// The retry continues the SAME session — the exploration lives there — and
	// carries only the failure, never the task again.
	if resumes := stub.resumesSnapshot(); resumes[2] != "sess-retry" {
		t.Errorf("retry resumed %q, want the parked session", resumes[2])
	}
	if strings.Contains(prompts[2], "Produce exactly these reports") {
		t.Errorf("retry into a resumed session must not resend the task:\n%s", prompts[2])
	}
	retrying := 0
	lg.mu.Lock()
	for _, e := range lg.events {
		if e.st.RunID == runID && e.name == "run:event" && e.st.Event != nil && strings.HasPrefix(e.st.Event.Text, "retrying:") {
			retrying++
		}
	}
	lg.mu.Unlock()
	if retrying != 1 {
		t.Errorf("want exactly one retrying: event, got %d", retrying)
	}
	if _, err := store.LatestRun(proj.ID, "data-model"); err != nil {
		t.Errorf("retried run not stored: %v", err)
	}
	// Every billed attempt counts (invariant 13): three invocations, two of
	// them billed by the stub (the refused first one bills nothing).
	if m := st.Reports[0]; m.CostUSD < 0.019 || m.CostUSD > 0.021 {
		t.Errorf("CostUSD = %v, want the two billed attempts summed (0.02)", m.CostUSD)
	}
}

// "Exactly one retry per run" holds across the park: a run whose FIRST
// attempt spent the retry gets none after resuming, and a continuation's
// second validation failure is terminal.
func TestEngineResumedRunRetryIsSpentOnce(t *testing.T) {
	// Attempt 1 fails validation → retry (spent) → parks → continuation fails
	// validation → terminal, no third attempt.
	stub := &stubAgent{
		outputs:   []string{"not a diagram", "", "still not a diagram", "erDiagram\n  A ||--o{ B : x"},
		errs:      []error{nil, agent.ErrMaxTurns},
		sessionID: "sess-once",
	}
	eng, lg, _, proj := newHarness(t, stub, 1)
	runID, err := eng.Enqueue(proj.ID, "data-model", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", runID)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, runID)
	if name != "run:error" || !strings.Contains(st.Error, "mermaid") {
		t.Fatalf("a second validation failure after the retry was spent must be terminal, got %s (%s)", name, st.Error)
	}
	if calls, _ := stub.snapshot(); calls != 3 {
		t.Errorf("want 3 invocations (failed, retry→park, continuation), got %d — a fourth would be a second retry", calls)
	}

	// The other order: park → continuation fails → retry (spent) → fails again
	// → terminal.
	stub2 := &stubAgent{
		outputs:   []string{"", "not a diagram", "still not a diagram", "erDiagram\n  A ||--o{ B : x"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-twice",
	}
	eng2, lg2, _, proj2 := newHarness(t, stub2, 1)
	runID2, err := eng2.Enqueue(proj2.ID, "data-model", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg2.waitForRun(t, "run:paused", runID2)
	if err := eng2.ResumeRun(runID2); err != nil {
		t.Fatal(err)
	}
	name, st = lg2.waitTerminal(t, runID2)
	if name != "run:error" || !strings.Contains(st.Error, "mermaid") {
		t.Fatalf("a retry that fails validation again must be terminal, got %s (%s)", name, st.Error)
	}
	if calls, _ := stub2.snapshot(); calls != 3 {
		t.Errorf("want 3 invocations (park, continuation, one retry), got %d", calls)
	}
}

// A Resume that trips the spend cap RE-PARKS instead of failing terminally.
// The refusal names a remedy (raise the cap, reset the session total) the
// user applies and then clicks Resume again — a terminal error here would
// destroy the parked session the remedy was meant to rescue, and the paid
// exploration would have to be re-bought.
func TestEngineParkedResumeSpendRefusalReparks(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-spend",
	}
	eng, log, _, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)

	// Bill some session spend while the run is parked, then set the cap below
	// it so the resume-side spend check refuses.
	second, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, second); name != "run:done" {
		t.Fatalf("filler run: %s (%s)", name, st.Error)
	}
	eng.SetSpendCap(0.005)

	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	log.waitForRunCount(t, "run:paused", runID, 2)
	parked := eng.Parked()
	if len(parked) != 1 || parked[0].RunID != runID {
		t.Fatalf("Parked() after a spend-refused resume = %+v, want the run still parked", parked)
	}
	if parked[0].Event == nil || !strings.Contains(parked[0].Event.Text, "resume blocked") {
		t.Errorf("the re-parked chip should say why: %+v", parked[0].Event)
	}

	// The remedy applied — the SAME park resumes and completes.
	eng.SetSpendCap(0)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resume after lifting the cap should finish, got %s (%s)", name, st.Error)
	}
	resumes := stub.resumesSnapshot()
	if last := resumes[len(resumes)-1]; last != "sess-spend" {
		t.Errorf("the rescued resume continued %q, want the parked session", last)
	}
}

// The wall-clock ceiling pauses while a run is parked: max_run_minutes bounds
// AGENT time, and the park waits on the USER — under a fixed deadline a run
// parked past the ceiling would expire mid-park, or hand Resume a pre-expired
// context that fails before the continuation does anything. Here the run
// parks for several times its entire wall-clock budget and must still resume
// and complete.
func TestEngineRunClockPausesWhileParked(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-clock",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	// The budget must comfortably exceed the attempt's own pre-park work —
	// HEAD/dirty checks and feeds are real git subprocesses that cost tens of
	// milliseconds under -race — while staying well under the parked sleep, so
	// the assertion stays "a park does not burn wall clock", not a race
	// against subprocess latency.
	eng.SetRunTimeout(600 * time.Millisecond)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)
	// Sit parked well past the whole budget. With a running clock this is
	// where the deadline fires and the park dies on its own.
	time.Sleep(1500 * time.Millisecond)
	if parked := eng.Parked(); len(parked) != 1 {
		t.Fatalf("the park itself expired on the wall clock: Parked() = %+v", parked)
	}
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resumed run should finish on paused-clock time, got %s (%s)", name, st.Error)
	}
}

// Canceling a parked run must wake it into its terminal error without a third
// agent attempt — the park waits on the run's own ctx like everything else.
func TestEngineParkedRunCancels(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", ""},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-c",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	log.waitForRun(t, "run:paused", runID)
	before, _ := stub.snapshot()
	eng.Cancel(runID)
	if name, st := log.waitTerminal(t, runID); name != "run:error" || st.Error != "canceled" {
		t.Fatalf("canceled parked run should end in run:error %q, got %s %q", "canceled", name, st.Error)
	}
	if after, _ := stub.snapshot(); after != before {
		t.Errorf("a canceled park ran the agent again (%d → %d calls)", before, after)
	}
}

// A resume after HEAD moved is refused: the run's commit stamp was resolved at
// start, and a report generated across two trees under one stamp would be
// wrong in a way no disclosure can repair.
func TestEngineParkedResumeRefusesMovedHead(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", ""},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-h",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	log.waitForRun(t, "run:paused", runID)

	cmd := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "moved while parked")
	cmd.Dir = proj.Path
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}

	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:error" || !strings.Contains(st.Error, "moved") {
		t.Fatalf("want a refusal naming the moved repository, got %s (%q)", name, st.Error)
	}
}

// The adapter's turn meter reaches run:event as Turns/TurnBudget — state on
// the turn's own content events, never a log line per turn.
func TestEngineForwardsTurnMeter(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, emitTurns: 3}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done, got %s (%s)", name, st.Error)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	var seen bool
	for _, e := range log.events {
		if e.st.RunID != runID || e.name != "run:event" {
			continue
		}
		if e.st.Event != nil && e.st.Event.Type == agent.EventTurn {
			t.Errorf("EventTurn forwarded as its own run:event — that is a log line per turn")
		}
		if e.st.Turns == 3 && e.st.TurnBudget > 0 {
			seen = true
		}
	}
	if !seen {
		t.Error("no run:event carried the turn meter (Turns=3 with a budget)")
	}
}

// A QUIT while parked keeps the record on disk — surviving the quit is the
// point — while a USER cancel removes it: the run is no longer parked, and a
// relaunch must not offer a session the user already abandoned.
func TestEngineParkRecordSurvivesQuitButNotCancel(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", ""},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-quit",
	}
	eng, lg, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	lg.waitForRun(t, "run:paused", runID)

	eng.CancelAll() // the quit path: closing is set before the ctx cancels; it joins the worker
	// A park the quit interrupted is NOT terminal — the record survives and the
	// next launch offers it — so no run:error: otherwise the history would carry
	// this run id as "canceled" and, after the resume, as "done".
	for _, n := range lg.names(runID) {
		if n == "run:error" || n == "run:done" {
			t.Fatalf("a park kept across a quit must emit no terminal event; got %s", n)
		}
	}
	if h := eng.RunHistory(proj.ID, 10); len(h.Records) != 0 {
		t.Fatalf("a park kept across a quit must leave no history record; got %+v", h.Records)
	}
	recs, err := loadParkedFile()
	if err != nil || len(recs) != 1 || recs[0].RunID != runID || recs[0].SessionID != "sess-quit" {
		t.Fatalf("quit must keep the parked record on disk; got %v (err %v)", recs, err)
	}

	// The user-cancel variant, on a fresh engine in the same HOME.
	stub2 := &stubAgent{
		outputs:   []string{"", ""},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-cancel",
	}
	lg2 := &eventLog{}
	eng2 := secondEngine(t, stub2, lg2)
	run2, _ := eng2.Enqueue(proj.ID, "overview", nil)
	lg2.waitForRun(t, "run:paused", run2)
	eng2.Cancel(run2)
	if name, _ := lg2.waitTerminal(t, run2); name != "run:error" {
		t.Fatalf("want run:error on cancel, got %s", name)
	}
	recs, _ = loadParkedFile()
	for _, r := range recs {
		if r.RunID == run2 {
			t.Errorf("a user-canceled park must not survive to the next launch: %+v", r)
		}
	}
}

// secondEngine builds another engine in the CURRENT harness HOME — the
// "relaunch" half of the restart tests. Registries and store re-read the same
// on-disk state a real relaunch would.
func secondEngine(t *testing.T, ag agent.Agent, lg *eventLog) *Engine {
	t.Helper()
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	return NewEngine(context.Background(), map[string]agent.Agent{"stub": ag}, "stub", modules, projects, store, 1, 0, 0, lg.emit, nil)
}

// The full relaunch loop: a hand-written parked.json (the state a quit leaves)
// is restored, offered, and resumed — the continuation runs against the SAVED
// session under the ORIGINAL run id, and the artifact's usage includes what
// the pre-relaunch attempts billed.
func TestEngineRestoredParkResumes(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, sessionID: "sess-new"}
	eng, lg, store, proj := newHarness(t, stub, 1)

	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	rec := parkedRecord{
		RunID: "run-restored-1", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha,
		Usage: report.Usage{CostUSD: 0.05, TokensIn: 100}, ParkedAt: time.Now(),
	}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}

	eng.RestoreParked()
	parked := eng.Parked()
	if len(parked) != 1 || parked[0].RunID != "run-restored-1" || parked[0].TurnBudget != 30 {
		t.Fatalf("Parked() after restore = %+v", parked)
	}

	if err := eng.ResumeRun("run-restored-1"); err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, "run-restored-1")
	if name != "run:done" {
		t.Fatalf("restored resume should finish, got %s (%s)", name, st.Error)
	}
	// The continuation resumed the SAVED session under its saved budget.
	resumes := stub.resumesSnapshot()
	if len(resumes) != 1 || resumes[0] != "sess-old" {
		t.Fatalf("resumes = %v, want the saved session", resumes)
	}
	// The chip above reported the SAVED budget (what the run parked under); the
	// continuation runs under the LIVE limit — the remedy the park message and
	// the Settings hint name is "raise the limit and Resume", relaunch or not
	// (TestEngineResumeGrantsTheLiveTurnLimit covers the in-session path).
	if turns := stub.turnsSnapshot(); turns[0] != DefaultTurnLimit {
		t.Errorf("continuation budget = %d, want the live limit %d", turns[0], DefaultTurnLimit)
	}
	// The artifact keeps the original run id and SUMS the pre-relaunch spend.
	m := st.Reports[0]
	if m.RunID != "run-restored-1" {
		t.Errorf("RunID = %q, want the parked run's own id", m.RunID)
	}
	if m.CostUSD < 0.059 || m.CostUSD > 0.061 { // 0.05 saved + 0.01 continuation
		t.Errorf("CostUSD = %v, want the saved spend summed with the continuation's", m.CostUSD)
	}
	if m.TokensIn != 100+stubTokensIn {
		t.Errorf("TokensIn = %d, want saved 100 + continuation %d", m.TokensIn, stubTokensIn)
	}
	if _, err := store.LatestRun(proj.ID, "overview"); err != nil {
		t.Errorf("restored run not stored: %v", err)
	}
	if recs, _ := loadParkedFile(); len(recs) != 0 {
		t.Errorf("parked.json should be empty after the resume, got %v", recs)
	}
}

// The restored path grants the same retry as the live one — into the saved
// session, once — and honours the record's Retried flag: a record whose run
// spent its retry before the relaunch gets none.
func TestEngineRestoredResumeGetsRetryOnce(t *testing.T) {
	valid := "erDiagram\n  USER ||--o{ ORDER : places"
	stub := &stubAgent{outputs: []string{"not a diagram", valid}, sessionID: "sess-new"}
	eng, lg, store, proj := newHarness(t, stub, 1)
	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	recs := []parkedRecord{
		{RunID: "run-retry-1", ProjectID: proj.ID, ModuleID: "data-model",
			SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()},
		{RunID: "run-spent-1", ProjectID: proj.ID, ModuleID: "data-model",
			SessionID: "sess-spent", Budget: 30, SHA: sha, Retried: true, ParkedAt: time.Now()},
	}
	if err := writeParkedFile(recs); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	if err := eng.ResumeRun("run-retry-1"); err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, "run-retry-1")
	if name != "run:done" || len(st.Reports) != 1 {
		t.Fatalf("restored continuation failing validation once must finish after its retry, got %s (%s)", name, st.Error)
	}
	resumes := stub.resumesSnapshot()
	if len(resumes) != 2 || resumes[0] != "sess-old" || resumes[1] != "sess-new" {
		t.Fatalf("resumes = %v, want the saved session then the continuation's own", resumes)
	}
	if _, err := store.LatestRun(proj.ID, "data-model"); err != nil {
		t.Errorf("retried restored run not stored: %v", err)
	}

	// The record that had spent its retry: one continuation, then terminal.
	stub.mu.Lock()
	stub.outputs = []string{"not a diagram"}
	stub.calls, stub.prompts, stub.resumes = 0, nil, nil
	stub.mu.Unlock()
	if err := eng.ResumeRun("run-spent-1"); err != nil {
		t.Fatal(err)
	}
	name, st = lg.waitTerminal(t, "run-spent-1")
	if name != "run:error" || !strings.Contains(st.Error, "mermaid") {
		t.Fatalf("a restored run that spent its retry before the relaunch gets none, got %s (%s)", name, st.Error)
	}
	if calls, _ := stub.snapshot(); calls != 1 {
		t.Errorf("want 1 invocation for the spent record, got %d", calls)
	}
}

// A restored PROJECT-spec park resumes like every other spec layer (invariant
// 02: the re-applied tool clamp is the boundary, not the turn budget). The
// refusal is reserved for a LAYER CHANGE while parked — a repo spec appearing
// under a run that parked as a builtin would take continuation turns into a
// prompt of a different trust class than the one that earned the park.
func TestEngineRestoredResumeHonorsOrigin(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# R\nbody"}, sessionID: "sess-new"}
	eng, lg, _, proj := newHarness(t, stub, 1)
	dir := filepath.Join(proj.Path, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "id = \"fromrepo\"\nname = \"From repo\"\nkind = \"markdown\"\nenabled = true\nprompt = \"x\"\n"
	if err := os.WriteFile(filepath.Join(dir, "fromrepo.toml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}

	// Parked AS a project spec → resumes.
	rec := parkedRecord{RunID: "run-po-1", ProjectID: proj.ID, ModuleID: "fromrepo",
		SessionID: "sess-old", Budget: 30, SHA: sha, Origin: module.OriginProject, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	if err := eng.ResumeRun("run-po-1"); err != nil {
		t.Fatalf("a project-spec park must resume after a relaunch: %v", err)
	}
	if name, st := lg.waitTerminal(t, "run-po-1"); name != "run:done" {
		t.Fatalf("restored project-spec resume should finish, got %s (%s)", name, st.Error)
	}

	// Parked as a BUILTIN, a repo spec shadowing it appeared while parked →
	// refused, and the message names the change.
	shadow := "id = \"overview\"\nname = \"Shadow\"\nkind = \"markdown\"\nenabled = true\nprompt = \"x\"\n"
	if err := os.WriteFile(filepath.Join(dir, "overview.toml"), []byte(shadow), 0o644); err != nil {
		t.Fatal(err)
	}
	rec2 := parkedRecord{RunID: "run-po-2", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old2", Budget: 30, SHA: sha, Origin: module.OriginBuiltin, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec2}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	err = eng.ResumeRun("run-po-2")
	if err == nil || !strings.Contains(err.Error(), "repository-supplied") {
		t.Fatalf("a layer change while parked must refuse the resume, got %v", err)
	}
}

// A restored resume runs under the agent the park was CREATED with, not the
// current default: a session id means nothing to any other adapter, and
// resolving the default here would destroy the record on a doomed invocation
// whenever the user switches agents between quit and relaunch. An unknown or
// unavailable saved agent is refused BEFORE the claim, so the record stays
// offered while the user fixes the named condition.
func TestEngineRestoredResumeUsesSavedAgent(t *testing.T) {
	a := &stubAgent{outputs: []string{"# Overview\nfrom a"}, sessionID: "sess-a"}
	b := &stubAgent{outputs: []string{"# Overview\nfrom b"}, sessionID: "sess-b"}
	lg := &eventLog{}
	t.Setenv("HOME", t.TempDir())
	repo := newTestRepo(t)
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	// Default agent is b; the park was created under a.
	eng := NewEngine(context.Background(), map[string]agent.Agent{"a": a, "b": b}, "b", modules, projects, store, 1, 0, 0, lg.emit, nil)

	sha, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	rec := parkedRecord{
		RunID: "run-agent-1", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Agent: "a", Budget: 30, SHA: sha, ParkedAt: time.Now(),
	}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	if err := eng.ResumeRun("run-agent-1"); err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, "run-agent-1"); name != "run:done" {
		t.Fatalf("restored resume should finish, got %s (%s)", name, st.Error)
	}
	if calls, _ := a.snapshot(); calls != 1 {
		t.Errorf("agent a (the park's creator) got %d calls, want 1", calls)
	}
	if calls, _ := b.snapshot(); calls != 0 {
		t.Errorf("agent b (the current default) got %d calls, want 0 — it cannot resume a's session", calls)
	}

	// An UNKNOWN saved agent refuses the resume and keeps the record offered.
	rec2 := parkedRecord{
		RunID: "run-agent-2", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old2", Agent: "gone", Budget: 30, SHA: sha, ParkedAt: time.Now(),
	}
	if err := writeParkedFile([]parkedRecord{rec2}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	err = eng.ResumeRun("run-agent-2")
	if err == nil || !strings.Contains(err.Error(), `agent "gone"`) {
		t.Fatalf("an unknown saved agent must refuse with the agent named, got %v", err)
	}
	if parked := eng.Parked(); len(parked) != 1 || parked[0].RunID != "run-agent-2" {
		t.Errorf("the refused record must stay offered, got %+v", parked)
	}
}

// A record must survive snapshots taken during the RESUME-GATE window: between
// the Resume click and the continuation actually starting, the run waits on
// slot/queue/spend/HEAD — minutes behind a busy slot — and a snapshot written
// by some other park in that window must keep it: were syncParkFile to skip
// resumed entries, a quit would lose the session despite the quit-keeps rule.
func TestEngineParkFileKeepsResumedRecordDuringGates(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-window",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)

	// Occupy the only slot so the resume blocks at acquisition, then snapshot
	// the way any other park would.
	eng.sem <- struct{}{}
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // let the worker reach sl.acquire
	eng.syncParkFile()
	recs, err := loadParkedFile()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].RunID != runID {
		t.Fatalf("parked.json during the resume-gate window = %+v, want the record kept", recs)
	}

	<-eng.sem // free the slot; the continuation proceeds
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resume should finish once the slot frees, got %s (%s)", name, st.Error)
	}
	if recs, _ := loadParkedFile(); len(recs) != 0 {
		t.Errorf("parked.json after the successful resume = %v, want empty", recs)
	}
}

// The restored twin of TestEngineParkedResumeSpendRefusalReparks: a restored
// record whose Resume trips the spend cap goes BACK to being offered — kept in
// memory and on disk — instead of being destroyed by the very refusal whose
// remedy the user is about to apply.
func TestEngineRestoredResumeSpendRefusalKeepsRecord(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody", "# Overview\nbody"}, sessionID: "sess-new"}
	eng, lg, _, proj := newHarness(t, stub, 1)

	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	rec := parkedRecord{
		RunID: "run-restored-2", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now(),
	}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	// Bill some session spend, then set the cap below it.
	filler, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, filler); name != "run:done" {
		t.Fatalf("filler run: %s (%s)", name, st.Error)
	}
	eng.SetSpendCap(0.005)

	if err := eng.ResumeRun("run-restored-2"); err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", "run-restored-2")
	if parked := eng.Parked(); len(parked) != 1 || parked[0].RunID != "run-restored-2" {
		t.Fatalf("Parked() after a spend-refused restored resume = %+v, want the record still offered", parked)
	}
	if recs, _ := loadParkedFile(); len(recs) != 1 {
		t.Fatalf("parked.json after a spend-refused restored resume = %v, want the record kept", recs)
	}

	eng.SetSpendCap(0)
	if err := eng.ResumeRun("run-restored-2"); err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, "run-restored-2"); name != "run:done" {
		t.Fatalf("resume after lifting the cap should finish, got %s (%s)", name, st.Error)
	}
	// The filler run records an empty resume entry; the continuation's is last.
	resumes := stub.resumesSnapshot()
	if last := resumes[len(resumes)-1]; last != "sess-old" {
		t.Errorf("resumes = %v, want the saved session last", resumes)
	}
}

// A restored resume after HEAD moved is refused, like a live one — the saved
// stamp cannot cover a tree it never saw.
func TestEngineRestoredResumeRefusesMovedHead(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, sessionID: "s"}
	eng, lg, _, proj := newHarness(t, stub, 1)
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	rec := parkedRecord{RunID: "run-moved-1", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	cmd := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "moved while quit")
	cmd.Dir = proj.Path
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}

	if err := eng.ResumeRun("run-moved-1"); err != nil {
		t.Fatal(err)
	}
	name, st := lg.waitTerminal(t, "run-moved-1")
	if name != "run:error" || !strings.Contains(st.Error, "moved") {
		t.Fatalf("want a refusal naming the moved repository, got %s (%q)", name, st.Error)
	}
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("the agent ran %d times for a refused resume", calls)
	}
}

// A corrupt parked.json is moved aside and startup continues with none — the
// registries' posture, because a damaged file must not brick the launch.
func TestParkFileCorruptMovesAside(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := parkFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, err := loadParkedFile()
	if err != nil || len(recs) != 0 {
		t.Fatalf("corrupt file: recs=%v err=%v, want empty and nil", recs, err)
	}
	if _, err := os.Stat(path + ".invalid"); err != nil {
		t.Errorf("corrupt file not moved aside: %v", err)
	}
}

// waitForRunCount blocks until the named event has landed N times for runID —
// the re-park test needs the SECOND run:paused, which waitForRun (first match)
// cannot distinguish.
func (l *eventLog) waitForRunCount(t *testing.T, name, runID string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		count := 0
		l.mu.Lock()
		for _, e := range l.events {
			if e.st.RunID == runID && e.name == name {
				count++
			}
		}
		l.mu.Unlock()
		if count >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("event %s did not reach %d occurrences for %s", name, n, runID)
}

// The park LOOP: a resumed continuation that exhausts again parks again — the
// user stays in the loop each time, and every step is the declared budget.
func TestEngineParksAgainAfterResumedExhaustion(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-loop",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)

	log.waitForRunCount(t, "run:paused", runID, 1)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	log.waitForRunCount(t, "run:paused", runID, 2)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done after the second resume, got %s (%s)", name, st.Error)
	}
	resumes := stub.resumesSnapshot()
	if len(resumes) != 3 || resumes[1] != "sess-loop" || resumes[2] != "sess-loop" {
		t.Fatalf("resumes = %v, want two continuations of the same session", resumes)
	}
	turns := stub.turnsSnapshot()
	if turns[1] != turns[0] || turns[2] != turns[0] {
		t.Errorf("continuation budgets = %v, want every step at the declared budget %d", turns, turns[0])
	}
}

// Resuming a parked run while the QUEUE is paused (a provider usage limit)
// must hold at slot acquisition like every admission — the click must not
// become a way past the queue-wide pause.
func TestEngineParkedResumeHoldsWhileQueuePaused(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-q",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	log.waitForRun(t, "run:paused", runID)

	eng.pauseOnUsageLimit("test wall")
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	// The continuation must NOT run while the queue is held.
	time.Sleep(150 * time.Millisecond)
	if calls, _ := stub.snapshot(); calls != 1 {
		t.Fatalf("continuation ran (%d calls) past a paused queue", calls)
	}
	eng.Resume()
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done after the queue resumed, got %s (%s)", name, st.Error)
	}
}

// A restored resume that never got to START still leaves the record for the
// next launch on a QUIT, and drops it on a user cancel — the same asymmetry
// the live park has, extended to the window where the worker is queued for a
// slot.
func TestEngineRestoredResumeQueuedQuitKeepsRecord(t *testing.T) {
	blocker := &stubAgent{block: true, sessionID: "sess-b"}
	eng, log, _, proj := newHarness(t, blocker, 1)
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	rec := parkedRecord{RunID: "run-q1", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	// Occupy the single slot so the restored worker queues behind it.
	blockID, _ := eng.Enqueue(proj.ID, "codebase-tour", nil)
	log.waitForRun(t, "run:started", blockID)
	if err := eng.ResumeRun("run-q1"); err != nil {
		t.Fatal(err)
	}
	// Claimed: no longer offered, and a second resume is a NO-OP — one worker,
	// no error line for an early click (TestEngineResumeTwiceIsANoOp).
	if parked := eng.Parked(); len(parked) != 0 {
		t.Fatalf("a claimed restored run must not be re-offered: %+v", parked)
	}
	if err := eng.ResumeRun("run-q1"); err != nil {
		t.Fatalf("a second resume of a claimed run must be a no-op, got %v", err)
	}
	queued := 0
	for _, n := range log.names("run-q1") {
		if n == "run:queued" {
			queued++
		}
	}
	if queued != 1 {
		t.Fatalf("a second resume must not start a second worker; run:queued × %d", queued)
	}

	eng.CancelAll() // quit while the worker is still queued for the slot; joins the worker
	// Kept for the next launch, so NOT terminal: no run:error, as for a live park.
	for _, n := range log.names("run-q1") {
		if n == "run:error" || n == "run:done" {
			t.Fatalf("a queued restored resume kept across a quit must emit no terminal event; got %s", n)
		}
	}
	recs, err := loadParkedFile()
	if err != nil || len(recs) != 1 || recs[0].RunID != "run-q1" {
		t.Fatalf("quit before the continuation started must keep the record; got %v (err %v)", recs, err)
	}
}

func TestEngineRestoredResumeQueuedCancelDropsRecord(t *testing.T) {
	blocker := &stubAgent{block: true, sessionID: "sess-b"}
	eng, log, _, proj := newHarness(t, blocker, 1)
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	rec := parkedRecord{RunID: "run-q2", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	blockID, _ := eng.Enqueue(proj.ID, "codebase-tour", nil)
	log.waitForRun(t, "run:started", blockID)
	if err := eng.ResumeRun("run-q2"); err != nil {
		t.Fatal(err)
	}
	eng.Cancel("run-q2") // the user changed their mind while it was queued
	if name, st := log.waitTerminal(t, "run-q2"); name != "run:error" || st.Error != "canceled" {
		t.Fatalf("canceled restored resume should terminate as %q, got %s %q", "canceled", name, st.Error)
	}
	if recs, _ := loadParkedFile(); len(recs) != 0 {
		t.Fatalf("a user-canceled restored resume must not survive to the next launch: %v", recs)
	}
	eng.Cancel(blockID)
}

// The wall-clock ceiling and the default agent apply LIVE — read per run,
// captured by nothing at construction — so a Settings save reaches the next
// run without a relaunch (which would destroy every in-flight run).
func TestEngineRunTimeoutIsLive(t *testing.T) {
	stub := &stubAgent{block: true} // holds until its ctx dies
	eng, log, _, proj := newHarness(t, stub, 1)

	eng.SetRunTimeout(60 * time.Millisecond)
	// Raise the setting once the run has STARTED (onRun fires inside the
	// agent invocation, after withTimeout captured the deadline): the run
	// keeps the 60ms it began under, and its error must NAME that deadline —
	// the setting is live, so formatting from the current value would report
	// the hour, not the ceiling that actually fired.
	stub.onRun = func() { eng.SetRunTimeout(time.Hour) }
	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	name, st := log.waitTerminal(t, runID)
	if name != "run:error" || !strings.Contains(st.Error, "timed out") {
		t.Fatalf("a timeout set after construction must bound the next run; got %s (%q)", name, st.Error)
	}
	if !strings.Contains(st.Error, "60ms") {
		t.Errorf("the message must name the deadline the run ran under (60ms), got %q", st.Error)
	}
}

func TestEngineDefaultAgentIsLive(t *testing.T) {
	a := &stubAgent{outputs: []string{"# Overview\nfrom a"}}
	b := &stubAgent{outputs: []string{"# Overview\nfrom b"}}
	lg := &eventLog{}
	t.Setenv("HOME", t.TempDir())
	repo := newTestRepo(t)
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(context.Background(), map[string]agent.Agent{"a": a, "b": b}, "a", modules, projects, store, 1, 0, 0, lg.emit, nil)

	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	lg.waitTerminal(t, runID)
	if calls, _ := a.snapshot(); calls != 1 {
		t.Fatalf("first run should use agent a, got %d calls", calls)
	}

	if err := eng.SetDefaultAgent("nope"); err == nil {
		t.Fatal("an unknown agent id must be refused")
	}
	if err := eng.SetDefaultAgent("b"); err != nil {
		t.Fatal(err)
	}
	runID, _ = eng.Enqueue(proj.ID, "overview", nil)
	lg.waitTerminal(t, runID)
	if calls, _ := b.snapshot(); calls != 1 {
		t.Fatalf("after SetDefaultAgent the next run should use agent b, got %d calls", calls)
	}
	if calls, _ := a.snapshot(); calls != 1 {
		t.Errorf("agent a ran again after the switch (%d calls)", calls)
	}
}

// The spend ledger: every consuming attempt appends a history line that
// survives a relaunch; an attempt that consumed nothing (a refusal) writes
// none. The session totals still die with the process — the ledger is the
// all-time answer, loaded back by LoadSpendLedger.
func TestEngineSpendLedgerSurvivesRestart(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, log, _, proj := newHarness(t, stub, 1)
	eng.LoadSpendLedger() // fresh HOME: empty ledger

	runID, _ := eng.Enqueue(proj.ID, "overview", nil)
	if name, _ := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatal("run failed")
	}
	all, month, since := eng.LedgerTotals()
	if all != 0.01 || month != 0.01 || since.IsZero() {
		t.Fatalf("ledger after one run = %v/%v/%v, want 0.01/0.01/non-zero", all, month, since)
	}

	// A refusal that billed nothing must not write a line.
	eng.recordUsage(agent.Result{}, "p", "m", "run")
	if all2, _, _ := eng.LedgerTotals(); all2 != 0.01 {
		t.Fatalf("a zero-usage attempt changed the ledger: %v", all2)
	}

	// "Relaunch": a second engine in the same HOME recovers the totals from
	// disk, entries carry the project/module they were earned by.
	lg2 := &eventLog{}
	eng2 := secondEngine(t, stub, lg2)
	eng2.LoadSpendLedger()
	all2, month2, since2 := eng2.LedgerTotals()
	if all2 != 0.01 || month2 != 0.01 || since2.IsZero() {
		t.Fatalf("reloaded ledger = %v/%v/%v, want the persisted 0.01", all2, month2, since2)
	}
	recs := readSpendLines(t)
	if len(recs) != 1 || recs[0].ProjectID != proj.ID || recs[0].ModuleID != "overview" || recs[0].Kind != "run" {
		t.Fatalf("ledger lines = %+v, want one run entry attributed to the project and module", recs)
	}
}

// "This month" is re-keyed against the clock on READ, not only at record
// time: an app left open across a month boundary with no new spend must not
// keep reporting last month's total as the current month's.
func TestEngineLedgerMonthRollsOverOnRead(t *testing.T) {
	eng, _, _, _ := newHarness(t, &stubAgent{}, 1)
	eng.recordUsage(agent.Result{CostUSD: 2}, "p", "m", "run")
	if _, month, _ := eng.LedgerTotals(); month != 2 {
		t.Fatalf("month total after recording = %v, want 2", month)
	}
	// Simulate the month boundary passing with the app open: the recorded
	// entries carry an old month key, the clock has moved on.
	eng.mu.Lock()
	eng.ledger.monthKey = "1999-01"
	eng.mu.Unlock()
	all, month, _ := eng.LedgerTotals()
	if all != 2 || month != 0 {
		t.Fatalf("after a month boundary: all=%v month=%v, want all-time kept and month reset", all, month)
	}
}

func readSpendLines(t *testing.T) []spendEntry {
	t.Helper()
	path, err := spendLogPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []spendEntry
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e spendEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("bad ledger line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func TestEngineEscalatesTurnsOnMaxTurns(t *testing.T) {
	// First attempt exhausts its turns; the second (bigger) one succeeds.
	// No sessionID on the stub: an adapter that cannot resume falls back to
	// the restart escalation this test pins.
	stub := &stubAgent{
		outputs: []string{"", "# Overview\nbody"},
		errs:    []error{fmt.Errorf("%w: reached max turns", agent.ErrMaxTurns)},
	}
	eng, log, store, proj := newHarness(t, stub, 1)

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("the escalated retry should have succeeded, got %s: %s", name, st.Error)
	}

	turns := stub.turnsSnapshot()
	if len(turns) != 2 {
		t.Fatalf("expected exactly two attempts, got %d (%v)", len(turns), turns)
	}
	if turns[1] <= turns[0] {
		t.Errorf("retry budget %d is not larger than the first attempt's %d — a repeat, not an escalation",
			turns[1], turns[0])
	}
	if turns[1] != turns[0]*turnEscalation {
		t.Errorf("retry budget = %d, want %d", turns[1], turns[0]*turnEscalation)
	}

	// The retry prompt must not claim a validation failure: nothing was invalid,
	// and "regenerate all reports" is the most expensive possible instruction
	// after a turn exhaustion.
	_, prompts := stub.snapshot()
	retry := prompts[len(prompts)-1]
	if strings.Contains(retry, "failed validation") {
		t.Error("the max-turns retry still tells the agent it failed validation")
	}
	if !strings.Contains(retry, "ran out of tool turns") {
		t.Errorf("the retry should say what happened; got:\n%s", retry)
	}

	// And the run really did produce its report.
	all, err := store.List(proj.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d reports, err %v", len(all), err)
	}
}

// The turn limit is GLOBAL and engine-owned: every run gets the same budget,
// whichever module and whichever spec layer it came from — real consumption
// varies with the repository, the model, and its effort, none of which a spec
// can know, and hitting the limit is a park rather than a loss. Non-positive
// means the default, never "no ceiling".
func TestEngineTurnLimitIsGlobal(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# R\nbody", "# R\nbody"}}
	eng, log, _, proj := newHarness(t, stub, 1)

	if got := eng.turnsFor(); got != DefaultTurnLimit {
		t.Errorf("unset limit: turnsFor() = %d, want the default %d", got, DefaultTurnLimit)
	}
	eng.SetTurnLimit(7)
	if got := eng.turnsFor(); got != 7 {
		t.Errorf("turnsFor() = %d, want the configured 7", got)
	}
	eng.SetTurnLimit(-3)
	if got := eng.turnsFor(); got != DefaultTurnLimit {
		t.Errorf("a non-positive limit must mean the default, got %d", got)
	}
	// The typo guard lives in the ENGINE, not only in the Settings form: the
	// startup path delivers the raw hand-editable config value, so a clamp
	// applied only at form-save would let a stray digit through on relaunch.
	eng.SetTurnLimit(99999)
	if got := eng.turnsFor(); got != MaxTurnLimit {
		t.Errorf("an over-limit value must clamp to %d, got %d", MaxTurnLimit, got)
	}

	// The configured limit is what actually reaches the agent request.
	eng.SetTurnLimit(7)
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	if turns := stub.turnsSnapshot(); len(turns) != 1 || turns[0] != 7 {
		t.Errorf("request budgets = %v, want [7]", turns)
	}

	// The session-less escalation still doubles — engine policy on an
	// engine-owned number.
	if got := escalatedTurns(30); got != 60 {
		t.Errorf("escalatedTurns(30) = %d, want 60", got)
	}
}

// TestEngineMonthSpendCapSurvivesWhatTheSessionCapDoesNot pins the reason the
// month cap exists: it is enforced against the LEDGER's month total, so it holds
// across a session reset (and, by the same mechanism, a relaunch — the ledger is
// what LoadSpendLedger restores), it rolls over with the calendar month, and it
// is live like every other limit.
func TestEngineMonthSpendCapSurvivesWhatTheSessionCapDoesNot(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, costUSD: 0.75}
	eng, _, _, proj := newHarnessSpend(t, stub, 1, 0) // no session cap
	eng.LoadSpendLedger()
	eng.SetMonthSpendCap(1.00)

	// Under the ceiling: admitted.
	eng.recordUsage(agent.Result{CostUSD: 0.60}, "p", "m", "run")
	if _, err := eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Fatalf("$0.60 of $1.00 this month must be admitted: %v", err)
	}
	// Over it: refused, naming the month cap and its key — and NOT the session
	// reset, which would not help.
	eng.recordUsage(agent.Result{CostUSD: 0.50}, "p", "m", "run")
	_, err := eng.Enqueue(proj.ID, "overview", nil)
	if err == nil || !strings.Contains(err.Error(), "monthly spend limit reached") ||
		!strings.Contains(err.Error(), "max_spend_usd_per_month") {
		t.Fatalf("expected a month-cap refusal, got %v", err)
	}
	if strings.Contains(err.Error(), "reset the session") {
		t.Errorf("the month refusal must not offer the session reset as a remedy: %v", err)
	}

	// A session reset lifts the SESSION total only — the month total is the
	// ledger's record of what was consumed, so the refusal stands.
	eng.ResetSpend()
	if _, err := eng.Enqueue(proj.ID, "overview", nil); err == nil {
		t.Fatal("ResetSpend must not lift the month cap")
	}

	// A new calendar month starts a fresh allowance (the same re-keying
	// LedgerTotals does), without any new spend having been recorded.
	eng.mu.Lock()
	eng.ledger.monthKey = "2000-01"
	eng.mu.Unlock()
	if _, err := eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Fatalf("a rolled-over month must be admitted: %v", err)
	}

	// Live: 0 means no limit the moment it is set; a positive value enforces again.
	eng.mu.Lock()
	eng.ledger.monthKey = monthKey(time.Now())
	eng.mu.Unlock()
	eng.SetMonthSpendCap(0)
	if _, err := eng.Enqueue(proj.ID, "overview", nil); err != nil {
		t.Errorf("month cap 0 must mean no limit: %v", err)
	}
	eng.SetMonthSpendCap(0.50)
	if _, err := eng.Enqueue(proj.ID, "overview", nil); err == nil {
		t.Error("restoring a month cap below the month's spend must refuse again")
	}
	eng.SetMonthSpendCap(-1)
	if got := eng.MonthSpendCap(); got != 0 {
		t.Errorf("MonthSpendCap(-1) = %v, want 0 (no limit)", got)
	}

	// "Relaunch": a second engine in the same HOME has spent nothing this
	// session, yet the month cap refuses on the ledger it LOADS — the file is
	// the record the cap is enforced against, not the process's tally. Before
	// the load the cap sees an empty month and admits; after it, it refuses.
	lg2 := &eventLog{}
	eng2 := secondEngine(t, stub, lg2)
	t.Cleanup(eng2.CancelAll)
	eng2.SetMonthSpendCap(1.00)
	if _, month, _ := eng2.LedgerTotals(); month != 0 {
		t.Fatalf("a fresh engine's month total before LoadSpendLedger = %v, want 0", month)
	}
	eng2.LoadSpendLedger()
	if _, month, _ := eng2.LedgerTotals(); month < 1.10 {
		t.Fatalf("reloaded month total = %v, want at least the $1.10 recorded above", month)
	}
	_, err = eng2.Enqueue(proj.ID, "overview", nil)
	if err == nil || !strings.Contains(err.Error(), "monthly spend limit reached") {
		t.Fatalf("a relaunched engine must enforce the month cap against the loaded ledger, got %v", err)
	}
}

// TestLoadSpendReportAggregatesTheLedger pins the Usage dialog's data: one
// bucket per month/module/project/kind/model over both ledger files, money and
// tokens kept apart, malformed lines counted rather than hidden, and an empty
// ledger reported as empty (no Since) rather than as zero spend.
func TestLoadSpendReportAggregatesTheLedger(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if r := loadSpendReport(); r.Entries != 0 || r.Since != "" || len(r.Months) != 0 {
		t.Fatalf("empty ledger should report empty, got %+v", r)
	}
	jan := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 3, 9, 0, 0, 0, time.UTC)
	for _, e := range []spendEntry{
		{At: jan, Kind: "run", ProjectID: "p1", ModuleID: "overview", CostUSD: 1.00, TokensIn: 100, TokensOut: 10, Model: "m-a"},
		{At: jan, Kind: "run", ProjectID: "p1", ModuleID: "architecture", CostUSD: 2.50, TokensIn: 300, TokensOut: 30, Model: "m-a"},
		{At: feb, Kind: "ask", ProjectID: "p2", ModuleID: "", CostUSD: 0, TokensIn: 50, TokensOut: 5, Model: ""}, // token-only agent
		{At: feb, Kind: "run", ProjectID: "p2", ModuleID: "overview", CostUSD: 0.25, TokensIn: 20, TokensOut: 2, Model: "m-b"},
	} {
		if err := appendSpend(e, new(bool)); err != nil {
			t.Fatal(err)
		}
	}
	// A damaged line, and a rotated predecessor file that must be read too.
	path, _ := spendLogPath()
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString("{not json\n")
	f.Close()
	dec := time.Date(2025, 12, 20, 0, 0, 0, 0, time.UTC)
	old, _ := json.Marshal(spendEntry{At: dec, Kind: "run", ProjectID: "p1", ModuleID: "overview", CostUSD: 0.10, TokensIn: 5})
	os.WriteFile(path+".1", append(old, '\n'), 0o600)

	r := loadSpendReport()
	if r.Entries != 5 || r.Skipped != 1 || r.Partial {
		t.Fatalf("entries/skipped/partial = %d/%d/%v, want 5/1/false", r.Entries, r.Skipped, r.Partial)
	}
	if r.Since != "2025-12-20" {
		t.Errorf("Since = %q, want the rotated file's entry", r.Since)
	}
	if r.Total.CostUSD != 3.85 || r.Total.TokensIn != 475 || r.Total.Attempts != 5 {
		t.Errorf("total = %+v", r.Total)
	}
	// Months newest first.
	if got := keys(r.Months); !equalStrings(got, []string{"2026-02", "2026-01", "2025-12"}) {
		t.Errorf("months = %v", got)
	}
	// Modules by cost: architecture ($2.50) > overview ($1.35) > "" (token-only ask, $0).
	if got := keys(r.Modules); !equalStrings(got, []string{"architecture", "overview", ""}) {
		t.Errorf("modules = %v", got)
	}
	if r.Modules[2].CostUSD != 0 || r.Modules[2].TokensIn != 50 {
		t.Errorf("the token-only bucket must keep its tokens with cost 0 (not reported): %+v", r.Modules[2])
	}
	if got := keys(r.Kinds); !equalStrings(got, []string{"run", "ask"}) {
		t.Errorf("kinds = %v", got)
	}
	if got := keys(r.Projects); !equalStrings(got, []string{"p1", "p2"}) {
		t.Errorf("projects = %v", got)
	}
	if got := keys(r.Models); !equalStrings(got, []string{"m-a", "m-b", ""}) {
		t.Errorf("models = %v", got)
	}
}

func keys(b []UsageBucket) []string {
	out := make([]string, len(b))
	for i, x := range b {
		out[i] = x.Key
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestEngineClearSpendLedgerRemovesFilesAndResetsTotals: both files go, the
// mirror the month cap reads is zeroed, the session total is NOT touched, and
// recording works again afterwards (the ledger is recreated on first append).
func TestEngineClearSpendLedgerRemovesFilesAndResetsTotals(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, _, _, _ := newHarnessSpend(t, stub, 1, 0)
	eng.LoadSpendLedger()
	eng.recordUsage(agent.Result{CostUSD: 0.40}, "p", "m", "run")
	path, _ := spendLogPath()
	os.WriteFile(path+".1", []byte(`{"at":"2025-12-01T00:00:00Z","kind":"run","cost_usd":0.1}`+"\n"), 0o600)
	if all, _, _ := eng.LedgerTotals(); all != 0.40 {
		t.Fatalf("precondition: ledger all = %v", all)
	}

	if err := eng.ClearSpendLedger(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + ".1"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should be gone, stat err = %v", filepath.Base(p), err)
		}
	}
	if all, month, since := eng.LedgerTotals(); all != 0 || month != 0 || !since.IsZero() {
		t.Errorf("mirror after clear = %v/%v/%v, want zero", all, month, since)
	}
	if got := eng.SpentUSD(); got != 0.40 {
		t.Errorf("the SESSION total must be untouched by a ledger clear, got %v", got)
	}
	if r := loadSpendReport(); r.Entries != 0 {
		t.Errorf("report after clear = %+v", r)
	}
	// Clearing twice is fine (nothing to remove is not an error), and the ledger
	// comes back on the next billed attempt.
	if err := eng.ClearSpendLedger(); err != nil {
		t.Fatal(err)
	}
	eng.recordUsage(agent.Result{CostUSD: 0.05}, "p", "m", "run")
	if all, _, _ := eng.LedgerTotals(); all != 0.05 {
		t.Errorf("ledger after clear+record = %v, want 0.05", all)
	}
}

// gitIn runs one git command in a test repo, failing the test on error.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// TestEnginePersistRefusesMovedHead: a checkout mid-run moves HEAD without
// dirtying the tree, so both dirty samples pass — the stamp would then describe
// one tree under another commit. The run must fail, naming both commits, and
// save nothing (the park path already treats a moved HEAD as terminal).
func TestEnginePersistRefusesMovedHead(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, log, store, proj := newHarness(t, stub, 1)
	head0, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	stub.onRun = func() {
		gitIn(t, proj.Path, "commit", "--allow-empty", "-q", "-m", "moved while the agent ran")
	}
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	head1, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	if head1 == head0 {
		t.Fatal("fixture: HEAD did not move")
	}
	// Both commits are named (invariant 04): the stamp and where HEAD went.
	if name != "run:error" || !strings.Contains(st.Error, "HEAD moved") || !strings.Contains(st.Error, report.Short(head0)) {
		t.Fatalf("want run:error naming the moved HEAD, got %s (%s)", name, st.Error)
	}
	if !strings.Contains(st.Error, report.Short(head1)) {
		t.Fatalf("the refusal must name where HEAD went (%s) as well as the stamp: %s", report.Short(head1), st.Error)
	}
	if all, _ := store.List(proj.ID); len(all) != 0 {
		t.Fatalf("a run whose HEAD moved must save nothing, got %d report(s)", len(all))
	}
}

// TestEngineCancelAfterAgentIsNotSavedAsDirty: a cancellation that lands after
// the agent finished but before the save must end the run as canceled — not
// record "dirty tree" (the failed-sample fallback) and emit run:done over a
// report of a tree that was clean.
func TestEngineCancelAfterAgentIsNotSavedAsDirty(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, log, store, proj := newHarness(t, stub, 1)
	idCh := make(chan string, 1)
	stub.onRun = func() {
		eng.Cancel(<-idCh) // the run's ctx is canceled before persistRun's samples
	}
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	idCh <- runID
	name, st := log.waitTerminal(t, runID)
	if name != "run:error" || st.Error != "canceled" {
		t.Fatalf("a canceled run must end as run:error %q, got %s (%s)", "canceled", name, st.Error)
	}
	if all, _ := store.List(proj.ID); len(all) != 0 {
		t.Fatalf("a canceled run must save nothing, got %d report(s): dirty=%v", len(all), all[0].Dirty)
	}
}

// TestEngineRetryRespectsSpendCap: the retry-once is a second full bill, so it
// must be refused when the first attempt crossed the cap — otherwise the
// overshoot past a cap is two attempts per slot while the docs promise one.
func TestEngineRetryRespectsSpendCap(t *testing.T) {
	// A mermaid-kind module whose output fails validation → the engine would
	// retry once. Cost per attempt 0.75 against a $0.50 cap: the first attempt
	// is admitted (spent 0 < cap), bills 0.75, and the retry must then be refused.
	stub := &stubAgent{outputs: []string{"this is not a diagram"}, costUSD: 0.75}
	eng, log, _, proj := newHarnessSpend(t, stub, 1, 0.50)
	runID, err := eng.Enqueue(proj.ID, "architecture", nil)
	if err != nil {
		t.Fatal(err)
	}
	name, st := log.waitTerminal(t, runID)
	if name != "run:error" || !strings.Contains(st.Error, "session spend limit reached") {
		t.Fatalf("want a run:error naming the spend cap in place of the retry, got %s (%s)", name, st.Error)
	}
	stub.mu.Lock()
	calls := stub.calls
	stub.mu.Unlock()
	if calls != 1 {
		t.Fatalf("agent ran %d times; the retry must not run past the cap", calls)
	}
}

// TestEngineSincePriorFeedDegradesInBandWhenBaselineGone pins the third case
// the sinceprior test's own comment promises: a baseline SHA that is no longer
// in this clone's history (rewritten, then pruned) degrades IN-BAND — the run
// still completes, and the prompt says the diff could not be computed — rather
// than failing, or worse, reading as "no changes since the baseline".
func TestEngineSincePriorFeedDegradesInBandWhenBaselineGone(t *testing.T) {
	stub := &stubAgent{outputs: []string{twoMermaids, "# drift\nnone"}}
	eng, log, store, proj := newHarness(t, stub, 1)
	runID, _ := eng.Enqueue(proj.ID, "architecture", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("architecture run failed: %s (%s)", name, st.Error)
	}
	baseline, err := store.LatestRun(proj.ID, "architecture")
	if err != nil || len(baseline) == 0 {
		t.Fatalf("no stored baseline: %v", err)
	}
	// Rewrite history from scratch and prune, so the baseline commit object is
	// gone — not merely unreferenced (git can still diff an unreferenced but
	// present object; a pruned one is what a shallow clone or a force-pushed
	// rewrite leaves the next reader with).
	gitIn(t, proj.Path, "checkout", "-q", "--orphan", "fresh")
	gitIn(t, proj.Path, "commit", "-q", "--allow-empty", "-m", "history rewritten")
	gitIn(t, proj.Path, "branch", "-D", "main")
	gitIn(t, proj.Path, "branch", "-m", "main")
	gitIn(t, proj.Path, "reflog", "expire", "--expire-unreachable=now", "--all")
	gitIn(t, proj.Path, "gc", "-q", "--prune=now")

	runID, _ = eng.Enqueue(proj.ID, "arch-drift", nil)
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("a gone baseline must degrade in-band, not fail the run: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	drift := prompts[len(prompts)-1]
	if !strings.Contains(drift, "is not reachable in this clone") || !strings.Contains(drift, baseline[0].SHA) {
		t.Fatalf("the prompt must name the unreachable baseline SHA and say the diff could not be computed; got: %.400s", drift)
	}
}

// TestEngineSpendCapOvershootBoundedAtConcurrency: with N slots, the cap can be
// overshot by the attempts already executing when it is crossed — and by no
// more. Four runs against a $1.00 cap at concurrency 2 and $0.75 each: the two
// admitted together bill $1.50; a third may be admitted while spend is still
// under the cap; the last must be refused at its slot check.
func TestEngineSpendCapOvershootBoundedAtConcurrency(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, costUSD: 0.75}
	eng, log, _, proj := newHarnessSpend(t, stub, 2, 1.00)
	var ids []string
	refusedAtEnqueue := 0
	for i := 0; i < 4; i++ {
		id, err := eng.Enqueue(proj.ID, "overview", nil)
		if err != nil {
			if !strings.Contains(err.Error(), "session spend limit reached") {
				t.Fatalf("unexpected enqueue error: %v", err)
			}
			refusedAtEnqueue++
			continue
		}
		ids = append(ids, id)
	}
	refused := refusedAtEnqueue
	for _, id := range ids {
		if name, st := log.waitTerminal(t, id); name == "run:error" && strings.Contains(st.Error, "session spend limit reached") {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("four $0.75 runs against a $1.00 cap: at least one must be refused")
	}
	// The bound: cap + one attempt per slot that was executing when the line
	// was crossed — never a retry on top, never the whole batch.
	if got, limit := eng.SpentUSD(), 1.00+2*0.75; got > limit+1e-9 {
		t.Fatalf("spent %.2f; the overshoot must stay within cap + concurrency×cost = %.2f", got, limit)
	}
}

// The per-agent model pin is read when the request is built — live, like the
// default agent — and clearing it puts the CLI default back for the next run.
func TestEngineAgentModelReachesRequest(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, lg, _, proj := newHarness(t, stub, 1)
	if err := eng.SetAgentModel("stub", "sonnet"); err != nil {
		t.Fatal(err)
	}
	if got := eng.AgentModel("stub"); got != "sonnet" {
		t.Fatalf("AgentModel = %q, want sonnet", got)
	}
	id, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, id); name != "run:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	if err := eng.SetAgentModel("stub", ""); err != nil {
		t.Fatal(err)
	}
	id2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, id2); name != "run:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	stub.mu.Lock()
	models := append([]string(nil), stub.models...)
	stub.mu.Unlock()
	if len(models) != 2 || models[0] != "sonnet" || models[1] != "" {
		t.Errorf("request models = %q, want [sonnet \"\"]", models)
	}
	if err := eng.SetAgentModel("nope", "x"); err == nil {
		t.Error("an unregistered agent id must be refused")
	}
	if got := eng.AgentModel("nope"); got != "" {
		t.Errorf("AgentModel(unknown) = %q, want empty", got)
	}
}

// The reserved `agent` run option dispatches ONE run to a named adapter; the
// default stays what it was, and an unknown id is refused at enqueue,
// unbilled and unregistered.
func TestEnginePerRunAgentOverride(t *testing.T) {
	a := &stubAgent{outputs: []string{"# Overview\nfrom a"}}
	b := &stubAgent{outputs: []string{"# Overview\nfrom b"}}
	lg := &eventLog{}
	t.Setenv("HOME", t.TempDir())
	repo := newTestRepo(t)
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	proj, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(context.Background(), map[string]agent.Agent{"a": a, "b": b}, "b", modules, projects, store, 1, 0, 0, lg.emit, nil)
	t.Cleanup(eng.CancelAll)

	id, err := eng.Enqueue(proj.ID, "overview", map[string]string{"agent": "a"})
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, id); name != "run:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	if calls, _ := a.snapshot(); calls != 1 {
		t.Errorf("agent a got %d calls, want 1 (the override)", calls)
	}
	if calls, _ := b.snapshot(); calls != 0 {
		t.Errorf("agent b (the default) got %d calls, want 0", calls)
	}
	// The default is untouched: a plain enqueue still goes to b.
	id2, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, id2); name != "run:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	if calls, _ := b.snapshot(); calls != 1 {
		t.Errorf("agent b got %d calls after a plain enqueue, want 1", calls)
	}
	if _, err := eng.Enqueue(proj.ID, "overview", map[string]string{"agent": "zzz"}); err == nil || !strings.Contains(err.Error(), `agent "zzz"`) {
		t.Fatalf("an unknown agent must be refused at enqueue naming it, got %v", err)
	}
}

// A dry run assembles the prompt a run would send and stops: the agent is
// never called, nothing is stored, and the readout names what the run would
// use (agent, tools, budget, HEAD, feed sizes).
func TestEngineDryRunAssemblesWithoutAgent(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, _, store, proj := newHarness(t, stub, 1)
	if err := eng.SetAgentModel("stub", "sonnet"); err != nil {
		t.Fatal(err)
	}
	dr, err := eng.DryRun(context.Background(), proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Fatalf("a dry run must not invoke the agent, got %d calls", calls)
	}
	if dr.PromptBytes == 0 || dr.PromptBytes != len(dr.Prompt) {
		t.Errorf("PromptBytes = %d for a %d-byte prompt", dr.PromptBytes, len(dr.Prompt))
	}
	if dr.Agent != "stub" || dr.Model != "sonnet" {
		t.Errorf("agent/model = %q/%q, want stub/sonnet", dr.Agent, dr.Model)
	}
	if len(dr.HeadSHA) != 40 || dr.MaxTurns <= 0 || len(dr.Tools) == 0 || len(dr.Reports) == 0 {
		t.Errorf("incomplete readout: %+v", dr)
	}
	if !strings.Contains(dr.Prompt, proj.Name) {
		t.Errorf("the rendered prompt should name the project; got %q", dr.Prompt[:min(200, len(dr.Prompt))])
	}
	if list, err := store.List(proj.ID); err != nil || len(list) != 0 {
		t.Errorf("a dry run must store nothing, got %d reports (%v)", len(list), err)
	}
	if _, err := eng.DryRun(context.Background(), proj.ID, "no-such-module", nil); err == nil {
		t.Error("an unknown module must be refused")
	}
	if _, err := eng.DryRun(context.Background(), proj.ID, "overview", map[string]string{"agent": "zzz"}); err == nil {
		t.Error("an unknown agent option must be refused")
	}
	// The invariant itself: the preview IS what a run sends. preparePrompt is
	// shared, but only a comparison against a real run's request pins that a
	// step added to execute after it cannot make the two drift.
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Reuse the harness log through the engine's own events: the DryRun test
	// discarded it, so wait on the store instead.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if list, _ := store.List(proj.ID); len(list) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, prompts := stub.snapshot()
	if len(prompts) != 1 || prompts[0] != dr.Prompt {
		t.Fatalf("the run's prompt must equal the dry run's preview (run %s); lengths %d vs %d", runID, len(prompts), len(dr.Prompt))
	}
	tools := stub.toolsSnapshot()
	if len(tools) != 1 || strings.Join(tools[0], ",") != strings.Join(dr.Tools, ",") {
		t.Fatalf("the run's tools %v must equal the preview's %v", tools, dr.Tools)
	}
}

// Every terminal run leaves one history record — the failures above all,
// since they leave no report — with the outcome classified the way the UI
// phrased it, newest first, filterable by project.
func TestRunHistoryRecordsTerminalRuns(t *testing.T) {
	// Two errors, not one: the engine retries a failed attempt once, so a single
	// error would be retried into a success and the run would still be "done".
	stub := &stubAgent{outputs: []string{"# Overview\nbody", "# Overview\nbody"}, errs: []error{nil, errors.New("boom"), errors.New("boom")}}
	eng, lg, _, proj := newHarness(t, stub, 1)
	ok, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, ok); name != "run:done" {
		t.Fatalf("first run: got %s (%s)", name, st.Error)
	}
	bad, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := lg.waitTerminal(t, bad); name != "run:error" {
		t.Fatalf("second run should fail, got %s", name)
	}
	h := eng.RunHistory(proj.ID, 10)
	if len(h.Records) != 2 || h.Skipped != 0 || h.Partial {
		t.Fatalf("history = %+v, want two clean records", h)
	}
	newest, oldest := h.Records[0], h.Records[1]
	if newest.RunID != bad || newest.Outcome != "failed" || !strings.Contains(newest.Error, "boom") || newest.Agent != "stub" {
		t.Errorf("newest record = %+v, want the failed run with its error and agent", newest)
	}
	if oldest.RunID != ok || oldest.Outcome != "done" || len(oldest.Reports) == 0 || oldest.CostUSD <= 0 {
		t.Errorf("oldest record = %+v, want the successful run with its report and cost", oldest)
	}
	if got := eng.RunHistory("some-other-project", 10); len(got.Records) != 0 {
		t.Errorf("filtering by another project must return nothing, got %d", len(got.Records))
	}
	if got := eng.RunHistory("", 1); len(got.Records) != 1 || got.Records[0].RunID != bad {
		t.Errorf("limit 1 across projects must keep only the newest, got %+v", got.Records)
	}
	if classifyOutcome("canceled") != "canceled" || classifyOutcome("timed out after 1m of agent time") != "timed_out" || classifyOutcome("x") != "failed" {
		t.Error("classifyOutcome must follow terminalError's wording")
	}
	// The read is cached on the files' size+mtime: a third run must appear on
	// the next call (the append changed the key), and a call with nothing
	// appended in between must answer from the cache identically.
	again := eng.RunHistory(proj.ID, 10)
	if len(again.Records) != 2 || again.Records[0].RunID != bad {
		t.Fatalf("unchanged files must read the same: %+v", again.Records)
	}
	third, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg.waitTerminal(t, third)
	if h3 := eng.RunHistory(proj.ID, 10); len(h3.Records) != 3 || h3.Records[0].RunID != third {
		t.Fatalf("the cache must follow an append: %+v", h3.Records)
	}
}

// A question draws the same GLOBAL turn budget a run does: the Settings hint
// says the limit covers "one run or question", and a fixed per-ask budget
// would be one no setting reaches.
func TestEngineAskUsesTheGlobalTurnLimit(t *testing.T) {
	stub := &stubAgent{outputs: []string{"an answer"}}
	eng, log, _, proj := newHarness(t, stub, 1)
	eng.SetTurnLimit(7)
	askID, err := eng.AskProject(proj.ID, "what is this?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitAskTerminal(t, askID); name != "ask:done" {
		t.Fatalf("got %s (%s)", name, st.Error)
	}
	stub.mu.Lock()
	turns := append([]int(nil), stub.turns...)
	stub.mu.Unlock()
	if len(turns) != 1 || turns[0] != 7 {
		t.Fatalf("ask MaxTurns = %v, want [7] — the configured global limit", turns)
	}
}

// A select param's value must be one of its declared options at RUN time, not
// only as the spec's default at parse time: the inputs form remembers values
// per module, and a spec edited since would otherwise run with a value it
// never declared — refused before the agent, so nothing is billed.
func TestEngineSelectParamMustBeAnOption(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# R\nbody"}}
	eng, log, _, proj := newHarness(t, stub, 1)
	root, _ := os.UserHomeDir()
	spec := "id = \"pick\"\nname = \"Pick\"\nenabled = true\nprompt = \"audience {{.Params.aud}}\"\n[[params]]\nname = \"aud\"\ntype = \"select\"\noptions = [\"dev\", \"ops\"]\n"
	if err := os.MkdirAll(filepath.Join(root, ".clew", "modules"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".clew", "modules", "pick.toml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	modules, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	eng.modules = modules
	bad, err := eng.Enqueue(proj.ID, "pick", map[string]string{"aud": "stale-value"})
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, bad); name != "run:error" || !strings.Contains(st.Error, "not one of its options") {
		t.Fatalf("want run:error naming the options, got %s %q", name, st.Error)
	}
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("agent must not run on a refused select value, got %d calls", calls)
	}
	good, err := eng.Enqueue(proj.ID, "pick", map[string]string{"aud": "ops"})
	if err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, good); name != "run:done" {
		t.Fatalf("a declared option must run: %s %q", name, st.Error)
	}
}

// Resume grants the LIVE turn limit, not the one the run parked under: the
// park message and the Settings hint tell the user to raise the limit and
// Resume, so that has to be the budget the continuation actually gets — and
// the one run:resumed reports.
func TestEngineResumeGrantsTheLiveTurnLimit(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-live",
	}
	eng, log, _, proj := newHarness(t, stub, 1)
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	log.waitForRun(t, "run:paused", runID)
	eng.SetTurnLimit(DefaultTurnLimit + 25)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if name, st := log.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("resumed run should finish, got %s (%s)", name, st.Error)
	}
	stub.mu.Lock()
	turns := append([]int(nil), stub.turns...)
	stub.mu.Unlock()
	if len(turns) < 2 || turns[1] != DefaultTurnLimit+25 {
		t.Fatalf("the continuation must run under the live limit %d, got MaxTurns %v", DefaultTurnLimit+25, turns)
	}
	if st := log.waitForRun(t, "run:resumed", runID); st.TurnBudget != DefaultTurnLimit+25 {
		t.Errorf("run:resumed must report the live budget, got %d", st.TurnBudget)
	}
}

// A restored run that parks AGAIN after its first continuation must resume
// under the live limit too — the loop in resumeRestored, not only its first
// request (which TestEngineRestoredParkResumes covers).
func TestEngineRestoredReparkGrantsTheLiveTurnLimit(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-again",
	}
	eng, lg, _, proj := newHarness(t, stub, 1)
	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	rec := parkedRecord{RunID: "run-repark", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	if err := eng.ResumeRun("run-repark"); err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", "run-repark") // the continuation parked again
	eng.SetTurnLimit(DefaultTurnLimit + 40)
	if err := eng.ResumeRun("run-repark"); err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, "run-repark"); name != "run:done" {
		t.Fatalf("second resume should finish, got %s (%s)", name, st.Error)
	}
	turns := stub.turnsSnapshot()
	if len(turns) < 2 || turns[1] != DefaultTurnLimit+40 {
		t.Fatalf("the re-parked continuation must run under the live limit %d, got MaxTurns %v", DefaultTurnLimit+40, turns)
	}
}

// Cancel on a RESTORED record that was never resumed drops it with the one
// cancel wording — the hand-emitted branch in Engine.Cancel, which the live
// park and the resumed-then-canceled tests never reach.
func TestEngineRestoredParkCancelWithoutResume(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}, sessionID: "sess-x"}
	eng, lg, _, proj := newHarness(t, stub, 1)
	sha, _ := project.HeadSHA(t.Context(), proj.Path)
	rec := parkedRecord{RunID: "run-drop", ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()
	eng.Cancel("run-drop")
	if name, st := lg.waitTerminal(t, "run-drop"); name != "run:error" || st.Error != "canceled" {
		t.Fatalf("canceling a restored park must end as run:error %q, got %s %q", "canceled", name, st.Error)
	}
	if recs, _ := loadParkedFile(); len(recs) != 0 {
		t.Fatalf("a canceled restored park must not survive to the next launch: %v", recs)
	}
	if parked := eng.Parked(); len(parked) != 0 {
		t.Fatalf("Parked() after cancel = %+v, want none", parked)
	}
}

// The question is the one Q&A input that had no bound: an empty or oversized
// one is refused before anything is registered or billed.
func TestEngineAskRefusesEmptyOrOversizedQuestion(t *testing.T) {
	stub := &stubAgent{outputs: []string{"answer"}}
	eng, _, _, proj := newHarness(t, stub, 1)
	if _, err := eng.AskProject(proj.ID, "   ", nil); err == nil {
		t.Error("an empty question must be refused")
	}
	huge := strings.Repeat("x", maxQuestionBytes+1)
	if _, err := eng.AskProject(proj.ID, huge, nil); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("an oversized question must be refused with its limit named, got %v", err)
	}
	if _, err := eng.Ask(proj.ID, "no-such-report", huge, nil); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("Ask must refuse the oversized question before looking the report up, got %v", err)
	}
	if calls, _ := stub.snapshot(); calls != 0 {
		t.Errorf("a refused question must not reach the agent, got %d calls", calls)
	}
}

// CancelAll's closing flag and wg.Add live in ONE critical section: an Enqueue
// racing a shutdown must either be refused (ErrShuttingDown) or be fully
// tracked and canceled — never Add after Wait began (a WaitGroup misuse panic
// under -race) and never a run that outlives CancelAll. The sequential tests
// above cannot reach this; only concurrency can.
func TestEngineCancelAllRacesEnqueue(t *testing.T) {
	stub := &stubAgent{block: true, sessionID: "sess-race"}
	eng, _, _, proj := newHarness(t, stub, 4)
	var wg sync.WaitGroup
	var admitted atomic.Int64
	start := make(chan struct{})
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := eng.Enqueue(proj.ID, "overview", nil); err == nil {
				admitted.Add(1)
			} else if !errors.Is(err, ErrShuttingDown) {
				t.Errorf("Enqueue during shutdown: want nil or ErrShuttingDown, got %v", err)
			}
		}()
	}
	close(start)
	eng.CancelAll() // races the enqueues; must neither panic nor leave work running
	wg.Wait()
	eng.CancelAll() // idempotent, and joins whatever was admitted
	if calls, _ := stub.snapshot(); int64(calls) > admitted.Load() {
		t.Fatalf("%d agent calls for %d admitted runs", calls, admitted.Load())
	}
	if _, err := eng.Enqueue(proj.ID, "overview", nil); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("after CancelAll every Enqueue is refused, got %v", err)
	}
}

// runs.jsonl rotates once past its cap, and RunHistory reads both files.
func TestRunLogRotatesPastTheCap(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := runLogPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// One oversized file of valid records, then one more append.
	// RunHistory orders by FinishedAt across the rotation boundary, so the
	// records carry times: every old one before the new one.
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	line, _ := json.Marshal(RunRecord{RunID: "old", ProjectID: "p", ModuleID: "m", Outcome: "done", StartedAt: old, FinishedAt: old})
	line = append(line, '\n')
	big := bytes.Repeat(line, maxRunLogBytes/len(line)+2)
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h := newRunHistory()
	if err := h.appendRun(RunRecord{RunID: "new", ProjectID: "p", ModuleID: "m", Outcome: "failed", StartedAt: now, FinishedAt: now}); err != nil {
		t.Fatal(err)
	}
	live, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := bytes.Count(live, []byte{'\n'}); lines != 1 || !bytes.Contains(live, []byte(`"run_id":"new"`)) {
		t.Fatalf("after rotation the live file must hold only the new record, got %d line(s): %q", lines, live)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("the rotated file must exist: %v", err)
	}
	eng := &Engine{history: h}
	got := eng.RunHistory("p", 10)
	if len(got.Records) == 0 || got.Records[0].RunID != "new" {
		t.Fatalf("RunHistory must read the newest record first across the rotation, got %+v", got.Records)
	}
	// A rotation that FAILS is logged once and never fails the append: the
	// line lands in the oversized file, which keeps growing until a rename
	// succeeds (rotatePast). A directory at the rotation target makes the
	// rename fail on every platform.
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path + ".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".1", 0o700); err != nil {
		t.Fatal(err)
	}
	h2 := newRunHistory()
	for i := 0; i < 2; i++ {
		if err := h2.appendRun(RunRecord{RunID: fmt.Sprintf("after-%d", i), ProjectID: "p", ModuleID: "m", Outcome: "done", StartedAt: now, FinishedAt: now}); err != nil {
			t.Fatalf("append %d after a failed rotation must succeed, got %v", i, err)
		}
	}
	if !h2.rotateWarned {
		t.Error("a failed rotation must be recorded as warned (logged once)")
	}
	live, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(live, []byte(`"run_id":"after-1"`)) || bytes.Count(live, []byte{'\n'}) != bytes.Count(big, []byte{'\n'})+2 {
		t.Fatalf("the appends must land in the oversized live file when rotation fails; got %d line(s)", bytes.Count(live, []byte{'\n'}))
	}
}

// TestMain isolates every git fixture from the developer's global config (see
// app_test.go's TestMain for why).
func TestMain(m *testing.M) {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

// The read-only tool floor is ONE list: the spec contract's (module.ReadOnlyTools,
// what project specs are clamped to and what the ask path and the dry-run
// preview name) and the adapter's fallback (agent.ReadOnlyFloor, what --tools
// gets when a caller passes nothing). This pins the two equal, from the one
// package that imports both — hand-copied literals saying the same thing drift.
func TestReadOnlyFloorIsOneList(t *testing.T) {
	if !reflect.DeepEqual(agent.ReadOnlyFloor, module.ReadOnlyTools) {
		t.Fatalf("agent.ReadOnlyFloor = %v, module.ReadOnlyTools = %v — the read-only floor must be one list", agent.ReadOnlyFloor, module.ReadOnlyTools)
	}
}

// A second Resume click while the first is still passing its gates is early,
// not wrong: it must not surface as an error line.
func TestEngineResumeTwiceIsANoOp(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", "# Overview\nbody"},
		errs:      []error{agent.ErrMaxTurns},
		sessionID: "sess-twice",
	}
	eng, lg, _, proj := newHarness(t, stub, 1)
	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", runID)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatalf("a second Resume on a park already resuming must be a no-op, got %v", err)
	}
	if err := eng.ResumeRun("run-that-never-existed"); err == nil {
		t.Fatal("an unknown run id must still be refused")
	}
	if name, st := lg.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done, got %s %q", name, st.Error)
	}
}

// The recorded error is clipped on a rune boundary: the engine's messages carry
// em dashes, and a byte slice through one showed U+FFFD in the history dialog.
func TestClipErrorKeepsRunesWhole(t *testing.T) {
	msg := strings.Repeat("x", maxRunErrorBytes-1) + "—rest"
	got := clipError(msg)
	if !utf8.ValidString(got) {
		t.Fatalf("clipError produced invalid UTF-8: %q", got[len(got)-8:])
	}
	if len(got) > maxRunErrorBytes+len("…") {
		t.Fatalf("clipError kept %d bytes, cap %d", len(got), maxRunErrorBytes)
	}
	if clipError("short — fine") != "short — fine" {
		t.Fatal("a short error must pass through unchanged")
	}
}

// AskProject's knowledge base keeps every SUBJECT of a subject-scoped module —
// identity is report id plus subject, the rule every other surface applies —
// where keying on the id alone let the newest deep-dive topic stand in for all.
func TestProjectKnowledgeKeepsEverySubject(t *testing.T) {
	eng, _, store, proj := newHarness(t, &stubAgent{}, 1)
	sha, err := project.HeadSHA(context.Background(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	for i, subj := range []string{"a.go", "b.go"} {
		if _, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "deep-dive", RunID: fmt.Sprintf("dd-%d", i), Decl: module.ReportDecl{ID: "deep-dive", Title: "Deep dive", Kind: module.KindMarkdown}, SHA: sha, Body: "# dive into " + subj, Subject: subj, Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	kb := eng.projectKnowledge(proj.ID)
	for _, subj := range []string{"a.go", "b.go"} {
		if !strings.Contains(kb, "dive into "+subj) {
			t.Fatalf("knowledge base dropped the %s dive:\n%s", subj, kb)
		}
	}
}

// A per-report Ask reads the report BOUNDED (Store.GetHead under askBodyBudget),
// not whole-then-clipped: the prompt carries the head of the body on a line
// boundary plus the in-band truncation note, and nothing past the budget.
func TestEngineAskReadsBodyBounded(t *testing.T) {
	stub := &stubAgent{outputs: []string{"answer"}}
	eng, lg, store, proj := newHarness(t, stub, 1)
	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	// ~1.2× the budget of numbered lines, so the cut point is checkable.
	var body strings.Builder
	for i := 0; body.Len() < askBodyBudget+askBodyBudget/5; i++ {
		fmt.Fprintf(&body, "line %07d of a very long report body\n", i)
	}
	m, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "overview", RunID: "r-big", Decl: module.ReportDecl{ID: "overview", Title: "Big", Kind: module.KindMarkdown}, SHA: sha, Body: body.String(), Tree: report.TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	askID, err := eng.Ask(proj.ID, m.ID, "what is in here?", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitAskTerminal(t, askID); name != "ask:done" {
		t.Fatalf("ask failed: %s (%s)", name, st.Error)
	}
	_, prompts := stub.snapshot()
	prompt := prompts[len(prompts)-1]
	if !strings.Contains(prompt, "line 0000000 of") || !strings.Contains(prompt, "this report was truncated here") {
		t.Fatalf("prompt must carry the head of the body and the truncation note:\n%.300s", prompt)
	}
	last := strings.TrimSuffix(body.String()[strings.LastIndex(strings.TrimSuffix(body.String(), "\n"), "\n")+1:], "\n")
	if strings.Contains(prompt, last) {
		t.Errorf("the body's last line %q reached the prompt — the read was not bounded", last)
	}
	// The whole prompt is the bounded body plus the question and framing: far
	// under the body's own size, and at most the budget plus a small margin.
	if len(prompt) > askBodyBudget+2_000 || len(prompt) >= body.Len() {
		t.Errorf("prompt is %d bytes for a %d-byte body under a %d budget", len(prompt), body.Len(), askBodyBudget)
	}
	// The cut fell on a line boundary: the note follows a complete line.
	head := prompt[:strings.Index(prompt, "\n\n(this report was truncated")]
	if !strings.HasSuffix(head, "of a very long report body") {
		t.Errorf("the cut must land on a line boundary, got tail %q", head[len(head)-40:])
	}
}

// A report the knowledge base cannot read is named in-band (and logged), like
// every other cut the engine makes — never dropped in silence, which would let
// the agent answer "nothing documents this" about a documented area.
func TestEngineProjectKnowledgeNamesUnreadableReport(t *testing.T) {
	eng, _, store, proj := newHarness(t, &stubAgent{}, 1)
	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	decl := func(id, title string) module.ReportDecl {
		return module.ReportDecl{ID: id, Title: title, Kind: module.KindMarkdown}
	}
	if _, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "overview", RunID: "r-ok", Decl: decl("overview", "Overview"), SHA: sha, Body: "OVERVIEW BODY", Tree: report.TreeClean}); err != nil {
		t.Fatal(err)
	}
	gone, err := store.Save(report.SaveReq{ProjectID: proj.ID, ModuleID: "codebase-tour", RunID: "r-gone", Decl: decl("codebase-tour", "Tour"), SHA: sha, Body: "TOUR BODY", Tree: report.TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	// A sidecar whose body is missing: the listing still names the report,
	// and the read fails.
	if err := os.Remove(gone.File); err != nil {
		t.Fatal(err)
	}
	kb := eng.projectKnowledge(proj.ID)
	if !strings.Contains(kb, "OVERVIEW BODY") {
		t.Errorf("the readable report must still be injected:\n%s", kb)
	}
	if strings.Contains(kb, "TOUR BODY") {
		t.Errorf("a body that does not exist cannot appear:\n%s", kb)
	}
	if !strings.Contains(kb, "(report "+gone.ID+" could not be read: ") {
		t.Errorf("the unreadable report must be named in-band:\n%s", kb)
	}
}

// A panic inside the run-history observer must not swallow the UI's terminal
// event: the observer runs BEFORE Emit in the same wrapper, so it carries its
// own recover. The seam is the observer's own bookkeeping — a nil starts map
// makes the first run:started write panic, the class of bug the containment is
// for — and the events still reach Emit, the run still saves, and the observer
// keeps working for the terminal event.
func TestEngineHistoryObserverPanicDoesNotSwallowEvent(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody"}}
	eng, lg, store, proj := newHarness(t, stub, 1)
	eng.history.starts = nil // the write in noteStart panics on it

	runID, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, runID); name != "run:done" {
		t.Fatalf("want run:done to reach Emit despite the observer panicking, got %s (%s)", name, st.Error)
	}
	names := lg.names(runID)
	if len(names) < 3 || names[0] != "run:queued" || names[1] != "run:started" {
		t.Errorf("every lifecycle event must reach Emit; got %v", names)
	}
	if metas, _ := store.List(proj.ID); len(metas) != 1 {
		t.Errorf("the run must still save, got %d report(s)", len(metas))
	}
	eng.history.mu.Lock()
	panicked := eng.history.panicked
	eng.history.mu.Unlock()
	if !panicked {
		t.Error("the observer's panic must be recorded (it is logged once)")
	}
	// The terminal event was still observed: a record exists (without a start).
	if h := eng.RunHistory(proj.ID, 10); len(h.Records) != 1 || h.Records[0].RunID != runID || h.Records[0].Outcome != "done" {
		t.Errorf("the terminal event must still be recorded, got %+v", h.Records)
	}
}

// A QUIT keeps every parked record in MEMORY as well as on disk: the file is
// always a snapshot of memory, so a sync later in the shutdown window (another
// park's exit, a restored worker's cleanup, a Cancel racing the quit) must
// still list the kept records — a record absent from the file is a lost
// session on the next launch.
func TestEngineQuitKeepsEveryParkedRecordAcrossALaterSync(t *testing.T) {
	stub := &stubAgent{
		outputs:   []string{"", ""},
		errs:      []error{agent.ErrMaxTurns, agent.ErrMaxTurns},
		sessionID: "sess-two",
	}
	eng, lg, _, proj := newHarness(t, stub, 1) // a parked run releases its slot, so both park
	a, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := eng.Enqueue(proj.ID, "codebase-tour", nil)
	if err != nil {
		t.Fatal(err)
	}
	lg.waitForRun(t, "run:paused", a)
	lg.waitForRun(t, "run:paused", b)
	if recs, _ := loadParkedFile(); len(recs) != 2 {
		t.Fatalf("both runs must be on disk while parked, got %v", recs)
	}

	eng.CancelAll()    // the quit: both parks exit with their records kept
	eng.syncParkFile() // a sync inside the shutdown window
	recs, err := loadParkedFile()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range recs {
		got[r.RunID] = true
	}
	if len(recs) != 2 || !got[a] || !got[b] {
		t.Fatalf("a sync after the quit must still list both kept records, got %v", recs)
	}
	for _, id := range []string{a, b} {
		for _, n := range lg.names(id) {
			if n == "run:error" || n == "run:done" {
				t.Errorf("a park kept across a quit must emit no terminal event; %s got %s", id, n)
			}
		}
	}
}

// A Cancel that lands while a re-parked continuation worker is still winding
// down is HONORED: repark removes the worker's cancel registration in the same
// critical section that un-claims the record, so the Cancel takes the restored
// branch — record dropped, "canceled" emitted — instead of cancelling a context
// nobody reads any more and emitting nothing. The window is held open by an
// Emit that blocks on the re-park's run:paused, after the un-claim and before
// the worker's deferred cleanup.
func TestEngineCancelDuringReparkWindowIsHonored(t *testing.T) {
	stub := &stubAgent{outputs: []string{"# Overview\nbody", "# Overview\nbody"}, sessionID: "sess-new"}
	lg := &eventLog{}
	const runID = "run-window"
	reached := make(chan struct{})
	release := make(chan struct{})
	var reachedOnce, releaseOnce sync.Once
	emit := func(name string, data any) {
		if st, ok := data.(Status); ok && name == "run:paused" && st.RunID == runID {
			reachedOnce.Do(func() { close(reached) })
			<-release
		}
		lg.emit(name, data)
	}
	eng, _, proj := newHarnessEmit(t, stub, 1, 0, 0, emit, nil)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) }) // runs before the harness's CancelAll

	sha, err := project.HeadSHA(t.Context(), proj.Path)
	if err != nil {
		t.Fatal(err)
	}
	rec := parkedRecord{RunID: runID, ProjectID: proj.ID, ModuleID: "overview",
		SessionID: "sess-old", Budget: 30, SHA: sha, ParkedAt: time.Now()}
	if err := writeParkedFile([]parkedRecord{rec}); err != nil {
		t.Fatal(err)
	}
	eng.RestoreParked()

	// Bill some session spend, then set the cap below it so the resume re-parks.
	filler, err := eng.Enqueue(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name, st := lg.waitTerminal(t, filler); name != "run:done" {
		t.Fatalf("filler run: %s (%s)", name, st.Error)
	}
	eng.SetSpendCap(0.005)
	if err := eng.ResumeRun(runID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the continuation never re-parked")
	}
	// The worker sits between its un-claim and its deferred cleanup.
	eng.Cancel(runID)
	if name, st := lg.waitTerminal(t, runID); name != "run:error" || st.Error != "canceled" {
		t.Fatalf("a Cancel in the re-park window must end the run as %q, got %s %q", "canceled", name, st.Error)
	}
	releaseOnce.Do(func() { close(release) })
	if recs, _ := loadParkedFile(); len(recs) != 0 {
		t.Errorf("a canceled park must not survive to the next launch: %v", recs)
	}
	if parked := eng.Parked(); len(parked) != 0 {
		t.Errorf("Parked() after the cancel = %+v, want none", parked)
	}
	// The dying worker's cleanup left the registry clean for the id.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		_, still := eng.active[runID]
		eng.mu.Unlock()
		if !still {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	eng.mu.Lock()
	_, still := eng.active[runID]
	eng.mu.Unlock()
	if still {
		t.Error("no cancel registration may remain under the id after the worker exits")
	}
}

// The "N earliest turn(s) omitted" notice counts complete exchanges only: an
// unanswered or failed turn among the omitted indices is not history the
// reader loses, and counting it would overstate the omission.
func TestConversationOmittedCountSkipsIncompleteTurns(t *testing.T) {
	big := strings.Repeat("x", qaHistoryBudget/2)
	history := []QATurn{
		{Q: "oldest?", A: big},
		{Q: "pending?", A: ""}, // in flight or failed — skipped, never counted
		{Q: "middle?", A: big},
		{Q: "newest?", A: big},
	}
	got := conversation(history)
	if !strings.Contains(got, "the 2 earliest turn(s) omitted") {
		t.Errorf("the notice must count the two complete omitted turns, not three indices, got:\n%.200s", got)
	}
}
