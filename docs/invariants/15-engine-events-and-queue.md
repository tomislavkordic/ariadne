# Engine events, the queue's holds, and the emit boundary

**Rule.** The engine reports through injected functions — `Emit` and `run.MermaidCheck` — and **must not import Wails**. `NewEngine` wraps `Emit` so a panic inside it cannot escape; a nil `Emit` is a no-op. Every run is panic-contained per run (recover → `run:error`/`ask:error` + a logged stack). A provider usage-limit refusal PAUSES the queue instead of failing every queued run, and nothing resumes without a click (`App.ResumeQueue`). Head changes are POLLED (`watchHeads`, every 5s, `HeadSHAQuick`), never watched with fsnotify. `CancelAll` on quit cancels every in-flight run and refuses new work, and its `closing` check shares the mutex critical section with `wg.Add`.

**Code.** `internal/run/engine.go` (`NewEngine`, `Emit`, the `safeEmit` wrapper that also feeds `runlog.go`'s `runHistory.observe`, `pauseOnUsageLimit`, `awaitResume`, `Resume` (what `App.ResumeQueue` calls), `QueueState`, `CancelAll`, `closing`, `ErrShuttingDown`, the per-run recover, the event drainers), `app.go` (`watchHeads`, `emitHeadMove`, `startup`/`shutdown`), `app_mermaid.go`, `internal/agent` (`ErrUsageLimit` classification), `frontend/src/useEngineEvents.ts`.

**Pinned by.** `TestEngineUsageLimitPausesQueue`, `TestParseStreamClassifiesUsageLimit`, `TestEngineSurvivesAPanickingEmit`, `TestEngineCancelAllStopsInFlight`, `TestEngineRefusesNewWorkAfterCancelAll`, `TestEngineCancelAllRacesEnqueue`, `TestRunHistoryRecordsTerminalRuns`, `TestRunLogRotatesPastTheCap`, `TestEngineHistoryObserverPanicDoesNotSwallowEvent`, `TestProbeFolderBoundsAHungStat`, `eventLine.test.ts`, `TestParseStreamProgressFromPartialMessages`, `TestBuildArgsIncludesPartialMessages`.

## Progress events are meter state

`agent.EventProgress` ("writing…" / "writing… N KB", from the CLI's partial-message stream via `--include-partial-messages`, at most one per KB of generated text) rides `run:event`/`ask:event` like any other event, but the frontend treats it as `EventTurn`'s sibling: it replaces the card's (or the Q&A turn's) activity line and is never pushed to the log (`isProgressEvent` in `eventLine.ts`, the pure phrasing shared by `run:event` and `ask:event`; `eventLine.test.ts`). Logging it would add sixty lines per 60 KB report that say nothing a reader keeps, and would push real lines out of the bounded log window. The whole assistant message still follows as an ordinary event, so nothing is counted or logged twice.

## The event vocabulary

- `run:queued|started|event|done|error` — payload `run.Status` JSON. `run:event` carries the live turn meter (`Status.Turns`/`TurnBudget`, updated in-place — never a log line per turn; see [14](14-turn-ceiling.md)).
- `run:paused|resumed` — payload `run.Status`; a run parked at the turn ceiling awaiting `App.ResumeRun`, with `App.ParkedRuns` as the mid-park mount sync.
- `queue:paused|resumed` — payload `run.QueueState` (below).
- `ask:queued|started|event|done|error` — the Q&A counterpart ([11](11-qa-statelessness.md)).
- `project:head` `{project_id, head_sha}` — from the head watcher.
- One REVERSED pair: `mermaid:check` `{id, source}` (Go→JS) / `mermaid:verdict` `{id, ok, error}` (JS→Go, `runtime.EventsOn` in startup) — the webview round-trip behind the real-mermaid gate ([03](03-output-protocol.md)).

The frontend subscribes via `EventsOn` in `useEngineEvents.ts`; the engine emits through the `Emit` func injected in `app.go`.

## Why the emit boundary is wrapped once, per call

The recover handler that contains a run's panic reports by EMITTING — so a panicking emit would escape the very handler meant to contain panics. The event drainers also emit from a goroutine with no recover of their own. `Emit` reaches into the webview, which during teardown is the thing going away, so `NewEngine` wraps the injected func in a recover once, and every emitter (recover handlers, drainers, `emitHeadMove`) relies on that.

The wrap is per-CALL, never around a drainer's range loop: a recover around the loop would abandon the channel on the first panic and park `ag.Run` writing into a full buffer — a hang instead of a crash. `run.MermaidCheck` is injected and wrapped for the same reasons.

## The usage-limit hold

When an attempt comes back `agent.ErrUsageLimit` (the adapter classifies the provider's usage/session-limit refusal):

- the failing run/ask still gets its own terminal event;
- `pauseOnUsageLimit` (idempotent, so several slots hitting the wall together pause once) holds the queue and emits `queue:paused`;
- execute's retry-once skips the refusal (it would hit the same wall);
- every queued run/ask then HOLDS at slot acquisition (`awaitResume`, checked AFTER the semaphore like the spend re-check, so a run already blocked on the semaphore cannot sail past a pause set while it waited) until `App.ResumeQueue` — **manual on purpose: nothing in this app runs, or re-runs, without a click**.

`App.QueueState` lets a frontend mounting mid-pause sync. In the UI the pause is a chip (provider message + Resume) in the `.panel-holds` row ([14](14-turn-ceiling.md) for that row's layout reasoning).

## The head watcher: polled, sequential, quick

`watchHeads` polls every 5s — no fsnotify, zero deps — via `HeadSHAQuick`, not `HeadSHA`: projects are polled in SEQUENCE, so one wedged repo on the default 60s git timeout would stall every other project's updates behind it. `App.ListProjects` walks all projects in sequence too and uses `HeadSHAQuick` for the same reason, on the startup path where the 60s variant would hold an empty window. Before either asks git, the folder is probed through `probeFolder` (`app.go`): `os.Stat` answers ENOENT at once on a missing path, but on an unresponsive SMB/NFS mount it blocks for as long as the kernel's retry policy allows and cannot be cancelled from Go, so the stat runs on its own goroutine and the caller waits at most `folderProbeTimeout` (5s, the head poll's own deadline); no answer is "missing for this tick", logged once like a missing folder (`TestProbeFolderBoundsAHungStat`).

The watcher's `project:head` emit is recover-guarded (`emitHeadMove`) for the same reason `NewEngine` wraps `Emit`: its ticker never stops, so a tick can land while the webview tears down. Its last-seen-SHA map drops unregistered projects each tick, mirroring `RemoveProject`'s eviction of the staleness memo ([18](18-staleness-and-refresh.md)) — the map is local to that goroutine, so reacting to the registry beats synchronizing it, and nothing else would ever remove an entry.

## Shutdown: `CancelAll` and the `wg.Add` pairing

Wails never cancels its lifecycle context, so `App.shutdown` cancels the derived one from `bindContext` first — the head watcher exits and bound-method git reads stop ([08](08-bounded-ingest.md)) — and then `CancelAll()` (joins in-flight goroutines with a 3s bound) cancels every active run/ask on quit — otherwise `claude` children reparent to launchd and keep billing. It also sets `closing`, which `Enqueue`/`startAsk` check in the SAME `mu` critical section that calls `wg.Add`. That pairing is the load-bearing part, not the flag: with the `Add` outside the lock it could run concurrently with `CancelAll`'s `wg.Wait` (documented `sync.WaitGroup` misuse — "Add called concurrently with Wait" — which can panic on quit, not merely miss a cancellation), and nothing would stop a run admitted mid-teardown from spawning a billed child *after* the join gave up. New work is refused with `run.ErrShuttingDown`.

## Errors surface as events

Errors reach the UI via `run:error`/`ask:error`; nothing panics outside `startup`. `go test -race` is what catches the concurrency here — the engine, the `SetModuleEnabled` mutex, and `App.reviewMu` (`SetReview` reads the previous review to carry `ReviewedAt` across note edits, so its read-modify-write is serialized — Wails dispatches bound methods on multiple goroutines).

## The emit boundary is also where the run history is written

A `run:error` whose text is exactly `canceled` is a cancel, not a failure — the frontend (`useEngineEvents`: info line, no banner, no notification) and the run history (`classifyOutcome`) both match that one word, so every cancel path must say it, the restored-park drop in `Engine.Cancel` included ([14](14-turn-ceiling.md)). A toast or notification for a run in a project other than the open one names that project (`projectName` in the shell; `runNotification`'s third argument), since two projects generating the same module would otherwise announce identically.

`~/.clew/runs.jsonl` (`runlog.go`) gets one record per run that reaches a terminal event. It is written from INSIDE `NewEngine`'s emit wrapper — `safeEmit` calls `runHistory.observe(name, data)` before the injected `Emit` — rather than from the twenty-odd sites that emit `run:done`/`run:error`. That placement is the point: every terminal event, including the one the per-run `recover` emits after a panic, passes through that single function, so a record exists for each ended run by construction and a new emit site is covered by existing. The observer runs BEFORE `Emit` and carries its own recover (`runHistory.observe`, logged once), so a bug in it costs at most one record and one log line — never the run, and never the UI's terminal event (`TestEngineHistoryObserverPanicDoesNotSwallowEvent`). `observe` keeps only the start times of runs in flight (`run:started`, first one wins across a park's resume) and derives everything else from the terminal `Status`: outcome from `terminalError`'s own wording (`"canceled"`, `"timed out…"`), agent from `Status.Agent`, cost/tokens/model/reports from the saved `Meta`s. Pinned by `TestRunHistoryRecordsTerminalRuns`.

## The run log's rotation is serialised

`observe` releases `h.mu` before `appendRun`, so two terminal events in one instant past the 5 MiB cap could both rename `runs.jsonl` → `runs.jsonl.1`, the second replacing the just-rotated file with a one-line one. `runHistory.appendRun` holds `runHistory.logMu` across rotate + append (as `appendSpend` runs under `spendLogMu`); the history's state — starts, lock, parse cache — lives on `Engine.history`, one per engine, never at package level. Both files rotate through `rotatePast`, which logs a failed rename once and keeps appending to the oversized file until a rotation succeeds.

## The closing/`wg.Add` pairing has a test that can fail

The two sequential tests named above cannot reach the race they describe (`CancelAll` returns before any `Enqueue`); `TestEngineCancelAllRacesEnqueue` fires 24 concurrent enqueues against a `CancelAll` and asserts every result is nil or `ErrShuttingDown`, no run outlives the join, and no WaitGroup misuse panics under `-race`. `TestRunLogRotatesPastTheCap` pins the run log's rotation and that `RunHistory` reads across it.

## Which context the engine runs under

The engine and the `mermaid:verdict` listener take the RAW Wails lifecycle context — which Wails never cancels — not the derived `appCtx` that `bindContext` makes for the head watcher and bound-method git reads. Every run context derives from the engine's (`withTimeout` → `e.ctx`), so runs end at quit through `CancelAll` ALONE: it is the one path that knows a QUIT around a parked run from a cancel and keeps the parked run for the next launch rather than recording it as canceled (`errParkKeptAtQuit`, [14](14-turn-ceiling.md)); a cancellation of the engine's parent context would race it and end every run as canceled. `shutdown` cancels `appCtx` (the head watcher exits, bound-method git reads stop) and then calls `CancelAll`; the engine never sees a cancelled parent. `main` logs a failed `config.OpenLog` to stderr and exits 1 when `wails.Run` fails — a launch that fails must not report success to whoever started it, which returning 0 after the log line would do.

