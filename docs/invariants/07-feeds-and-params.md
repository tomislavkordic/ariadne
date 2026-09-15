# Feeds and params: the contract between a spec and the engine

**Rule.** A feed's contract includes the params it reads BY NAME, enforced at parse — and so does a PARAM's own declaration: its type, a select's options, and whatever `subject_param`/`file_param` name are all validated there too; `{{.Params.x}}` is the resolved value while `{{.Refs.x}}` is the display label; feed names map to template keys mechanically; `@last-report` always resolves to something real.

**Code.** `internal/module/registry.go` (`feedParams`, `validParamTypes`, `parseSpec`, `applyDefaults`), `internal/run/engine.go` (`resolveParams`, `resolveFeeds`).

The same rule holds at RUN time for a select's VALUE: `resolveParams` refuses a value that is not among the declared options, before anything is billed. The inputs form remembers last-used values per module (`clew.params.<id>`, parsed through `paramMemory.ts`, which keeps only strings and string lists — a hand-edited pref cannot put another shape into the form), so a custom module edited since — or a built-in whose options changed — would otherwise run with a value it never declared, substituted into the prompt as if chosen. `ParamsForm` drops such a remembered value when it opens (falling back to the default), and the engine is the backstop. The form names what its button does — Generate, "Generate with <agent>", or Preview for a dry run — since all three entry points pass through it. Pinned by `TestEngineSelectParamMustBeAnOption`, `paramMemory.test.ts`.

The feed NAME is validated at parse as well (`validFeed`): `churn`, `authorship`, `gitlog`, `diff`, or `prior:`/`sinceprior:` over a valid module id. Without the parse-time check, `resolveFeeds` is the only one: a misspelt feed passes the loader and **Validate custom modules** and fails on the first Generate — unbilled, but far from the line that caused it. Pinned by `TestParseSpecRejectsUnknownFeed`; the vocabulary must follow `resolveFeeds`' switch.

**Pinned by.** `TestParseSpecRejectsFeedWithoutItsParams`, `TestParseSpecRejectsBadParamDeclarations`, `TestEngineRefParamShowsLabelNotSHA`, `TestDiffWorktree`, `TestEngineBaselinePinsThePriorRun`, `TestEnginePerRunAgentOverride`, `TestEnginePriorFeedInjectsWholeRun`, `TestEngineSelectParamMustBeAnOption`, `TestEngineSincePriorFeedDatesTheDrift`, `TestEngineSubjectFromRefs`, `TestEngineSubjectScopedReport`, `TestEngineTurnLimitIsGlobal`, `TestEngineWorktreeRefReachesTheFeed`, `TestMergeBase`, `TestParseSpecRejectsUnknownFeed`, `TestReviewBranchUsesMergeBase`, `TestReviewWorktreeRefusesCleanTree`, `TestStoreRunByID`, `baseline.test.ts`, `fileRun.test.ts`, `paramMemory.test.ts`, `TestEngineSincePriorFeedDegradesInBandWhenBaselineGone`, `TestReviewBranchRefusesEmptyRange`, `TestBranchesIncludeRemoteTrackingRefs`.

## The same rule for a param's own declaration

A wrong param declaration misbehaves *quietly* — the run succeeds and reports on the wrong thing — so the near-misses are rejected at parse:

- **A mistyped `type`.** `resolveParams` branches on `p.Type == "ref"` to rev-parse the value into a SHA. `"reff"` skips it, so `{{.Params.from}}` carries a raw branch name where the spec expects a commit and `{{.Refs.from}}` — which exists to show the label *while* the param holds the SHA — degenerates into the same string. The run succeeds and reports on the wrong thing. Easy to miss in testing, because the `@last-report` sentinel is resolved for **any** type and so keeps working.
- **A `select` with no `options`.** The form renders a `<select>` with no `<option>`: the user cannot pick anything, and a required param can never be satisfied, so the run is unreachable from the UI.
- **A `select` whose `default` is not among its `options`.** Nothing matches the value, so the browser displays the first option while the form submits the default — displayed and submitted disagree.
- **`options` on a non-select.** Read only in the select branch, so they are dead; the author wanted a dropdown and silently did not get one. The error names both fixes.
- **`subject_param` / `file_param` naming an undeclared param.** The worst of them: the engine stamps `params[SubjectParam]`, so a typo yields an EMPTY subject, every run of the module collapses onto one report identity, and retention — which keys on project+module+subject — has each run evict the last. A `file_param` typo advertises a file picker for an input the module does not have — and a `file_param` on a `ref` or `select` param is refused too: the picker writes a repo-relative PATH, which `resolveParams` would rev-parse (every picker-started run fails) or a select could never hold. A piece repeated in `subject_params` is refused as well: it would stamp the value twice into every subject ("HEAD · HEAD"), a different identity than the author meant.

Plus two of the same family: a param with no name, and duplicate names (two form fields writing one key, last one silently wins).

The same discipline covers **`subject_from`**: only `"params"` (the resolved value, default — `""` is normalized by `applyDefaults` like an omitted type) and `"refs"` (the display label) are accepted, and `"refs"` without a `subject_param` is rejected — there is no subject to pick a side of. The field exists because for a `ref` param the resolved side is a 40-char SHA: `subject_param="to"` alone would mint a fresh report identity per run and destroy versioning, while the label keys a branch review to its branch name and every HEAD-anchored digest to `"HEAD"`. `change-digest` and `release-notes` declare it; the engine branch is in `execute`'s subject stamping.

**`subject_params` is the composite form**: several params joined in declaration order with " · " into one identity. It exists because one axis can be too few — `change-digest` keyed on `to` alone folds a reviewer digest, a changelog, and an onboarding digest of the same range into one history, so retention evicts all but the latest and the handbook can only offer the survivor; `["to", "audience"]` makes each audience's digest its own document. The singular `subject_param` is shorthand for a one-element list (`applyDefaults` folds it before validation), declaring both spellings is rejected (which one wins would be silent — including the subtle one-element-list-naming-a-different-param shape a length check misses), every listed name must be declared, and empty pieces are dropped rather than joined ("HEAD · " must not be a different identity than "HEAD"). Tests `TestEngineSubjectFromRefs` and the rejection cases in `TestParseSpecRejectsBadParamDeclarations`.

An OMITTED type means `string`, normalized by `applyDefaults` before validation — the same treatment an empty `Kind` gets, so `""` is never a fourth legal spelling that validation has to tolerate.

## Feed → template key

`:` and `-` become `_` (`prior:architecture` → `{{.Feeds.prior_architecture}}`).

## A feed's params are part of its contract, and `parseSpec` enforces it

`resolveFeeds` looks up `params["from"]`/`params["to"]` literally for the `diff` feed, so a spec declaring `feeds = ["diff"]` with differently-named params gets an empty `from` → a range of `..HEAD` → **no commits at all**, and the run *succeeds*: empty diff in the prompt, confident report about a range with nothing in it. Nothing else catches this — `specs_test.go` checks that every template *key* is declared, not that a feed's *inputs* are — so the check lives in `parseSpec` (`feedParams`), where the params are already in hand.

Only feeds that read params are listed in `feedParams`; whether a feed NAME is known stays `resolveFeeds`' business, because duplicating that list would let the two drift, and a drift would reject a *valid* feed at load — worse than failing the run before the agent starts.

## Param value vs. display label

`{{.Params.x}}` is the *resolved* value — a `ref` param becomes a SHA (what feeds and git use); `{{.Refs.x}}` is the human label to *display* (the tag/branch/HEAD as given, or the short SHA for `@last-report`). For a non-ref param the two match. Use `Refs` in prose that shows a range (release-notes/change-digest headers), `Params`/`Feeds` for anything that must resolve to a commit.

## `@last-report`

Expands to the newest stored report's SHA, falling back to the repo's first commit (`resolveParams`) — which is what lets the diff module double as the staleness banner's "What changed?" action on a project with no prior report. The label shown for it is the short SHA, never the literal `@last-report` (internal jargon must not leak into a prompt).

## sinceprior:<id> — dating as observation

The drift modules' hardest judgment is *dating*: "present now, absent from the
baseline report" is either drift or a gap in the old report, and with no git the
agent can only infer which. `sinceprior:<id>` closes that: it resolves the
newest stored `<id>` run's commit and injects `project.Diff(sha, WorktreeRef)` —
the baseline commit against the working tree the agent actually reads. An
element the diff introduces is dated new; an element whose files it does not
touch existed at the baseline.

### Reserved run params

Two names are run OPTIONS the engine reads from the RAW params, never spec params — `parseSpec` refuses both (the `param named baseline` / `param named agent` cases of `TestParseSpecRejectsBadParamDeclarations`), because a declared param and a run option would fight over one key. `baseline` is below. `agent` dispatches ONE run to a named adapter instead of the default: `Enqueue` swaps the adapter before the availability check and before anything is billed or registered, refuses an unknown id, and because everything downstream keys on the chosen `agentID`, the park record and its resume follow that adapter rather than whatever the default is by then ([14](14-turn-ceiling.md)). The UI entry is the module card menu's **Generate with…** (shown when the build registers more than one agent), which opens `GenerateWithDialog` (overlay `generateWith`) listing every registered agent with the default marked and its pinned model, an agent whose CLI does not resolve disabled with the reason (`App.AgentAvailability` → `Engine.AgentAvailable`: the resolver alone, fetched on open — `DetectAgents`' version probe is too slow for a click; `Enqueue`'s own availability check remains the gate); the pick reaches `run(m, {}, false, id)`, and picking the default sends no option at all — a dialog rather than one menu entry per agent, so the menu keeps its length as adapters are added; a module with an inputs form carries the choice through the form on the `params` overlay's `agent` field, so the run the form submits still goes where the menu said. Pinned by `TestEnginePerRunAgentOverride`.

### The reserved `baseline` run param: pinning the prior run

By default both baseline feeds resolve the source module's NEWEST stored run.
The reserved `baseline` run param pins them to a specific one instead — the
drift-over-a-chosen-span capability, and the fix for the subject asymmetry
`Store.LatestRun` documents (for a subject-scoped source, "newest" means
whichever topic ran last).

Its rules, each preventing a specific quiet failure:

- **An engine option, never a spec param.** It is read from the RAW run params
  before `resolveParams` narrows them to the spec's declarations, and
  `parseSpec` rejects a spec param named `baseline` — a declared param would
  fight the run option over one key, and declaring it would also make every
  drift module open a params form (excluding them from bulk regeneration).
- **One lookup for both feeds** (`Engine.baselineRun` → `Store.RunByID`), so
  `prior:` and `sinceprior:` cannot disagree about which run is the baseline —
  the same two-feeds-agree rule their absence notes follow.
- **A pinned run that is gone is an ERROR, before the agent runs** (unbilled).
  The user named that exact run; degrading to the no-baseline-yet note would
  answer a different question than the one asked. The error names the likely
  cause (pruned by retention since it was selected).
- **The pin is disclosed in-band and in the identity.** The prior header reads
  "selected baseline … run", not "previous", and the artifact's subject is
  stamped `from <sha7>` — a pinned-baseline drift report is a different
  document than drift-from-latest, so it versions its own history instead of
  interleaving with (and evicting, via retention) the latest-anchored runs.
- **Refused where it cannot apply**: a module with no `prior:`/`sinceprior:`
  feed refuses the option in `execute`, before any agent starts — a `run:error`,
  not an `Enqueue` error — rather than silently ignoring it.

UI entry: the report actions menu offers "<module> from this baseline" on any
report a drift module baselines on — derived from spec feeds
(`baselineConsumers` in `baseline.ts`), never a hardcoded module list, hidden modules excluded,
and gated on the report carrying a `run_id` (older reports have nothing to
pin). Tests `TestEngineBaselinePinsThePriorRun`, `TestStoreRunByID`,
`baseline.test.ts`.

### Absence and degradation edges

Three deliberate edges: **no baseline** degrades to the same absence note the
paired `prior:` feed emits, because two feeds disagreeing about whether a
baseline exists would be a contradiction injected into one prompt; **an
unreachable baseline commit** (rebase, shallow clone) degrades IN-BAND — the
note names the missing SHA and tells the module to date by inference and say so
— because a feed that failed silently would read as "no changes since", the
exact silently-partial digest every bound in invariant 08 exists to prevent;
and **cancellation still fails the run** — the ctx check precedes the
degradation branch, mirroring FileLinesAt's rule that a killed child must not
be read as a domain answer. The feed inherits diff's ingest bounds and
truncation notes unchanged. (Specs carry no turn field — the budget every run
gets is the engine's global limit, an ask-point rather than loss prevention;
see `TestEngineTurnLimitIsGlobal`.) Tests
`TestEngineSincePriorFeedDatesTheDrift`,
`TestEngineSincePriorFeedDegradesInBandWhenBaselineGone`.

## `@worktree` — the other sentinel, and module reuse over new modules

`@worktree` (`project.WorktreeRef`) is the second sentinel beside `@last-report`: diff's `to` side only. `resolveParams` skips rev-parse for it and labels it prose for the prompt, and `Diff` routes to `diffWorktree` (`git diff <from>` with no second ref). A `from`-side use fails the feed before the agent runs, unbilled. It is a sentinel, not a new feed or module.

Both sentinels are listed for users in the params form's `.param-hint` and `docs/modules.md`'s "Ref values" table — those are the user-facing homes; keep all four surfaces (the two docs, `resolveParams`, `Diff`) agreeing.

`change-digest` is the general code-grounded digest and powers three UI actions: the StaleBanner's **What changed?** (`from=@last-report`, `audience=onboarding`), **Review a branch** (`App.ReviewBranch` → `project.MergeBase(base, branch)` then `from=<merge-base> to=<branch> audience=reviewer` — keep the merge-base step or you fold in commits the base has that the branch lacks; `TestReviewBranchUsesMergeBase` drives the bound method end to end, `TestMergeBase` covers the helper; an EMPTY range is refused before enqueue, like `ReviewWorktree`'s clean tree — `TestReviewBranchRefusesEmptyRange` — and `App.ReviewRange` gives `ReviewBranchDialog` the live commit count and merge-base to show before the click; `project.Branches` lists remote-tracking refs too and `project.DefaultBase` reads `origin/HEAD` for the base guess — `TestBranchesIncludeRemoteTrackingRefs`), and **Review my uncommitted changes** (`App.ReviewWorktree` → `from=HEAD to=@worktree`). Working-tree mode owes two disclosures a commit range doesn't — it states outright that there are **no commits** (so "no commits → say so and stop" isn't read as "nothing changed"), and it **lists untracked paths**, which `git diff` never shows and which are the new files a review most needs (paths only, bounded — the agent has Read). `ReviewWorktree` refuses a clean tree *before* enqueueing, which is why the UI can offer it unconditionally instead of putting a dirty flag on the refresh path. Tests `TestDiffWorktree`, `TestEngineWorktreeRefReachesTheFeed`, `TestReviewWorktreeRefusesCleanTree`.

`release-notes` reuses the same `diff` feed + range params but is prompt-tuned for a consumer audience — a distinct module, not a `change-digest` audience. `deep-dive` powers **Explain a file** (`App.ExplainFile` enqueues it with the bare path as `topic`).

## `subject_param` and `file_param` in the engine and the UI

`subject_param` scopes a parameterized module's report identity: the engine stamps `report.Meta.Subject` with that param's value and appends it to the title (deep-dive `subject_param="topic"` → "Deep dive: `<path>`"). `report_id` and the on-disk filename are unchanged, so history/grouping key on `report_id + subject` while the parser keeps matching the base `report_id`. Test `TestEngineSubjectScopedReport`.

`file_param` makes a module offer a 📄 file-picker on its card, and the picked path runs **that module** bound to **that param** — `fileRunPlan` (`frontend/src/fileRun.ts`) does the binding, and the sidebar callback takes the `ModuleSpec` so the card's identity cannot be lost on the way; a zero-arg handler into `App.ExplainFile` would read `file_param` as a boolean "show the button" and silently run deep-dive from ANY module's picker (the capability-vs-feature split in [01](01-spec-provenance.md)). `FilePickDialog` (overlay `filePick`) is correspondingly module-agnostic: the overlay carries DATA (`pick: explain | module id`), never a callback, and `OverlayHost` resolves it against the current handlers ([01](01-spec-provenance.md)). A module declaring `file_param` plus another REQUIRED param opens the inputs form prefilled with the picked path instead of firing a run `resolveParams` would refuse. Test `fileRun.test.ts`.

`prior:<id>` injects the whole newest *run* (`Store.LatestRun`; every save mints a `run_id`) — test `TestEnginePriorFeedInjectsWholeRun`. Kinds: `markdown` / `mermaid` / `json`; a run may mix kinds since each report validates by its own `kind`.
