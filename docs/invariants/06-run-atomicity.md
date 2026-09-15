# A multi-report run is all-or-nothing

**Rule.** `persistRun`'s save loop (called from `execute` and `resumeRestored`) rolls back the run's already-saved reports if a later one fails. A run's reports land together or not at all.

**Code.** `internal/run/engine.go` (`persistRun`'s save loop), `internal/report/store.go` (`Delete`, `LatestRun`).

**Pinned by.** `TestEngineRollsBackAPartiallySavedRun`.

## Why it exists

`Store.LatestRun` selects by newest `run_id`: a half-saved run would otherwise become the next drift module's `prior:` baseline, delivering exactly the half-a-baseline starvation that injecting *whole* runs exists to prevent — except silently, and looking complete. (The `prior:<id>` feed injects the entire newest run because a multi-report module like architecture is two diagrams; injecting only one starves the consumer of half its baseline.)

## Mechanics

The rollback is best-effort per file: a stray body is survivable (`SweepOrphans` and retention both reclaim it), whereas a half-run visible to `LatestRun` is not. It mirrors `Save`'s own body rollback when its sidecar write fails.

## How the test stages the failure

`TestEngineRollsBackAPartiallySavedRun` stages the mid-run failure through `report.safeSeg` — a report id of `..` matches the marker charset but is refused at the write — rather than by breaking the filesystem, so the test exercises the real refusal path instead of a synthetic error injection.
