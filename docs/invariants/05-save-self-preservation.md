# A save never destroys its own output

**Rule.** `Save` passes its own `runID` to `prune`, and that run is exempt from the retention sweep. The exemption is applied **after** the scan, as an extra keeper — never as one of the `keepRuns` slots.

**Code.** `internal/report/store.go` (`Save`, `prune`).

**Pinned by.** `TestPruneNeverDeletesTheSavingRun`.

## Why it exists

`Store.prune` rebuilds its keep-set from `List`, which orders by `CreatedAt` — so if two saves for one report identity (project+module+subject) overlap and the newer one's sidecar lands first, a newest-first keep-set picks *that* one and deletes the files the older save just wrote, leaving `Save` to return a `Meta` pointing at nothing.

The newest-first ordering guarantees no run can ever prune a newer sibling; a run pruning *itself* is the one case that ordering does not cover, and the exemption closes it.

## Why the exemption is applied after the scan

Seeding the saving run into the keep-set *beforehand* would make an older concurrent save evict the **newer** run to fit the cap — trading this bug for the one the newest-first ordering exists to prevent. Applied afterwards, the cap can be transiently one run over, which the next save corrects; one run over the limit for a moment is plainly better than either run losing a report.

## Why the test drives `prune` directly

The overlap is unreachable at the default retention of 25 and serialized per module by the UI's `pending` guard, so `TestPruneNeverDeletesTheSavingRun` drives `prune` directly rather than racing goroutines — which could only ever test whichever interleaving happened to occur.
