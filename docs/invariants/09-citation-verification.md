# Citation verification is bounded, and never presents "didn't look" as a verdict

**Rule.** `verifyBody` spends git on at most `maxVerifiedFiles` (200) distinct cited paths per document. Anything it could not check — past the budget, because the tree listing failed, or because reading that one file failed — comes back `status: "unverified"`: reported and counted, never dropped, never folded into `broken`. `OK + Broken + Unverified == Total`, every "N of M" uses `checked = total − unverified` as its denominator, and no wording anywhere guesses *why* something went unchecked.

**Code.** `app_citations.go` (`maxVerifiedFiles`, `verifyBody` → `verifyBodyWith`, `CitationResult.Status`, `CitationReport.Unverified`), `internal/project/git.go` (`ErrOverCeiling`), `internal/report/citation.go` (`citationRe`: an extension-bearing path, or one of the well-known extension-less files — `Makefile`, `GNUmakefile`, `Dockerfile`, `Containerfile`, `Justfile`/`justfile`, `Procfile`, `Gemfile`, `Rakefile`, `Vagrantfile`, `Jenkinsfile`, `CODEOWNERS` — at a word boundary; `frontend/src/render/citations.ts` `CITATION` is the same pattern character for character), `frontend/src/citeBadge.ts` (the one shared chip rule), `frontend/src/render/Markdown.tsx` (per-cite tooltips), `.cite[data-status="unverified"]` in `style.css`.

**Pinned by.** `TestVerifyBodyBoundsSubprocessFanout`, `TestVerifyBodyReportsUnverifiedWhenTreeListingFails`, `TestVerifyBodyDegradesOneUnreadableFile`, `TestVerifyBodyStopsAskingAfterOneGitFailure`, `TestExtractCitationsWellKnownExtensionlessFiles`, `citations.test.ts`, `citeBadge.test.ts`.

## One unreadable file must not cost the whole document

There are three ways a check fails to complete, and all three degrade the same way — the budget, the failed tree listing, and a failed **read of a single cited file** all come back `unverified`. The last one is the tempting shortcut: returning the error instead would throw away every verdict already computed — up to 199 of them — because one path tripped something.

The trigger is easy to hit: `project.FileLinesAt` refuses a file past the 8MiB ingest ceiling rather than return a short line count (an undercount would mark a *good* citation `out_of_range`, i.e. tell the reader the report is wrong when it is right — see [08](08-bounded-ingest.md)), so a report that happens to cite one large generated or vendored file would lose its entire badge — an error where a mostly-verified document is available.

That path degrades like the other two — log it, mark that one citation `unverified` — and whether the check keeps *asking* git depends on what failed. `project.ErrOverCeiling` is git's answer about ONE file (it read the file and the file is too large), so the next path is still read. Any other failure — a timeout, a wedged repository, a failed tree listing, an unreadable resolved path — sets `gitDown`: every remaining NEW path is reported `unverified` without a subprocess, and one log line names how many were not asked. That is the stop-after-one-failure rule `ProjectStaleness` and `ListPublishedReports` apply, for the same reason: each further ask costs the full `gitTimeout` against a repository that is not answering, on the bound-method goroutine that opened the report. The seam is `verifyBodyWith(…, linesAt)`, which the tests drive with a counting `linesAt`. The one case that still aborts is a **canceled** caller — every remaining path would fail identically, and a document of 200 `unverified` results would present a canceled request as a completed check that found nothing verifiable. Same rule `project.Authorship` follows for the same reason.

## The bound: subprocesses, not bytes

`verifyBody` spends a sequential `git show` per *distinct cited path* (two, when a bare citation resolves against the tree), and the citations come from untrusted content: a report is agent output shaped by whatever repo it read, and a **published** doc is a file the repo simply committed. Its read is capped at `maxPublishedBytes`, but half a megabyte of `a1.go:1 a2.go:1 …` is still tens of thousands of distinct paths — and verification fires automatically on open, with no progress bar and no way to cancel a bound method. Without the budget, opening one such document spawns tens of thousands of sequential git processes.

Same axis as `maxAuthorshipDirs` ([08-bounded-ingest](08-bounded-ingest.md), form (a)): bytes kept and bytes read are bounded elsewhere; this bounds *work spawned*. The budget gates entry to the only block that shells out, so the file cap IS the subprocess bound; a citation to an already-verified path still gets its status, since answering it costs nothing.

## "unverified" also covers a FAILED tree listing

`verifyBody` resolves a bare citation (`api.go`) to its real path (`internal/api/api.go`) via `ListFilesAt`. If that listing fails, the resolution step never runs — so an absent *exact* path proves nothing about the citation, and reporting it `missing` would be a definite, red, "this file is not in the commit" claim about a file the reader may well be able to open.

The failure is reachable by design, not just by corruption: `gitOut` **refuses** a partial answer past its 8MiB ceiling precisely so `ResolveUnique` can never call an ambiguous path unique, so a large enough repository fails this listing every time. `verifyBody` records the failure (`listErr`), logs it, and degrades an absent exact path to `unverified` — the exact path is known absent; whether the citation is broken is unknown.

The pinning test deletes the commit's tree object, which leaves `rev-parse` (commit object only) succeeding while `ls-tree` and `git show` both fail — exercising exactly the listing-failed path with the commit still resolvable.

## One shared chip, one counting rule

The verification chip is one shared rule (`citeBadge.ts`), used by both `ReportView` and `PublishedView`. Two copies of this arithmetic is how the two panes start disagreeing about one verification result, at which point the chip stops being a trust signal and becomes a second thing to check. It concentrates the counting rule that is easiest to get wrong: **`total` is not the denominator for any claim about resolving**, since it includes citations nobody checked.

`PublishedView` renders it statically (no jump-to-first button: that reader deliberately omits the report pane's interactive extras) and only when the named commit resolved, since "provenance unknown" / "commit not in history" already occupy that row otherwise. The published doc is the surface most likely to be reading content nobody here wrote, so the aggregate is exactly the signal a reader needs before trusting it.

## Cause-neutral wording, everywhere

"unverified" has two causes and the status does not record which, so every consumer's wording names none: `Markdown.tsx` titles it "not checked, so it is neither confirmed nor broken", the CSS renders it muted (not danger-wavy — an unchecked citation must look like neither a confirmed nor a broken one), and `citeBadge`'s titles say "were not checked". Naming a cause would put a false statement in the tooltip whose whole job is telling the reader how much to trust the document — "cites too many files" on a three-citation document whose listing failed. `citeBadge.test.ts` pins the *absence* of a guessed cause.
