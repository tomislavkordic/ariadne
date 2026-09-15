# clew (Ariadne) — build & dev tasks. POSIX sh, GNU Make 3.81 compatible.
# `make` lists targets by section. Bare passthrough lines echo their command;
# lines with shell logic use @.

SHELL := /bin/sh
.DEFAULT_GOAL := help

# `check` is sequence-ordered, not dependency-ordered: under -j, vite empties
# frontend/dist while vet/test embed it. See CONTRIBUTING.md.
.NOTPARALLEL:

.PHONY: help dev build run require-wails require-no-dev staticcheck \
        check fmt fmt-check vet test \
        deps web webtest lint \
        smoke-repos smoke \
        clean kill

FRONTEND := frontend
# Per-OS packaged output. $(OS) is Windows_NT under Git Bash, where uname is not "Windows".
UNAME := $(shell uname)
ifeq ($(OS),Windows_NT)
APP := build/bin/Ariadne.exe
else ifeq ($(UNAME),Darwin)
APP := build/bin/Ariadne.app
else
APP := build/bin/Ariadne
endif

# Distros shipping only webkit2gtk-4.1 (Ubuntu 23.10+, Debian 13) need wails'
# webkit2_41 tag on EVERY go invocation — vet/test compile package main too.
# Detected via pkg-config; a machine with none also lands on 4.1, and fails
# loudly at compile either way. The wails CLI overrides GOFLAGS with its own
# -tags, hence the separate $(WAILS_TAGS).
ifeq ($(UNAME),Linux)
ifeq ($(shell pkg-config --exists webkit2gtk-4.0 && echo yes),)
export GOFLAGS += -tags=webkit2_41
WAILS_TAGS := -tags webkit2_41
endif
endif

# main.go embeds frontend/dist, which is gitignored: nothing that compiles
# package main works on a fresh clone until it exists (see vet/test).
DIST := $(FRONTEND)/dist

# Our packages only — `./...` also matches Go files vendored in frontend/node_modules.
GOPKGS := ./ ./internal/...

# Extra flags for the targets whose help text says so.
ARGS ?=

# One awk pass so `##@` section markers survive; colours only on a terminal.
help: ## Show this help message
	@c=; b=; r=; \
	if [ -t 1 ]; then \
		c=$$(printf '\033[36m'); b=$$(printf '\033[1m'); r=$$(printf '\033[0m'); \
	fi; \
	awk -v c="$$c" -v b="$$b" -v r="$$r" 'BEGIN { FS = ":.*## " } \
	     /^[a-zA-Z0-9_-]+:.*## / { printf "  %s%-12s%s %s\n", c, $$1, r, $$2 } \
	     /^##@/ { printf "\n%s%s%s\n", b, substr($$0, 5), r }' $(MAKEFILE_LIST)
	@printf "\n  Pass extra flags with ARGS, e.g. make test ARGS='-run TestEngineParks'\n"
	@printf "  Chain targets to combine them, e.g. make web vet\n\n"

##@ Build & run

# The one tool `make deps` cannot install. Version read from go.mod so it can't
# drift from the go.mod version. No `## ` text, so help hides it.
require-wails:
	@command -v wails >/dev/null 2>&1 || { \
		echo "wails CLI not found on PATH — the one tool 'make deps' does not install."; \
		echo "  go install github.com/wailsapp/wails/v2/cmd/wails@$$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2)"; \
		exit 1; }

dev: require-wails ## Run the app with hot reload (wails dev)
	wails dev $(WAILS_TAGS)

build: require-wails ## Production build -> build/bin (Ariadne.app / Ariadne / Ariadne.exe per OS)
	wails build $(WAILS_TAGS)

run: build ## Build, then launch the packaged app
ifeq ($(UNAME),Darwin)
	open "$(APP)"
else
	"$(APP)"
endif

##@ Gate

# `web` comes first so the frontend is built exactly once and DIST exists
# before anything compiles package main.
check: fmt-check web vet staticcheck test webtest lint ## Pre-commit gate: fmt-check, frontend build, vet, staticcheck (if installed), Go + frontend tests, lint

fmt: ## gofmt the Go sources in place
	gofmt -w *.go internal

fmt-check: ## Fail if any Go file needs gofmt
	@out="$$(gofmt -l *.go internal)"; \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# Order-only (|): package main needs DIST to EXIST, not to be current — a plain
# prerequisite would rebuild the frontend whenever dist's mtime moved.
vet: | $(DIST) ## Run go vet
	go vet $(GOPKGS)

# staticcheck -checks=all,-ST1005 over the Go packages. Skipped with a notice
# when the binary is absent rather than failing, so a machine without it can
# still run `make check`; install it — it sees doc-comment forms the rest of
# the gate does not.
staticcheck: | $(DIST) ## Run staticcheck -checks=all,-ST1005 (skips with a notice if not installed)
	@if command -v staticcheck >/dev/null 2>&1; then \
		staticcheck -checks=all,-ST1005 $(GOPKGS); \
	else \
		echo "staticcheck: not installed locally — skipped (go install honnef.co/go/tools/cmd/staticcheck@latest)"; \
	fi

test: | $(DIST) ## Run the Go test suite, race detector on (usage: make test [ARGS='-run TestX'])
	go test -race $(GOPKGS) $(ARGS)

##@ Frontend

deps: ## Install frontend dependencies
	cd $(FRONTEND) && npm install

web: $(FRONTEND)/node_modules ## Type-check + bundle the frontend (tsc + vite)
	cd $(FRONTEND) && npm run build

webtest: $(FRONTEND)/node_modules ## Run the frontend unit tests (usage: make webtest [ARGS='-t name'])
	@# Refuse skipped tests: vitest exits 0 with .skip/.todo tests (only .only
	@# fails, via allowOnly), so a
	@# skip added to get past a flaky case would ship the hole the Go guard
	@# exists to close. Refuse the markers outright; matches are printed. The
	@# regex takes any chain between the subject and the marker (it.skipIf,
	@# describe.skip.each, it.concurrent.skip, test.only.each) and \b in place
	@# of `(` so a curried form (it.skipIf(cond)(...)) is caught too. grep's
	@# exit codes are told apart: 1 is "no marker" and proceeds; 0 is a match
	@# and fails; 2 is a grep ERROR and fails as well — an error must never
	@# read as a clean tree.
	@grep -rnE '\b(it|test|describe)(\.[a-zA-Z]+)*\.(skip|todo|only|skipIf|runIf)\b' $(FRONTEND)/src --include='*.test.ts'; \
	case $$? in \
		0) echo "vitest: a .skip/.todo/.only/.skipIf/.runIf marker is present — the gate cannot see what it hides"; exit 1 ;; \
		1) ;; \
		*) echo "vitest: grep error while scanning for skip markers"; exit 1 ;; \
	esac
	cd $(FRONTEND) && npm test -- $(ARGS)

lint: $(FRONTEND)/node_modules ## Lint the frontend, React Hooks rules (usage: make lint [ARGS=--fix])
	cd $(FRONTEND) && npm run lint -- $(ARGS)

##@ Smoke test

# One module against a REAL repo with the REAL agent CLI — paid (~$0.20–2.60).
# FULL clones: the feeds and the @last-report fallback read history. In-tree
# and gitignored; `smoke` passes REPO/OUT as absolute paths because the test
# reads them verbatim from internal/module. Details: CLAUDE.md → Testing.
SMOKE_DIR   ?= $(CURDIR)/smoke
SMOKE_REPOS ?= \
	toml=https://github.com/BurntSushi/toml \
	zod=https://github.com/colinhacks/zod \
	ripgrep=https://github.com/BurntSushi/ripgrep \
	httpie=https://github.com/httpie/cli \
	miniflux=https://github.com/miniflux/v2 \
	express=https://github.com/expressjs/express

# PARAMS is REQUIRED for any module declaring params (missingkey=error), and
# @last-report cannot resolve here — pass real refs.
MODULE ?=
REPO   ?= $(SMOKE_DIR)/toml
PARAMS ?=
OUT    ?= $(SMOKE_DIR)/_out/$(MODULE)

# The wails dev watcher applies its ignore list (incl. .gitignore) only to the
# directories present at STARTUP; one created mid-session is watched regardless
# (dev.go's Create handler checks node_modules alone). Cloning six repos — Go
# files included — under a running `wails dev` therefore rebuilds and reloads
# the app on every file written, cancelling any in-flight (paid) run. Refuse
# rather than warn. `d[e]v` so the grep cannot match this recipe's own shell.
# No `## ` text, so help hides it.
require-no-dev:
	@if command -v pgrep >/dev/null 2>&1 && pgrep -f "wails d[e]v" >/dev/null 2>&1; then \
		echo "wails dev is running — its watcher would rebuild the app on every file the clones write (and cancel any running module)."; \
		echo "  Stop it first (Ctrl-C in its terminal), run 'make smoke-repos', then start it again: the existing ./smoke is ignored at startup."; \
		exit 1; fi

smoke-repos: require-no-dev ## Clone the live-smoke-test repos into SMOKE_DIR (default ./smoke, gitignored); existing clones are skipped
	@mkdir -p "$(SMOKE_DIR)"
	@for pair in $(SMOKE_REPOS); do \
		name=$${pair%%=*}; url=$${pair#*=}; \
		if [ -d "$(SMOKE_DIR)/$$name/.git" ]; then \
			echo "  $$name: present ($(SMOKE_DIR)/$$name)"; \
		else \
			echo "  $$name: cloning $$url"; \
			git clone --quiet "$$url" "$(SMOKE_DIR)/$$name" || exit 1; \
		fi; \
	done

smoke: ## Run ONE module's live prompt smoke test — PAID (usage: make smoke MODULE=overview [REPO=./smoke/zod] [PARAMS='from=v1,to=v2'] [OUT=dir])
	@test -n "$(MODULE)" || { \
		echo "usage: make smoke MODULE=<module-id> [REPO=<path>] [PARAMS='k=v,k=v'] [OUT=<dir>]"; \
		echo "  modules: $$(ls internal/module/specs | sed 's/\.toml$$//' | tr '\n' ' ')"; \
		exit 1; }
	@test -d "$(abspath $(REPO))/.git" || { \
		echo "REPO '$(REPO)' is not a git repository — run 'make smoke-repos', or pass REPO=<path>."; \
		exit 1; }
	@mkdir -p "$(OUT)"
	CLEW_LIVE=1 CLEW_MODULE="$(MODULE)" CLEW_REPO="$(abspath $(REPO))" CLEW_OUT="$(abspath $(OUT))" CLEW_PARAMS="$(PARAMS)" \
		go test ./internal/module -run TestLiveSmoke -v -timeout 40m $(ARGS)

##@ Housekeeping

clean: ## Remove build artifacts (build/bin)
	rm -rf build/bin

kill: ## Free :34115 if a wails dev app was orphaned
ifeq ($(OS),Windows_NT)
	-taskkill //F //IM Ariadne.exe
else
	-pkill -f "build/bin/Ariadne"
endif

# Reinstall only when package.json changes.
$(FRONTEND)/node_modules: $(FRONTEND)/package.json
	cd $(FRONTEND) && npm install
	@touch "$@"

# Fresh-clone bootstrap only; `web` is what rebuilds dist deliberately.
$(DIST): $(FRONTEND)/node_modules
	cd $(FRONTEND) && npm run build
