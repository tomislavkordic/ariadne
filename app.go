package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"clew/internal/agent"
	"clew/internal/config"
	"clew/internal/module"
	"clew/internal/project"
	"clew/internal/report"
	"clew/internal/run"
	"clew/internal/sysproc"
)

// App is the API surface bound to the React frontend.
type App struct {
	ctx       context.Context
	cancelCtx context.CancelFunc // cancels ctx at shutdown; see bindContext
	cfg       config.Config
	cfgMu     sync.Mutex // guards cfg reads/writes from concurrent bound calls
	// saveMu serializes SaveSettings end to end — the disk commit AND the live
	// engine/agent setters after it. cfgMu alone covered the commit, so two
	// overlapping saves could commit in one order and apply in the other,
	// leaving the engine on the older values while the file held the newer.
	saveMu sync.Mutex
	// staleMu guards staleCache, the per-project memo behind ProjectStaleness.
	staleMu    sync.Mutex
	staleCache map[string]*staleMemo
	// behindCount is project.BehindCount unless a test injects a failure: the
	// one branch of ProjectStaleness a real repository cannot be made to take on
	// demand (git failing without refusing) is the one the unverified state
	// exists for, so it has to be reachable this way to be pinned at all.
	behindCount func(ctx context.Context, dir, sha, head string) (int, error)
	// reviewMu serializes SetReview's read-modify-write of a review sidecar.
	// Wails dispatches bound methods on multiple goroutines, and SetReview reads
	// the previous review to carry ReviewedAt forward across note edits — two
	// interleaved calls would otherwise both read the pre-mark state and lose the
	// original review time.
	reviewMu sync.Mutex
	projects *project.Registry
	modules  *module.Registry
	store    *report.Store
	engine   *run.Engine
	// The once-per-process notification authorization (app_notify.go).
	notifyState
	// missingLogged: project ids whose folder the head watcher has reported
	// missing (pollableProjects) — watcher-goroutine local, like its `last` map.
	missingLogged map[string]bool
	// freshnessWarned: published commits whose HEAD comparison already failed
	// once this process (publishedFreshness), so a wedged repository logs one
	// line per commit rather than one per refresh.
	freshnessWarned sync.Map
	// agentIDs are the adapters this build registered, for the Settings picker
	// and for validating default_agent before it is persisted. Written once in
	// startup, read-only afterwards.
	agentIDs []string
	// mermaidWaits correlates the engine's real-mermaid checks with the
	// webview's verdicts (app_mermaid.go).
	mermaidWaits mermaidWaiter
}

func NewApp() *App { return &App{} }

// Version returns the configured product version (wails.json info.productVersion),
// shown in the in-app About surface. The native macOS About dialog reads the same
// source (see appVersion in main.go).
func (a *App) Version() string { return appVersion() }

// bindContext derives the app context from the Wails lifecycle context. Wails
// never cancels its own (it is Background plus values, in v2.15 as before), so
// a child with a cancel func is what lets shutdown actually stop the work that
// runs under it: bound-method git reads and the head watcher. The child keeps
// the parent's values, which is all the runtime calls (dialogs, notifications,
// EventsEmit) read from it.
func (a *App) bindContext(ctx context.Context) {
	a.ctx, a.cancelCtx = context.WithCancel(ctx)
}

// appCtx is the context for git and other subprocess work started from a bound
// method — the derived context bindContext made, so quitting cancels reads still
// in flight instead of leaving git children running against a tearing-down app,
// the same reason a run's git work is bounded by the run's own context.
//
// Falls back to Background when startup has not run: the unit tests construct an
// App directly, and context.WithTimeout(nil, …) panics. A bound method can only
// be called after startup in the real app, so the fallback is for tests alone.
func (a *App) appCtx() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

func (a *App) startup(ctx context.Context) {
	a.bindContext(ctx)
	// A panic here kills the app before any window appears — and the runtime
	// writes panics straight to fd 2, which log.SetOutput does NOT redirect, so
	// in a Finder launch (no attached terminal) the reason would be lost
	// entirely. Record it through the logger (which tees to ~/.clew/clew.log —
	// see main) and then re-panic, so the failure is still loud but no longer
	// undiagnosable. Covers every startup panic, not just must()'s.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("clew: startup failed: %v\n%s", r, debug.Stack())
			panic(r)
		}
	}()
	must := func(err error) {
		if err != nil {
			panic(err) // fail loudly; the deferred handler above logs the reason
		}
	}
	var err error
	a.cfg, err = config.Load()
	must(err)
	a.projects, err = project.LoadRegistry()
	must(err)
	a.modules, err = module.Load()
	must(err)
	a.store, err = report.Open()
	must(err)
	a.store.SetRetention(a.cfg.MaxRunsPerModule)
	// Seed the registry's hide/show overrides; applied over each spec's declared
	// Enabled at list time (stale overrides for removed modules are ignored).
	a.modules.SetOverrides(a.cfg.ModuleOverrides)
	// Pin the agent binary before anything can resolve it (Available() runs on
	// the first enqueue). Empty clears the pin and leaves auto-detection alone.
	agent.SetClaudePath(a.cfg.ClaudePath)
	agent.SetCodexPath(a.cfg.CodexPath)
	agents := map[string]agent.Agent{
		"claude-code": agent.ClaudeCode{},
		"codex":       agent.Codex{},
	}
	for id := range agents {
		a.agentIDs = append(a.agentIDs, id)
	}
	// Sorted: this list feeds the Settings agent picker, and map-range order
	// would shuffle the dropdown per launch.
	sort.Strings(a.agentIDs)
	// config.json is hand-editable and Load does not validate default_agent —
	// only SaveSettings does. An unknown id handed to NewEngine would fail
	// every run at enqueue ("agent not registered") behind a picker showing a
	// value not among its options, with no log line naming the cause. Same
	// treatment as agent_models below: logged, and a registered agent used in
	// memory; the file keeps the typo until the next Settings save rewrites it.
	if id, ok := resolveDefaultAgent(a.cfg.DefaultAgent, a.agentIDs); !ok {
		log.Printf("clew: config default_agent %q is not an agent this build registers (%v); using %q until Settings is saved", a.cfg.DefaultAgent, a.agentIDs, id)
		a.cfg.DefaultAgent = id
	}
	// NOTE: these are the INITIAL values. Only max_concurrent_runs is truly
	// startup-only (the semaphore channel is sized here and cannot be resized
	// under in-flight runs without recreating the engine — which would also
	// reset the session spend total the cap is enforced against). Every other
	// limit is read at its point of use and re-applied live by
	// App.SaveSettings; the Settings dialog's per-field restart flag
	// (SETTINGS_FIELDS) carries that split to the user.
	// The mermaid:verdict listener attaches before the engine exists, so no
	// run can race the subscription; a.checkMermaid is the webview round-trip
	// behind the engine's real-mermaid gate (app_mermaid.go).
	//
	// The listener and the engine take the RAW Wails ctx, not the derived
	// a.ctx that bindContext made for the head watcher and bound-method git
	// reads. Deliberate: every run context derives from the engine's
	// (withTimeout → e.ctx), and shutdown must end runs through CancelAll —
	// which knows a parked run is being QUIT around, not canceled
	// (errParkKeptAtQuit, docs/invariants/14) — never through a context
	// cancellation racing it, which would record every parked run as canceled.
	runtime.EventsOn(ctx, "mermaid:verdict", a.onMermaidVerdict)
	// System notifications (app_notify.go): the platform delegate, and a click
	// on a notification bringing the window forward.
	a.initNotifications()
	a.engine = run.NewEngine(ctx, agents, a.cfg.DefaultAgent, a.modules, a.projects,
		a.store, a.cfg.MaxConcurrentRuns, runTimeoutFor(a.cfg.MaxRunMinutes),
		a.cfg.MaxSpendUSDPerSession,
		func(name string, data any) { runtime.EventsEmit(ctx, name, data) },
		a.checkMermaid)
	// The turn limit is live (nothing captures it; re-applied on every
	// Settings save) — the constructor above already carries the other
	// limits. Only the semaphore size is structural: it cannot be resized
	// under in-flight runs.
	a.engine.SetTurnLimit(a.cfg.MaxTurnsPerRun)
	// The month cap is live too, and enforced against the ledger — which is
	// loaded below, so a cap set here has its total by the time a run can ask.
	a.engine.SetMonthSpendCap(a.cfg.MaxSpendUSDPerMonth)
	// Parked runs from a previous launch: the CLI kept their sessions, this
	// restores the runs' halves (parked.json) so ParkedRuns can offer them.
	// Before watchHeads and before any frontend mount can ask.
	a.engine.RestoreParked()
	// The persistent spend ledger's totals (spend.jsonl) — loaded once here,
	// kept current by recordUsage.
	a.engine.LoadSpendLedger()
	// Per-agent model pins are read per invocation (like the default agent):
	// seeded here, re-applied live by SaveSettings. An id this build no longer
	// registers is logged, not fatal — the file may predate the change.
	for id, m := range a.cfg.AgentModels {
		if err := a.engine.SetAgentModel(id, m); err != nil {
			log.Printf("clew: config agent_models: %v", err)
		}
	}
	go a.watchHeads(a.ctx)
	// Reap temp files stranded by a crash mid-atomic-write (nothing else prunes
	// them). Background + best-effort so it never delays launch; 24h keeps clear
	// of any write in progress.
	go config.SweepTempFiles(24 * time.Hour)
	// Same posture for report bodies whose .meta.json never landed (a crash
	// between Save's two atomic writes): invisible to List, so nothing else ever
	// reclaims them. Same 24h guard, for the same reason — a body written
	// seconds ago may belong to a Save still in progress.
	go a.store.SweepOrphans(24 * time.Hour)
}

// shutdown runs when the app is quitting (Wails OnShutdown). Wails does not
// cancel the lifecycle context, so we cancel our derived one (stopping the head
// watcher and any bound-method git read still in flight) and then every
// in-flight run/ask — otherwise the spawned claude processes are reparented and
// keep billing tokens after the window is gone. Assumption: no bound method
// (e.g. a RunModule IPC call) lands after this returns; a run enqueued in that
// narrow window would not be cancelled. Acceptable for a desktop app that is
// tearing down its own UI.
func (a *App) shutdown(context.Context) {
	if a.cancelCtx != nil {
		a.cancelCtx()
	}
	if a.engine != nil {
		a.engine.CancelAll()
	}
	// The log file main opened stays open on purpose: CancelAll's join and
	// anything after it may still log, and the process is exiting anyway.
}

// launchTimeout is how long runLaunch WAITS for an external launcher before
// treating it as handed off. `open`/`code`/`xdg-open` return in well under a
// second, so an early non-zero exit is still reported to the caller; a launcher
// still running at the deadline is a foreground program — a user-typed
// `emacs {file}` or `gvim -f`, xdg-open's resident handlers — and is left
// running, never killed. The wait bounds the calling bound method, not the
// child.
const launchTimeout = 10 * time.Second

// runLaunch starts a GUI launcher and reports how it went within
// launchTimeout: a start failure (binary missing) and an early non-zero exit
// are errors; a launcher still running at the deadline is DETACHED — nil, the
// hand-off assumed — and reaped by the waiting goroutine whenever it exits,
// so the file the user asked to open stays open in whatever program took it.
// It takes no app context on purpose: the launchers are one-shot hand-offs
// (`open`, `code`, `xdg-open`) called from the platform files as free
// functions, and a quit has nothing to stop — the child is the user's editor.
func runLaunch(name string, args ...string) error {
	return launch(launchTimeout, name, args...)
}

// launch is runLaunch with the wait as an argument (tests use a short one).
func launch(wait time.Duration, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	sysproc.Hide(cmd) // a GUI process on Windows flashes a console per exec otherwise
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }() // outlives the wait for a foreground launcher; reaps it
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return nil
	}
}

// watchHeads polls each registered project's HEAD and emits a
// project:head event when it moves — live staleness without a manual
// refresh. Polling (not fsnotify) keeps the dependency count at zero;
// rev-parse on a handful of repos every few seconds is negligible.
// Uses HeadSHAQuick, not HeadSHA: the projects are polled in sequence, so a
// single wedged repo on the default 60s git timeout would stall every other
// project's updates behind it.
func (a *App) watchHeads(ctx context.Context) {
	last := map[string]string{}
	if a.missingLogged == nil {
		a.missingLogged = map[string]bool{}
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			projects := a.projects.List()
			registered := make(map[string]bool, len(projects))
			// A folder that is not there gets no git call: the answer is known,
			// and polling it would spawn a failing subprocess every tick for the
			// life of the process — or, on an unmounted volume, stall the whole
			// tick on the 5s poll timeout so every other project's HEAD move is
			// seen late. Said once per disappearance (ListProjects marks it).
			for _, p := range pollableProjects(projects, a.missingLogged) {
				registered[p.ID] = true
				sha, err := project.HeadSHAQuick(ctx, p.Path)
				if err != nil {
					continue
				}
				if prev, ok := last[p.ID]; ok && prev != sha {
					emitHeadMove(ctx, p.ID, sha)
				}
				last[p.ID] = sha
			}
			// Forget unregistered projects, mirroring RemoveProject's eviction of
			// the staleness memo — nothing else ever removes an entry from this
			// map and it lives for the whole process. Done here rather than in
			// RemoveProject because this map is local to the watcher goroutine, so
			// reacting to the registry is cheaper than synchronizing it. A
			// MISSING project stays registered (its entry is kept so the return
			// of the folder is a plain "prev != sha" comparison, not a fresh
			// first sighting).
			for _, p := range projects {
				registered[p.ID] = true
			}
			for id := range last {
				if !registered[id] {
					delete(last, id)
				}
			}
		}
	}
}

// pollableProjects returns the projects whose folder answered a bounded
// existence probe, so the watcher spends git only where git can answer.
// `logged` remembers which project ids have been reported missing, so the
// disappearance is logged once and the return once — not every 5s tick. A
// folder that did not answer within folderProbeTimeout counts as missing for
// THIS tick (and is logged the same once), so one hung mount costs the other
// projects at most that wait, never the tick.
func pollableProjects(projects []project.Project, logged map[string]bool) []project.Project {
	out := make([]project.Project, 0, len(projects))
	for _, p := range projects {
		if err := probeFolder(p.Path, folderProbeTimeout, os.Stat); err != nil {
			if !logged[p.ID] {
				logged[p.ID] = true
				log.Printf("clew: project %s: folder %s did not answer (%v); not polling its HEAD until it does", p.Name, p.Path, err)
			}
			continue
		}
		if logged[p.ID] {
			delete(logged, p.ID)
			log.Printf("clew: project %s: folder %s is back; polling its HEAD again", p.Name, p.Path)
		}
		out = append(out, p)
	}
	return out
}

// folderProbeTimeout bounds how long a project-folder existence probe waits for
// the kernel. Equal to the head poll's own deadline (project.HeadSHAQuick's
// 5s): the probe and the poll share one watcher tick and one picker listing,
// and this is the most one project may cost the others in either.
const folderProbeTimeout = 5 * time.Second

// errFolderProbeTimedOut marks a stat that had not answered within the
// probe's deadline. It is not ENOENT: the folder may well exist behind a
// mount that is not responding.
var errFolderProbeTimedOut = errors.New("did not answer within the probe deadline")

// probeFolder reports, within timeout, whether path can be stat'ed. os.Stat is
// cheap on a MISSING path — the kernel answers ENOENT at once — but on an
// unresponsive network mount (an SMB or NFS share whose server is gone) it
// blocks for as long as the kernel's own retry policy lets it, minutes or
// indefinitely, and Go cannot cancel a blocked syscall. So the stat runs on
// its own goroutine and the caller waits at most timeout; no answer is
// errFolderProbeTimedOut, which the callers treat as "missing for this call"
// (the watcher skips the HEAD poll, the picker marks the row). The goroutine
// stays blocked until the kernel returns — one per unanswered probe, the cost
// a hung mount imposes and nothing here can lift; the bounded wait is what
// keeps the tick and the picker moving. stat is a parameter because nothing
// portable makes a real stat slow, so the test hands in one that blocks.
func probeFolder(path string, timeout time.Duration, stat func(string) (os.FileInfo, error)) error {
	done := make(chan error, 1)
	go func() {
		_, err := stat(path)
		done <- err
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return errFolderProbeTimedOut
	}
}

// emitHeadMove is the watcher's guarded emit, mirroring the recover the
// engine wraps around its own Emit (see NewEngine): EventsEmit reaches into
// the webview. shutdown cancels the watcher's context first, but a tick already
// past the select when that happens still emits while the webview tears down
// and CancelAll's join runs for up to 3s — a panic there would kill the
// process before the agent children are reaped, which is the exact
// orphaned-and-still-billing outcome shutdown exists to prevent.
func emitHeadMove(ctx context.Context, projectID, sha string) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("clew: project:head emit panicked (webview tearing down?): %v", r)
		}
	}()
	runtime.EventsEmit(ctx, "project:head",
		map[string]string{"project_id": projectID, "head_sha": sha})
}
