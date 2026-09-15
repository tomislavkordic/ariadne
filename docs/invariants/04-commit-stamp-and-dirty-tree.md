# Every report carries the HEAD SHA — and says when the tree was dirty

**Rule.** `execute` resolves HEAD before the agent starts and every report is stamped with it; `Save` refuses any SHA that is not 7–40 lowercase hex digits (`report.ValidSHA`), and `readMeta` hides a sidecar carrying one — the stamp reaches git's argv from the staleness loop. Staleness = `git rev-list --count <lastReportSHA>..HEAD`. Because the agent reads the *working tree*, the run also records whether that tree was confirmed clean (`report.Meta.Dirty` — sampled by `execute` before the agent and again by `persistRun` after it), and every surface that presents the stamp presents the caveat with it.

**Code.** `internal/run/engine.go` (`execute`, `persistRun`), `internal/project/git.go` (`Dirty`), `internal/report/store.go` (`Save`, `Meta.Dirty`), `ReportView`'s `.dirty-mark`, `publishedDoc` in `app_export.go`.

**Pinned by.** `TestSaveRejectsNonHexSHA`, `TestListSkipsSidecarWithInvalidSHA`, `TestDirty` (incl. untracked files), `TestEngineStampsDirtyTree`, `TestEngineDirtySampledAfterAgentToo` (an edit made *while* the agent runs must flip the stamp), and the `TestPublishedDoc` case pinning that the dirty note does not break `ParsePublished`, `TestEngineCancelAfterAgentIsNotSavedAsDirty`, `TestEnginePersistRefusesMovedHead`.

## Why disclosure, not prevention

With uncommitted changes a report reflects the tree while being stamped with the commit the run started from, so the stamp alone would overstate ("the exact commit it reflects" is true only on a clean tree) and a citation can point at a line that exists only in a working copy — which the source viewer, reading the object store at that SHA, will not show.

HEAD remains the right baseline: staleness needs a commit, and refusing to run on a dirty tree would be hostile. So the answer is disclosure — `execute` calls `project.Dirty` before the agent, `persistRun` calls it again after and stamps `report.Meta.Dirty`, the report header shows a muted mark beside the stamp, and `publishedDoc` adds a clause to the provenance header, the only place a teammate reading a committed file could learn it.

## The deliberately non-reassuring choices

- **Untracked files count as dirty.** The agent can read a file that is in no commit at all, which is exactly the case the stamp fails to describe. (It also means a repo carrying an uncommitted `.clew/reports/` from *Publish to repo* reads as dirty until those files are committed — which is true, and committing them is the intended workflow.)
- **Dirtiness is sampled TWICE — at run start and again after the agent finishes — and the stamp is the OR.** The agent reads the tree for the whole run, and a run takes minutes: an edit made mid-run puts uncommitted work in front of the agent *after* a clean start sample, so one sample alone stamps clean onto a report describing work in nobody's history. Clean at both ends is the best available evidence of clean throughout; the second sample is skipped when the first already said dirty (OR cannot go back), and a failed re-check records dirty like the first. An edit made and fully reverted *inside* the run still escapes — this is disclosure, not prevention.
- **A failed check records dirty, not clean.** "We could not tell" must not render as the reassuring answer — the same call `ProjectStaleness` makes when its rev-list fails. It does not fail the run: a report is still worth having when only its provenance detail is uncertain.
- **The tree state is a REQUIRED field of `store.Save`'s `SaveReq` (`Tree`), whose zero value `TreeUnspecified` is refused.** It is a fact about the run only the caller knows, and the value a forgetful caller would fall into ("clean") is the flattering one — the same reasoning that makes `sha` required.
- **A sidecar that lacks the field reads as absent/false**, the same shape a clean run produces — deliberately: a field-less sidecar is overwhelmingly a clean-tree report, and rendering every one of them dirty would be its own lie.

## The header-parsing constraint

The published dirty note goes **after the date** precisely because `provenanceRe` anchors module/commit/date and lets the surrounding prose drift. A note placed where it breaks that match would silently make every published doc "provenance unknown" — dated by nothing, sorted last — which is why the `TestPublishedDoc` case parses the dirty header back through `ParsePublished` rather than only checking the note is present.

## HEAD must not have moved either — and a cancel is not a fact about the tree

Both dirty samples can pass while the stamp is still wrong: a checkout mid-run (the repo explorer offers one) moves HEAD without dirtying anything, so the agent read tree B and the report would be stamped with commit A. Staleness, citation verification and the source viewer all reason from `Meta.SHA`, so a wrong stamp poisons all three. `persistRun` therefore re-reads HEAD after the agent (`HeadSHAQuick`) and REFUSES a moved HEAD, naming both commits — the same "one tree under another commit's stamp" the park path refuses on resume (invariant 14). A HEAD that merely cannot be confirmed is treated like a failed dirty sample: the tree is stamped unconfirmed rather than a paid run discarded on a transient.

The failed-sample fallback ("could not tell → dirty") has one exception: a canceled or expired context. Recording "dirty tree" on a cancel would save a report of a clean tree under a false caveat and end the run with `run:done` — the misattribution invariant 08 forbids for `FileLinesAt`. So each sample checks `ctx.Err()` before treating the error as dirty, and the run ends as canceled. Tests `TestEnginePersistRefusesMovedHead`, `TestEngineCancelAfterAgentIsNotSavedAsDirty`.
