// Package config owns the ~/.clew directory layout and app settings.
package config

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clew/internal/atomicfile"
)

// Config holds user-tunable settings stored at ~/.clew/config.json.
type Config struct {
	// DefaultAgent selects the CLI agent adapter, e.g. "claude-code".
	DefaultAgent string `json:"default_agent"`
	// MaxConcurrentRuns caps simultaneous agent processes.
	MaxConcurrentRuns int `json:"max_concurrent_runs"`
	// MaxRunMinutes is the wall-clock ceiling for a single module run or
	// Q&A (a stuck agent turn otherwise parks a slot and burns cost until
	// canceled by hand). 0 or negative means no timeout.
	MaxRunMinutes int `json:"max_run_minutes"`
	// MaxRunsPerModule caps stored runs per report identity — (project, module,
	// subject): on save, the oldest runs beyond this are pruned. Subject is part
	// of the key so a subject-scoped module (deep-dive) keeps this many runs PER
	// TOPIC; dives on other files never evict yours.
	//
	// Note what this does and does not bound: it caps how many *versions* of a
	// report are kept, not how many reports exist. The fixed modules give a
	// ceiling (modules × this), but a subject-scoped module adds an identity per
	// distinct subject, and subjects are user-chosen (a file path per dive), so
	// the report count grows with use rather than being capped. That is
	// deliberate — each of those is a document the user explicitly asked for, and
	// silently deleting one to honour a cap is the failure this key avoids.
	// 0 or negative disables pruning entirely.
	MaxRunsPerModule int `json:"max_runs_per_module"`
	// MaxSpendUSDPerSession caps what the app will spend on agent runs in one
	// process lifetime: past it, a new run or Q&A is refused at enqueue with a
	// message naming this key. Every run and every bulk "generate all" is real
	// money — a runaway loop, a misjudged bulk action, or a repeatedly failing
	// module that retries has nothing else to stop it, and the session-cost
	// readout only reports the damage after the fact.
	//
	// 0 or negative disables the cap. Two limits are inherent: spend is checked
	// between invocations, so the ceiling can be overshot by at most one run's
	// cost rather than a run being killed mid-flight; and it can only bound an
	// agent that reports money at all (Codex reports tokens only —
	// see agent.Result), for which max_run_minutes and max_concurrent_runs
	// remain the operative limits.
	MaxSpendUSDPerSession float64 `json:"max_spend_usd_per_session"`
	// MaxSpendUSDPerMonth caps agent spend across process lifetimes: it is
	// enforced against the persistent ledger's current-month total
	// (spend.jsonl, run.Engine.LedgerTotals), so a crash or relaunch does not
	// hand out a fresh allowance the way the session cap does. Same
	// semantics otherwise — refused at enqueue, message names this key,
	// overshoot bounded by the runs already executing, money-reporting agents
	// only. 0 or negative disables it (the default: the session cap is the one
	// that stops a runaway loop; this one is a budget the user opts into).
	MaxSpendUSDPerMonth float64 `json:"max_spend_usd_per_month"`
	// NotifyInBackground sends a system notification when a run finishes,
	// fails or parks while the window is not focused. Runs take minutes and a
	// park waits for a click, so this is the other half of the parking design:
	// the app can say "I need you" without being watched. Default on; the
	// frontend decides "not focused" (document.hasFocus), the backend sends.
	NotifyInBackground bool `json:"notify_in_background"`
	// MaxTurnsPerRun is the GLOBAL per-invocation turn budget — every run's
	// ask-point, whichever module and whichever spec layer it came from. 0 or
	// absent means run.DefaultTurnLimit. One number rather than per-module
	// budgets: real turn consumption varies with the repository's size, the
	// model, and the model's effort — none of which a spec can know — and
	// hitting the limit is a PARK (Resume continues the same session), not a
	// loss, so the limit is an interruption cadence the user tunes, not a
	// property of the module.
	MaxTurnsPerRun int `json:"max_turns_per_run,omitempty"`
	// EditorCommand is the command "open in editor" runs, as a template with
	// {file} and {line} placeholders — e.g. `zed {file}:{line}` or
	// `code --goto {file}:{line}`. Empty means auto: VS Code when `code` is on
	// the user's PATH (the login shell's, not only the launchd PATH a packaged
	// app inherits — agent.LookPathUser), otherwise the OS text handler. A bare
	// command here is found the same way. It exists because the auto path can
	// only guess one editor, and guessing wrong drops the user in TextEdit with
	// no way to say otherwise.
	//
	// Split into argv and executed directly — never through a shell — so a
	// repo-relative path from an agent-authored citation cannot smuggle shell
	// metacharacters into it (see editorArgv).
	EditorCommand string `json:"editor_command,omitempty"`
	// ClaudePath pins the claude CLI binary, for when the resolver cannot find it
	// (a launchd-minimal PATH plus a non-standard install location). Empty means
	// auto-detect. A path that is not executable is ignored with a log rather
	// than breaking runs — SaveSettings refuses to store one, so this only
	// happens if the binary moves afterwards.
	ClaudePath string `json:"claude_path,omitempty"`
	// CodexPath is the same pin for the codex CLI (agent.SetCodexPath): empty
	// means auto-detect, and SaveSettings refuses a path that is not executable.
	CodexPath string `json:"codex_path,omitempty"`
	// AgentModels pins the model each adapter is asked to run, keyed by agent
	// id ("claude-code" → `--model`, "codex" → `-m`). Absent or empty means
	// the CLI's own default. Read per invocation (Engine.SetAgentModel), so a
	// save applies to the next run without a restart. The value lands on
	// argv, so SaveSettings refuses one agent.ValidModel rejects.
	AgentModels map[string]string `json:"agent_models,omitempty"`
	// ModuleOverrides forces modules on or off by ID, overlaying the
	// specs' enabled flag. Written by the UI toggle.
	ModuleOverrides map[string]bool `json:"module_overrides,omitempty"`
}

// The session spend cap defaults to OFF (0) — pinned by TestDefaultSpendCapIsOff.
// A default cap (roughly one full sweep of the built-in modules, $0.20–2.60
// each, measured) would be a cap the user never chose, interrupting ordinary use
// in the middle of a bulk generate with a message about a setting they had not
// heard of; Settings → Spend offers both caps, and the activity bar shows the
// running total either way.
func defaults() Config {
	return Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 30,
		MaxRunsPerModule: 25, MaxSpendUSDPerSession: 0, NotifyInBackground: true}
}

// Dir returns ~/.clew, creating the tree on first use. The whole tree is
// user-private (0700): report bodies embed code, and projects.json lists every
// repo path — nothing under ~/.clew needs group/other access.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(home, ".clew")
	for _, d := range []string{root, filepath.Join(root, "reports"), filepath.Join(root, "modules")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
		// MkdirAll leaves an existing dir's mode alone, so chmod unconditionally:
		// a tree with looser modes is tightened rather than left as found.
		if err := os.Chmod(d, 0o700); err != nil {
			return "", err
		}
	}
	return root, nil
}

// maxLogBytes caps the app log before it rotates; one previous file is kept, so
// the log occupies at most ~2× this on disk. Bounds an otherwise-unbounded file.
const maxLogBytes = 5 << 20 // 5 MiB

// OpenLog opens ~/.clew/clew.log for appending. The size check happens HERE, at
// open time — i.e. once per launch: if the existing log is already over
// maxLogBytes it is rotated aside to clew.log.1 first. Nothing rotates mid-run,
// which is fine because the app logs only rare events (a skipped module, a
// recovered panic), not a request stream. A GUI app launched from Finder has
// no attached terminal, so without this the log.Printf diagnostics — a skipped
// malformed module, a set-aside corrupt config, a recovered run panic — would
// vanish. main() tees the standard logger to this file plus stderr, so `wails
// dev` still prints to the terminal. The returned file is kept open for the
// process lifetime (the OS closes it on exit).
func OpenLog() (*os.File, error) {
	root, err := Dir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(root, "clew.log")
	if fi, serr := os.Stat(path); serr == nil && fi.Size() > maxLogBytes {
		// Best-effort: a failed rotate just keeps appending to the current file.
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

// SweepTempFiles removes stale atomicfile temp files (".<name>.tmp-*") left
// anywhere under ~/.clew by a crash between the temp write and the rename in
// atomicfile.WriteFile — nothing else prunes them, so they'd accumulate across
// crashes. Only files older than olderThan are removed, so a temp from a write
// still in progress (this or another process) is never yanked out from under it.
// Best-effort and side-effect-only: every error is ignored; safe to run in a
// background goroutine at startup.
func SweepTempFiles(olderThan time.Duration) {
	root, err := Dir()
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		// atomicfile names temps ".<orig>.tmp-<random>" — a leading dot AND a
		// ".tmp-" infix. Precise enough not to touch clew.log(.1),
		// config.json.invalid, .meta.json sidecars, or report bodies.
		name := d.Name()
		if !strings.HasPrefix(name, ".") || !strings.Contains(name, ".tmp-") {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(path)
		}
		return nil
	})
}

// Load reads config.json, writing defaults on first run.
func Load() (Config, error) {
	root, err := Dir()
	if err != nil {
		return Config{}, err
	}
	b, err := os.ReadFile(filepath.Join(root, "config.json"))
	if os.IsNotExist(err) {
		cfg := defaults()
		return cfg, Save(cfg)
	}
	if err != nil {
		return Config{}, err
	}
	cfg := defaults()
	if err := json.Unmarshal(b, &cfg); err != nil {
		// atomicfile rules out a torn write, so a parse failure means the file
		// was hand-edited. Failing would panic startup (app.go must()), so set
		// the broken file aside for the user and continue on defaults.
		path := filepath.Join(root, "config.json")
		if _, rerr := atomicfile.SetAside(path); rerr != nil {
			// Name BOTH problems: returning only the parse error would panic
			// startup with a message about JSON syntax while the actionable
			// fault — ~/.clew is unwritable — stays invisible.
			return Config{}, fmt.Errorf("config.json is invalid (%v) and could not be moved aside: %w", err, rerr)
		}
		log.Printf("clew: config.json is invalid (%v); moved aside as config.json.invalid (timestamped when one already exists), continuing with defaults", err)
		cfg = defaults()
		return cfg, Save(cfg)
	}
	return cfg, nil
}

// Save writes config.json.
func Save(cfg Config) error {
	root, err := Dir()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(root, "config.json"), append(b, '\n'), 0o600)
}
