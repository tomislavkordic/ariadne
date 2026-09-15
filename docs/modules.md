# Modules

Modules are data, not code — TOML files with a prompt template, an output contract, a tool policy, and declared feeds. Thirty-three built-ins ship (`change-digest` doubles as the PR-style branch review), all enabled, all on demand. A freshly-added project opens on a **guided first run**: one click generates the *Start here* set (overview, tour, run/debug) with a read-progress checklist.

Back to the [README](../README.md).

## The built-in modules

| Module | Category | Kind | Notes |
| --- | --- | --- | --- |
| overview | Start here | markdown | high-level "what & why", gitlog feed |
| codebase-tour | Start here | markdown | entry points + a suggested reading order |
| run-debug-test | Start here | markdown | marks unverifiable claims UNVERIFIED |
| architecture | Architecture | mermaid ×2 | one run → context + container diagrams |
| import-graph | Architecture | mermaid + markdown | internal package/import graph (cycles highlighted) + notes |
| data-model | Architecture | mermaid | erDiagram; degrades honestly on repos with no persistence |
| api-surface | Architecture | markdown | routes, exported API, CLI tree, plugin contracts |
| dependencies | Architecture | markdown | external dep surface + supply-chain risk & licenses (external complement to import-graph) |
| concurrency-map | Architecture | markdown | concurrent actors, what each lock/channel guards, lifecycle & shutdown, race/deadlock risks |
| domain-glossary | Concepts | markdown | the project's vocabulary |
| key-flow | Concepts | mermaid + markdown | required `flow` param; one action traced end to end — sequence diagram + notes on state, failures, hooks |
| deep-dive | Concepts | markdown | required `topic` param; a 📄 file-picker on its card (or ⌘K) runs a file-scoped dive |
| code-conventions | Practices | markdown | naming, error handling, layering, and the idioms to copy — evidence-gated (2+ examples per rule) |
| testing-guide | Practices | markdown | test architecture + a worked "write one now" example |
| recipes | Practices | markdown | checklists for the additions this repo repeats (endpoint, model, command), derived by diffing existing examples |
| contributing | Practices | markdown | gitlog feed; written rules vs observed history |
| config-envs | Practices | markdown | configuration & environment surface |
| deployment-map | Practices | markdown | how it ships |
| decisions | Practices | markdown | design rationale, documented or reconstructed |
| hotspots | Risk & quality | markdown | churn + gitlog feeds |
| tech-debt | Risk & quality | markdown | `prior:` + `sinceprior:` feeds — self-comparing, drift-dated ledger |
| test-gaps | Risk & quality | markdown | risk-prioritized coverage gaps — where untested code would hurt most |
| security-map | Risk & quality | markdown | trust boundaries & controls for reviewers — not a vuln hunt |
| performance | Risk & quality | markdown | static read of likely hot-path costs & unbounded growth — ranked, not profiled |
| observability | Risk & quality | markdown | logging/metrics/tracing + error-handling anti-patterns & operator blind spots |
| ownership | Risk & quality | markdown | authorship feed |
| change-digest | Staying current | markdown | `from`/`to`/`audience` params + diff feed; powers the banner's **What changed?** and *Review a branch…* |
| release-notes | Staying current | markdown | `from`/`to` params + diff feed; user-facing notes for a tag range |
| arch-drift | Staying current | markdown | `prior:architecture` + `sinceprior:architecture` feeds — needs a stored architecture run first |
| schema-drift | Staying current | markdown | `prior:data-model` + `sinceprior:data-model` feeds — entities, fields, and relationships that changed since the stored diagram, destructive changes flagged; needs a stored data-model run first |
| api-drift | Staying current | markdown | `prior:api-surface` + `sinceprior:api-surface` feeds — added/removed/changed contract since the baseline, classified breaking or additive; needs a stored api-surface run first |
| dep-drift | Staying current | markdown | `prior:dependencies` + `sinceprior:dependencies` feeds — what entered, left, or changed in the supply chain since the baseline; needs a stored dependencies run first |
| docs-audit | Staying current | markdown | `prior:docs-audit` + `sinceprior:docs-audit` feeds — every checkable doc claim verified against the code, with a fixed/newly-stale delta |

## Drift baselines

Drift modules compare against your **newest** stored run of the source report by default — but the baseline is selectable: open any run of that report (older ones via the report header's History dropdown) and its actions menu offers ***\<module\> from this baseline*** — e.g. an architecture run from three weeks back → *Architecture drift from this baseline*. A pinned check discloses its "selected baseline" in the report and keeps its own history per baseline, so it never masquerades as the regular latest-anchored drift check; if the pinned run has since been pruned, the run refuses before anything is billed.

## Layers, hiding, and trust

Hide modules you don't use (the eye toggle; persisted in `~/.clew/config.json`). User specs overlay built-ins by ID — precedence **built-in < global < project**, no rebuild needed. A per-project spec ships with a cloned repo, so it's treated as untrusted on two axes: the app forces it to read-only tools regardless of what it declares (no spec at any layer can raise the global turn ceiling — there is no such field), **and** it can't pass itself off as a built-in — its provenance is stamped by the loader (never read from the TOML), shown on the module card, recorded on every report it produces, and a spec that replaces a built-in of the same name asks for confirmation before its first run in a session, from every action that can start it (including *Explain a file* and *Review a branch*, which run the `deep-dive` and `change-digest` modules). An id that differs from a built-in's or a sibling's only in case is refused at load.

## Custom module tooling

- ⌘K → *New custom module (yours only)…* / *(shared via this repo)…* scaffolds a commented template and opens it in your editor; it lands in `~/.clew/modules/` (yours only) or a repo's `.clew/modules/` (committed, shared with whoever clones it).
- ⌘K → *Validate custom modules (yours)…* / *(yours + this repo's)…* checks every custom file the way the app will load it and says, per file, why one would be skipped (bad TOML, a prompt naming a param it never declared, an id that collides with another's) and what an author tends to miss (it shadows a module, a repo module's tools are clamped).
- A card's menu offers *Edit module…*: a custom module opens in your editor; a built-in is first copied to `~/.clew/modules/` so the copy is yours to change.
- A card's menu offers *Dry run…*: the app assembles exactly what the run would send — HEAD, your inputs, every feed with its size, the full prompt — and stops before the agent. The way to check a custom module without spending anything.
- ⌘K → *Reload modules* picks up new or edited files under `~/.clew/modules/` without a restart; a repo's `.clew/modules/` is re-read on every refresh.

## Writing your own module

Drop a TOML file in `~/.clew/modules/` (global) or a repo's `.clew/modules/` (per-project):

```toml
id = "my-module"
name = "My module"
description = "One line for the module card."
kind = "markdown"          # markdown | mermaid | json
category = "Practices"     # sidebar group; free-form, empty → "Other"
weight = 10                # order within the group (ascending; 0 = last)
enabled = true
# feeds = ["churn"]        # churn | authorship | gitlog | diff | prior:<id> | sinceprior:<id>
#                         # the diff feed reads params named `from` and `to`,
#                         # so declaring it without both is rejected at load
#                         # (an undeclared `from` would silently mean an
#                         # empty commit range, not an error)

prompt = '''
Do the thing for {{.ProjectName}} at {{.HeadSHA}}.
Feeds appear as {{.Feeds.churn}} (':' and '-' become '_').
Params appear as {{.Params.topic}}.
A ref param's human label (tag/branch/HEAD as given) is {{.Refs.topic}}, for display —
{{.Params.topic}} is the resolved SHA that feeds use.
'''

# All top-level keys must appear BEFORE any [[params]] / [[reports]] tables.
# [[params]]
# name = "topic"
# type = "string"          # string | ref | select
# required = true
```

**Ref values.** A `ref` param takes anything `git rev-parse` accepts — a branch, tag, SHA, `HEAD`, `HEAD~3` — plus two Ariadne sentinels (the params form lists them beside the inputs):

| Sentinel | Resolves to |
| --- | --- |
| `@last-report` | the commit your newest stored report was generated at — the repo's first commit if none exist yet |
| `@worktree` | your uncommitted changes (staged + unstaged, untracked listed by path) — meaningful only as the *To* side of a diff |

**Output protocol** (enforced, retried once on failure): each report wrapped in `===REPORT id=<id>=== … ===END===`; single-report modules may skip the markers; mermaid/json bodies must be raw. A spec may declare at most 16 reports.

**Citations.** The system prompt asks the agent to cite locations as `path:line` or `path:start-end`, repo-relative. Those are the citations the app verifies against the repository and opens in the source viewer; a path needs a file extension or has to be one of the well-known extension-less files (`Makefile`, `Dockerfile`, `CODEOWNERS`, and a few others) to be recognised.
