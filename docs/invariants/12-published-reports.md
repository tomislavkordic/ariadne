# Published reports: untrusted repo content, never merged into the store

**Rule.** A file under `<project>/.clew/reports/` is untrusted repo content: it is listed, dated against HEAD, and verified — but never merged into the local store and never becomes a `Meta`. Every read of it is bounded, the read path creates nothing in the working tree, and every degradation (unparseable provenance, unreadable file, capped listing) is visible rather than silent.

**Code.** `app_published.go` (`ListPublishedReports`, `ReadPublishedReport`, `VerifyPublishedReport`, `publishedDirForRead`, `publishedEntry` — the one bare-name + `Lstat` + regular-file admission both the reader and `RevealPublished` go through), `app_export.go` (`PublishReport`, the write-path `reportsDir`), `internal/report/published.go` (`ParsePublished`, `PublishedTitle`), `components/PublishedView.tsx`, `frontend/src/citeBadge.ts`.

**Pinned by.** `TestParsePublished*`, `TestPublishedTitleScanIsBounded`, `TestPublishedReportsRoundTrip`, `TestPublishedReportsRefuseSymlinkEscape`, `TestReadPublishedFileBoundsTheRead`, `TestListPublishedIsHeadersOnlyAndReportsSkips`, `TestListPublishedListsUnreadableRatherThanHiding`, `TestListPublishedReadsOnlyTheHead`, `TestListPublishedStopsAskingAfterOneFailure`, `TestPublishedTitleIgnoresHeadingsInFences`, `TestPublishName`, `TestPublishedDoc`, `TestReportsDirRejectsSymlinkEscape`, `TestPublishReportWritesToRepo`, `TestCreateModuleTemplateRefusesSymlinkEscape`, `TestPublishedFreshnessSeparatesFailureFromRefusal`, `TestPublishedTitleIgnoresHeadingsInTildeFences`, `TestRevealPublishedRefusesUnsafeNames`, `TestExtractCitationsFenceRules`, `TestParsePublishedRequiresAHexCommit`, `TestParsePublishedToleratesEditorArtifacts`.

## The loop, and why a published file is never a `Meta`

`PublishReport` writes Markdown with a provenance header into `<project>/.clew/reports/` (stable path, so re-publishing is a clean diff; 0644 on purpose — it is written INTO the repo for the team to commit). `ListPublishedReports`/`ReadPublishedReport` read those files back, so a clone shows the team's reports in a "From the repo" sidebar section — publishing is a loop, not an export.

**Publishing over a differing copy asks first.** The menu item is "Publish to repo…" and the SHELL owns the action (`publishReport` in `app.tsx`, not `ReportView`): it reads `publishStatusFor` over the listed published files, and when a copy exists at ANOTHER commit — possibly a teammate's — it confirms ("Replace the published copy?", primary style, naming both commits; a committed copy is recoverable through git) before `PublishReport` overwrites it. Same commit or no copy: written at once. The write is in place on purpose (a clean diff), so the confirmation is the only thing between one click and a replaced file.

A `Meta` is something this app generated: its commit stamp, cost, and verified citations are facts this process produced. A published file's provenance is a prose line parsed best-effort — `ProvenanceOK` is false when it doesn't parse, and the file is **still listed**, because losing a teammate's knowledge is worse than admitting we can't date it.

## Staleness is the point of surfacing them

Each entry carries `Behind`/`SHAKnown` against HEAD. A commit missing from this clone reads "not in history", never "up to date" — the reassuring rendering of "we don't know" is the one thing this surface must not produce. **There is a third state**: `Unverified` — git did not answer (a timeout, a wedged repository). It is a failure, not a verdict, so the row and the pane say "freshness unverified", never "commit not in history"; `publishedFreshness` (`app_published.go`) separates the two with `project.IsGitRefusal`, the same line the staleness memo draws, and logs the failure. Citations stay plain text in both negative states (`SHAKnown` false). Test `TestPublishedFreshnessSeparatesFailureFromRefusal` (a canceled context stands in for the failure).

## Read-path guards

- `publishedDirForRead` refuses a `.clew/reports` symlink escaping the repo and **creates nothing** — unlike the write-path `reportsDir`, so opening a project can't litter a working tree.
- Names must be bare (no separators) and regular files.
- The read is bounded at ingest: `io.LimitReader` at `maxPublishedBytes`+1, so a huge committed `.md` never lands in memory whole (capping *after* `os.ReadFile` would spike once per file on every project open). Truncation goes through `textutil.CutClean` (line boundary + partial-rune trim).
- The listing is **headers only** (`Body` cleared) — keeping bodies would ship every published file's full text over the bridge on each project open.
- The `maxPublishedFiles` cap reports what it dropped via `Skipped` on the first entry rather than truncating silently, and because every surviving candidate becomes an entry, `Skipped` counts the cap alone.
- A present but **unreadable** file (restrictive mode, a fifo, a symlinked entry) is **listed with `Unreadable` set, not skipped** — hiding it would make a directory of unreadable files indistinguishable from a repo that publishes nothing, and would lose a teammate's report without a trace. It is logged too, and the sidebar row reads "couldn't read".
- The title scan skips fenced blocks, so a `# comment` inside a code block can't become a doc's title.

## Citations verify at the published SHA, not HEAD

`PublishedView` deliberately omits history/export/review/Q&A, but carries the citation-verification chip (`citeBadge.ts`, shared with the report header): this is the surface most likely to be reading content nobody local wrote, so the aggregate is exactly the signal a reader needs — per-citation marks alone would mean auditing the whole document to learn what the chip says at a glance.

`file:line` citations become clickable only after `VerifyPublishedReport` has checked them against the commit the header names. It re-reads the file server-side so provenance parsing stays in one place, and returns `SHAKnown=false` when the header doesn't parse or names a commit this clone lacks — in that case the frontend passes no `citeStatus`/`onOpenCitation` and `Markdown` leaves citations as plain text, because a click that silently landed on HEAD would show a different revision than the author cited. Clicking opens the source viewer at the published SHA, showing that commit's content, not HEAD's.

## Refresh

The list reloads inside `refreshProject`, which the `project:head` watcher also triggers — a `git pull` picks up new team reports within the 5s poll. Only a hand-edit to `.clew/reports` that does not move HEAD waits for a project switch.

**The open pane follows the list.** The open doc is read once (header + body) and would otherwise stay a snapshot while `published` reloads on every refresh — after a `git pull` the sidebar row would say "3 behind" over a pane still saying "1 behind", or show a new commit over the old body. `usePublishedDoc` reconciles on every change to `published`: a doc whose file is gone is closed with a status notice (the reader is looking at it), one whose header changed (commit, behind, `sha_known`, `unverified`, provenance, date) is re-read so the pane and the row agree. Keyed on the list only — the re-read changes the doc, never the list, so it cannot ping-pong. Reads are SEQUENCED (`openSeq`): two quick clicks on different rows fire two reads, and only the newest one's result lands, the rule `refreshProject` applies to its listings.

## Publish status on the sidebar row

The Reports list marks a row whose report has a copy in `.clew/reports/` (`publishStatus.ts`, `.published-mark`). The match is by NAME — `publishName(report_id)`, mirrored from `app_export.go` and pinned by the same test table on both sides — and the mark states one of three facts against the row's own commit: `same` (the header's short SHA prefixes the run's SHA), `differs` (it names another commit), `unknown` (the header did not parse, or the file is unreadable). It never says "up to date", "newer" or "older": a published copy at another commit may be either, and its header is a claim the repo makes, not something this app verified.

Publishing keys on the report id, not the subject, so every topic of a subject-scoped module (deep-dive) publishes to one `deep-dive.md`. The row therefore attributes that shared file to a topic only when the commit matches; a differing or unreadable copy could belong to any sibling, and the honest rendering is no mark rather than a possibly-wrong one. The tooltip names the file and both commits, so the reader can decide whether to re-publish.

## The other write into the repo

`PublishReport` is not the only write under `<project>/.clew/`: `App.CreateModuleTemplate("project")` scaffolds a module under `.clew/modules/`. Both go through `clewSubdir` (`app_export.go`) — resolve-and-check every existing component, create, re-check — so a repo committing `.clew -> /elsewhere` gets a refusal from either, never a file at the link's target. The scaffold additionally probes free names with `Lstat` (a dangling symlink counts as taken) and creates with `O_EXCL` (a symlink appearing after the probe fails the open rather than being written through). Test `TestCreateModuleTemplateRefusesSymlinkEscape`.

## The pane shares the report's document tools

⌘F and the Sections menu are ONE implementation mounted by both panes — `useFindInDoc.ts` + `FindBar.tsx`, `useHeadings.ts` + `SectionsMenu.tsx` — so the shortcut the Help dialog lists as "Find in the open document" works on a teammate's committed doc — often the longest document in the app — exactly as on a report. The shell's Escape closes WHICHEVER document is open (`closeReport` in `app.tsx` closes the published doc when one is open — a published doc has no `reportId`, so clearing the id alone would leave Escape inert). The pane has the report's kebab too (`Document actions`): Readable/Full width · Copy raw source · Open in editor · Reveal — and, when the provenance header names a module this build has, **Generate “<module>” locally** (paid; through `regenerate`, so the shadow gate still applies), the way back into the loop; nothing here exports, publishes or deletes, since the file is the team's. `App.RevealPublished` applies the read path's containment (bare name, regular file, escape-checked directory — `TestRevealPublishedRefusesUnsafeNames`). The citation chip jumps to the first unresolved citation like the report's (`citeJump.ts`); an unreadable file is a DISABLED row with the reason on its wrapper, listed but not clickable into an error; the provenance date is formatted like the report header's; "Close document (Esc)" names the key.

## The re-check on the opened handle uses SameFile

`readPublishedFile` Lstat-checks the path, opens it, then re-checks the OPENED handle. A mode check alone closes only the fifo gap — a symlink swapped in between resolves to a regular TARGET, whose mode is regular too — so the re-check also requires `os.SameFile(fi, fi2)`: device and inode of the object opened must be the object Lstat saw.

## A failed LISTING is unknown, not empty

`refreshProject` keeps the last good `published` list on a `ListPublishedReports` rejection and records `publishedError` (`usePublishedDoc`); it does not empty the list. The sidebar says the rows may be stale, and the open doc's reconcile stands down while the error is set — an empty list there would read as "no longer published" and close the reader's document on the strength of a failed read. A project switch still empties the list (`resetPublished`).

## The header is read from the first NON-BLANK line, and both fence markers are fences

`ParsePublished` scans to the first non-blank line within `headerScanLines` (5) — tolerating a byte-order mark and CRLF endings — and stops there whatever it says: reading line 1 alone would turn a well-formed file whose editor prepended a blank line into "provenance unknown", and reading further would let a header quoted deeper in the body parse. `PublishedTitle` treats `~~~` as a fence like ``` — a `~~~` block opening with `# build` would otherwise title the document. The fence rule itself is `textutil.FenceState`, the ONE scanner the title scan, the citation extractor and the output-protocol parser (`scanMarkers`, [03](03-output-protocol.md)) all walk: ``` and `~~~` are fences, a closer must be at least as long as its opener, a quoting ```` fence keeps its ``` example fenced, an unterminated fence runs to the end, and four spaces of indent is never a marker — so what is fenced for one is fenced for the others and for the renderer, which linkifies nothing inside `<pre>` (`TestExtractCitationsFenceRules`). It lives in `internal/textutil` because `internal/report` imports `internal/module`, so the module package cannot import it from `internal/report`. Tests `TestParsePublishedToleratesEditorArtifacts`, `TestPublishedTitleIgnoresHeadingsInTildeFences`.

## The listing reads heads, and stops asking a repository that is not answering

The listing is headers-only in its READ as well as its output: `readPublishedFile` takes its cap from the caller — `maxPublishedListBytes` (64 KB) for `ListPublishedReports`, `maxPublishedBytes` (512 KB) for `ReadPublishedReport`, the only caller that sets `Truncated`, since the listing's cut says nothing about the document. The header is the FIRST non-blank line, searched within the first five lines (`headerScanLines`), and the title within the first forty, and the listing runs on every `refreshProject`; reading every file to the full cap there would pull up to `maxPublishedFiles` × 512 KB through memory and `CutClean` to show a title and a staleness word. Test `TestListPublishedReadsOnlyTheHead`.

Freshness has the same shape as the staleness memo's ([18](18-staleness-and-refresh.md)): one `BehindCount` per distinct published commit, each under the full 60 s `gitTimeout`, and a failure deliberately not memoized. Against a wedged repository (a stale `index.lock`, an unmounted volume), asking once per commit would be N × 60 s per refresh, repeated every refresh. After git FAILS once in a listing (a refusal — "commit not in history" — is an answer and does not count), the remaining commits are marked unverified WITHOUT asking, one log line names how many, and the next refresh asks again. `publishedFreshness` goes through the same `App.behind` seam the staleness path uses, so the rule is tested with an injected failure rather than a wedged repo. Test `TestListPublishedStopsAskingAfterOneFailure`.

## The commit field must look like a commit

`provenanceRe` requires 7–40 hex digits in the commit field, so a malformed commit is a header that does not parse, for that file alone. The field is untrusted repo content that reaches git's argv (through `BehindCount`): unconstrained, a value such as `--foo` reaches `guardRef`, whose refusal is not an `ExitError`, so `publishedFreshness` would read it as an infrastructure failure — and since the listing stops asking git after one failure (above), that one file would mark every other teammate's report unverified without a single git call. Test `TestParsePublishedRequiresAHexCommit`.

`usePublishedDoc`'s sequenced read applies its "still wanted" predicate to the failure path too: a read that lost the race to a newer click, or outlived a project switch, drops its document AND its error — otherwise the new project's pane would show "this repository publishes no reports" about the project the user just left.

