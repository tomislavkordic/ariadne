<p align="center">
  <img src="docs/icon.png" alt="Ariadne" width="120" height="120">
</p>

# Ariadne

**Commit-stamped, AI-authored guides to a codebase — generated in a click, versioned, searchable, and always answerable.**

A desktop app (Go + [Wails v2](https://wails.io) + React) that onboards you onto a codebase fast and keeps you current after that. It shells out to an installed coding-agent CLI ([Claude Code](https://docs.claude.com/en/docs/claude-code) or [Codex](https://developers.openai.com/codex/cli)), runs **modules** (curated, declarative report prompts) read-only against a repository, and stores each result as a plain file stamped with the commit it was generated at. macOS is the primary platform; Linux and Windows are experimental.

<p align="center">
  <img src="docs/screenshot.png" alt="Ariadne's knowledge-health dashboard for a repository: generated-module count, session spend, and a per-module list with Generate buttons, beside the module sidebar" width="900">
</p>

## Quick start

You need **Go 1.25+**, **Node 20.19+**, the [**Wails v2 CLI**](https://wails.io/docs/gettingstarted/installation), **git**, and one **agent CLI** on your `PATH` — Claude Code (`claude`) or Codex (`codex`). On Linux also install the WebKitGTK stack (`libgtk-3-dev libwebkit2gtk-4.1-dev`).

```bash
git clone https://github.com/tomislavkordic/ariadne.git && cd ariadne
make deps      # frontend dependencies (Go modules fetch on the first build)
make dev       # run with hot reload
```

To build and run the packaged app instead:

```bash
make build     # → build/bin/Ariadne.app  (Ariadne on Linux, Ariadne.exe on Windows)
make run       # build, then launch it
```

First launch: add a repository from the header's project picker (⌘⇧O), then take the **guided first run** — one click generates the *Start here* reports. Every run calls your agent CLI and is paid through it; nothing runs on its own. `make` alone lists every target; [CONTRIBUTING.md](CONTRIBUTING.md) has the development gate.

## Why

Using an LLM to understand a codebase usually means a loop of copy-pasting prompts, saving results somewhere, and later hunting for that result in a dead chat session. Ariadne removes the manual steps:

| Instead of… | You… |
| --- | --- |
| pasting a prompt into a fresh chat | click **Generate** on a module |
| saving and naming the result by hand | get it **auto-saved, versioned, and stamped** with the commit it saw |
| scrolling old chats to find an answer | **browse and search** a durable library |
| re-pasting reports to ask a follow-up | **ask** with the right context already assembled |

The intelligence is the agent's; Ariadne is the persistent, code-aware layer around it — so its value (ergonomics, provenance, retrieval, context assembly) is agent-agnostic and durable.

**Missing docs** are generated from the code, with provenance: the agent runs read-only and may claim only what it read, every claim carries a `file:line` citation that Ariadne verifies, every report records the commit it describes, and a report can be marked reviewed, published into the repo, or exported as a handbook. **Stale docs** are made visible, then closed with a delta: every report shows how many commits it is behind, **What changed?** digests the gap from the git diff, drift modules compare the code against the last stored report, and `docs-audit` checks the human-written docs claim by claim. Nothing runs on its own and every run is disclosed.

## What it does

- **Generate** — 33 built-in modules: overview, code tour, run/debug/test guide, C4 diagrams, API surface, data model, dependencies, security map, test gaps, release notes, and more. Runs park at their turn budget and resume where they stopped; the queue pauses on a usage limit instead of failing.
- **Stay current** — a banner states how far each report is behind HEAD, a dashboard triages every module, and drift modules date what changed against a stored baseline.
- **Read with trust** — every `file:line` is verified and opens a source view at the commit it belongs to; a reverse index shows everything your reports say about a file.
- **Ask** — read-only Q&A grounded in one report or the whole knowledge base, with threads that survive a relaunch.
- **Share** — mark reports reviewed, publish them into the repo for teammates, export a handbook as HTML or PDF.
- **Stay in control** — dry-run any module for free, cap spend per session and per month, pick the agent and model per run, and see every run that ever ended in the run history.
- **Extend** — modules are TOML; write, validate and edit your own from inside the app, or ship them with a repo.

The full list is in [docs/features.md](docs/features.md).

## How it works

```
project + module ──► engine
                      │ 1. resolve params (defaults, @last-report, git refs → SHAs)
                      │ 2. compute feeds (churn / authorship / gitlog / diff / prior reports)
                      │    — agents run READ-ONLY, so Go runs git and injects
                      │      the results into the prompt (never hands the agent git)
                      │ 3. render prompt (text/template) + system prompt + protocol
                      ▼
                 agent CLI (claude -p stream-json / codex exec --json) ──► live events ──► activity feed
                      │
                      ▼
                 parse ===REPORT id=x=== markers ──► validate (json / mermaid)
                      │            └── on failure: retry ONCE with the error
                      │                appended; out of turns → PARK, Resume
                      │                continues the same session
                      ▼
                 ~/.clew/reports/<project>/<module>/<sha7>-<runid>-<id>.{md,mmd,json}
```

## Learn more

| Document | Contents |
| --- | --- |
| [docs/features.md](docs/features.md) | the full feature list, platform and agent status, notes on the adapter and on trust |
| [docs/modules.md](docs/modules.md) | the 33 built-in modules, drift baselines, module layers, writing your own module |
| [docs/storage.md](docs/storage.md) | the `~/.clew/` layout and every setting in `config.json` |
| [CONTRIBUTING.md](CONTRIBUTING.md) | prerequisites, make targets, the pre-commit gate, conventions |
| [CLAUDE.md](CLAUDE.md) and [docs/invariants/](docs/invariants/README.md) | the architecture invariants for maintainers |

## Roadmap

- More agent adapters behind `internal/agent.Agent` (Gemini CLI, …); Codex is the experimental second adapter.
- Windows runtime verification (the code cross-compiles; no Windows build has been run) and broader Linux coverage — both are marked experimental until then.

## Status & license

**Not yet publicly released** (pre-1.0; the version of record is `wails.json`'s `productVersion`). **Proprietary — all rights reserved** (see [`LICENSE`](LICENSE)); an open-source license may follow before public release.
