# Contributing to Ariadne

> **License note.** This project is currently proprietary (all rights reserved — see [`LICENSE`](LICENSE)). Until an open-source license is chosen, contributions are by invitation of the copyright holder. This guide documents the workflow for those working on the code.

Ariadne is a desktop app (macOS and Linux hand-verified; Windows cross-compiles and vets under GOOS=windows but has not been run): a Go + [Wails v2](https://wails.io) backend with a React/TypeScript frontend under `frontend/`. Deep architecture and invariants live in [`CLAUDE.md`](CLAUDE.md) — read it before non-trivial changes; each do-not-break invariant's full rationale (the failure mode it prevents, measurements, rejected alternatives) lives under [`docs/invariants/`](docs/invariants/README.md), and the CLAUDE.md bullet and its invariant file are updated **in the same change**. This file is just how to build, test, and stay consistent.

## Prerequisites

macOS, Linux, or Windows · Go 1.25+ (go.mod's `toolchain` directive auto-fetches the pinned patch release on first build — needs network once; air-gapped: install that Go version, or ≥ it with `GOTOOLCHAIN=local`) · Node 20.19+ (Vite 8's floor) · the [Wails v2 CLI](https://wails.io/docs/gettingstarted/installation) · git · an installed agent CLI — Claude Code (`claude`) or Codex (`codex`), found on your `PATH` or at their usual install locations. Building on Linux needs the WebKitGTK stack (`libgtk-3-dev libwebkit2gtk-4.1-dev`); `make build` and `make dev` detect which webkit2gtk the distro ships.

## Setup

```bash
make deps         # install frontend dependencies (Go modules fetch on first build)
make dev          # run with hot reload (wraps `wails dev`)
```

The `frontend/wailsjs` bindings are committed and generated from the bound Go methods. After adding or changing a bound method on the `App` struct, regenerate them with `wails generate module` (`make check` neither regenerates nor checks them, and a stale binding compiles and fails at runtime — regenerate before committing).

## Make targets

The `Makefile` is the task entry point — `make` (or `make help`) lists every target by section:

| Command | What it does |
| --- | --- |
| `make dev` | run with hot reload (`wails dev`) |
| `make build` | production build → `build/bin/Ariadne.app` (`Ariadne` on Linux, `Ariadne.exe` on Windows) |
| `make run` | build, then open the packaged app |
| `make check` | **pre-commit gate**: `gofmt` · frontend build (tsc+vite) · `go vet` · `staticcheck` (when installed) · `go test -race ./ ./internal/...` · vitest · eslint |
| `make staticcheck` | `staticcheck -checks=all,-ST1005` (skips with a notice when not installed) |
| `make test` · `make web` · `make webtest` · `make lint` | the Go tests, frontend build, frontend tests, and eslint individually |
| `make vet` | `go vet` over the Go packages (builds the frontend first if `frontend/dist` is missing) |
| `make fmt` · `make fmt-check` | gofmt in place · fail if any Go file needs gofmt |
| `make smoke-repos` · `make smoke MODULE=<id> [REPO=…] [PARAMS=…]` | clone the standing smoke repositories · run one module's live prompt smoke test against a real repo (paid — see below) |
| `make deps` | install frontend dependencies (`npm install`) |
| `make clean` | remove build artifacts (`build/bin`) |
| `make kill` | free `:34115` if a `wails dev` app was orphaned |

`make check` is the whole gate. It never runs `wails build`, so packaging can break with every test green — run `make build` before a release. A locally built macOS app is ad-hoc signed: fine to run on the machine that built it, not signed for distribution to another Mac (that needs a Developer ID certificate and notarization).

## The gate — run before every commit

```bash
make check
```

This runs the full local gate: `gofmt` check · the frontend build (`tsc` + `vite`) · `go vet` · `staticcheck -checks=all,-ST1005` when the binary is installed (`go install honnef.co/go/tools/cmd/staticcheck@latest`; skipped with a notice otherwise — install it, since it sees doc-comment forms the rest of the gate does not) · `go test -race` (our packages — `./ ./internal/...`, including `package main`; `./...` would also match Go files vendored inside `frontend/node_modules`) · the frontend unit tests (`vitest`; `make webtest` first refuses any `.skip`/`.todo`/`.only`/`.skipIf`/`.runIf` marker in a test file, chained forms included (`describe.skip.each`, `it.concurrent.skip`), and a grep ERROR fails the target rather than passing as "no match" — since vitest exits 0 with skipped tests and only `.only` fails under its `allowOnly` default) · ESLint (`react-hooks`, `--max-warnings 0`) on `frontend/src`, type-aware through `projectService` so `@typescript-eslint/no-floating-promises` is an error: every promise is awaited, `.catch`-handled, or `void`ed with a comment saying why the rejection is impossible. `make check` is the only gate. It never runs `wails build`, so packaging can break with every test green — run `wails build` before a release. Keep the gate green.

**The frontend build comes first because `main.go` embeds `frontend/dist`**, which is gitignored: on a fresh clone nothing that compiles `package main` — `go vet`, `go test`, `go build` — works until the frontend has been built once. `make vet`/`make test` declare it as an order-only prerequisite so they bootstrap themselves; a bare `go` command in a clean checkout will fail on the embed until you run `make web`.

Individual targets exist too — `make test`, `make web`, `make webtest`, `make lint`, `make fmt` / `make fmt-check` — run `make` with no target to list them by section. `test`, `webtest` and `lint` take extra flags through `ARGS` (`make test ARGS='-run TestEngineParksOnFirstExhaustion'` runs one test; `-run` takes an unanchored regexp, so `ARGS="-run 'TestEngineParks*'"` runs every `TestEngineParks*` test). The Makefile is `.NOTPARALLEL` on purpose: `check` orders its steps by sequence (the frontend build must finish before anything compiles `package main`), so `-j` is accepted and ignored rather than allowed to race the embed.

The live prompt smoke test — one module against a real repository with the real agent CLI, paid — has its own section: `make smoke-repos` clones the six standing repositories — toml, zod, ripgrep, httpie, miniflux, express — as FULL clones (the feeds and the `@last-report` fallback read history) into the gitignored `./smoke`, skipping any already present, and `make smoke MODULE=<id> [REPO=./smoke/zod] [PARAMS='k=v,k=v'] [OUT=dir]` runs one: it refuses a missing `MODULE` or a non-repo `REPO`, passes `REPO`/`OUT` as absolute paths (the test reads `CLEW_REPO` verbatim), and defaults `OUT` to `./smoke/_out/<module>`. The raw form underneath is `CLEW_LIVE=1 CLEW_MODULE=… CLEW_REPO=<abs> CLEW_OUT=<abs> go test ./internal/module -run TestLiveSmoke -v -timeout 40m` (see `CLAUDE.md` → Testing for `CLEW_PARAMS` and the `CLEW_PRIOR_*` variables). The frontend tests read `style.css` off disk through the `node:fs` shim in `node-fs.d.ts`, because vitest replaces CSS imports — `?raw` included — with empty modules.

## Conventions

- **gofmt everything.** `make fmt` formats in place; `make fmt-check` fails if anything needs it.
- **No Prettier — please don't add one, and please don't bulk-reformat.** Go gets `gofmt` because it settles style with zero debate and zero dependency. The frontend has no equivalent, and adopting one would mean reformatting ~21k lines of `frontend/src` in a single commit — which on a codebase whose *comments carry the design rationale* would make `git blame` useless for the frontend exactly where the reasoning lives. So: match the style of the code around you, and keep `.editorconfig` (indentation, final newline, trailing whitespace) doing the part that actually causes noisy diffs. ESLint still enforces the rules that can cause bugs rather than arguments (the React Hooks rules, `--max-warnings 0`).
- **Dependencies are a real decision — bias toward zero.** Runtime deps are deliberately minimal (Go: only `BurntSushi/toml` beyond Wails; frontend: `marked`, `mermaid`, `lucide-react`, `dompurify`). Prefer a small in-repo solution over a new runtime dependency. Dev-only tooling (`vitest`, `eslint`) is held to the same scrutiny but is less constrained.
- **Modules are data, not code.** The 33 built-in modules are TOML files in `internal/module/specs/`. Behavior belongs in the spec (a new *capability* — feed, param type, kind), never a special case keyed on a module ID. If you add or remove a built-in, update the count in `internal/module/specs_test.go`, the module table in `README.md`, and `CLAUDE.md` in the same change.
- **Spec edits don't trigger the `wails dev` rebuild.** `specs/*.toml` are `go:embed`ded and the watcher fires only on `.go` writes, so after editing a spec make a real `.go` edit or restart `wails dev`, or the running app keeps the old prompts.
- **Extract pure logic and test it.** Frontend pure helpers (e.g. `reportIdentity`, `dashboardHealth`, `runState`, `linkPolicy`) live in their own modules with `vitest` coverage; `app.tsx` itself has no component tests by design. This matters most when a rule's failure mode can't be reached by any local run: `linkPolicy` guards link clicks whose behavior differs between `wails dev` (http origin) and the packaged app (`wails://` origin), so extracting it into a pure function tested against both bases is the only coverage that case can ever get.
- **A feed needs tests in two places.** A spec parse test can't catch a feed bug, but neither can the engine test alone: put the helper's own limits (row/line/subprocess caps and their truncation notes) in `internal/project/git_test.go` against a throwaway repo, and its wiring into a run in `internal/run/engine_test.go`. Anything gated behind `CLEW_LIVE=1` does not count as coverage — the gate never runs it.
- **Comments explain *why*, and stay true to the code.** A comment or doc that says something the code doesn't do is treated as a bug, not a nitpick.
- **UI prefs go through `prefs.ts`.** `load`/`save` own the `clew.` prefix; don't call `localStorage` directly from a component, or a namespace change (and any pref-clearing logic) will miss it.
- **A paid or tree-mutating action goes through `ConfirmDialog`.** Runs cost money and a checkout moves someone's working tree; a bulk confirmation states the count, that the runs are paid (never a cost estimate — see CLAUDE.md's trade-offs and [13](docs/invariants/13-honest-usage.md)), and how many targets came from the repository.

## The one `wails dev` × git hazard, stated precisely

Git layout is ordinary — `.git` is a real directory at the project root. (This working copy is currently a history-less copy awaiting its first push; the hazard applies once it is a repository.)

**Don't start `wails dev` while a `git add`/`commit`/`fetch`/`gc` is in flight.** Verified against the Wails v2.15 CLI source, not folklore: `initialiseWatcher` calls `fs.GetSubdirectories(cwd)`, which `filepath.Walk`s the whole tree **including `.git/`** and propagates any callback error. So if a transient `.git/objects/xx/tmp_obj_*` vanishes between readdir and lstat while the walk is running, `wails dev` dies at launch with `Unable to create filesystem watcher` (`FATAL: lstat …`). The walk runs **once**, at startup (`cmd/wails/internal/dev/dev.go`) — so the risk window is *starting* `wails dev` concurrently with a git operation, not the session that follows. The walk covers the whole tree, so it includes `./smoke` when `make smoke-repos` has populated it — a git operation inside one of those six repositories at launch trips the same failure.

**Committing *during* a running session is fine.** The watcher's ignore list (`["<cwd>/build/*", ".*", "node_modules"]` + the `.gitignore` lines) filters every dot-path, so `.git`, `.git/objects` and friends are never watched and git writes raise no events. Verified by running the CLI's own `sabhiram/go-gitignore` matcher against those patterns.

**That reuse of `.gitignore` shapes how its lines are written.** The watcher matches each line against ABSOLUTE directory paths, and against those a leading-slash pattern (`/smoke/`) matches nothing — measured with the same matcher — so a large directory ignored only by an anchored line would still have every subdirectory put under fsnotify. Bare names (`node_modules`, `smoke`) and slash-containing paths (`frontend/dist`) both match, so the project's `.gitignore` keeps those entries unanchored and anchors only the entries the watcher already covers by another rule (`/build/bin/`, the dot-directories) or that are single files (`/clew`).

**The ignore list applies only at startup.** `processDirectories` filters the directories that exist when `wails dev` launches; a directory CREATED during the session is added to the watch set by the event loop's `Create` handler, which checks for `node_modules` and nothing else — not `.gitignore`, not dot-paths. Anything then written beneath it is watched: a `.go` file triggers a rebuild (which restarts the app and cancels any in-flight, paid run), and any other write is offered to the asset reloader. So **don't run `make smoke-repos` while `wails dev` is running** — the target refuses when it detects one — and expect the same from anything else that creates a large tree inside the project mid-session. Once the directory exists, the next `wails dev` start ignores it normally.

If a stale app binary is holding `:34115`, run `make kill` and restart. If an unrelated app occupies the port, `wails dev -devserver localhost:<port>` moves the dev server.

The `ariadne` / `clew` name split (folder vs. slug) is intentional; see [`CLAUDE.md`](CLAUDE.md).
