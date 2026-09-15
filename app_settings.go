package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"clew/internal/agent"
	"clew/internal/config"
	"clew/internal/execfind"
	"clew/internal/run"
)

// --- settings (config.json, edited from the Settings dialog) ---

// Settings is the editable slice of config.json plus the bounds the UI needs to
// present it honestly. Deliberately NOT config.Config: that struct also carries
// ModuleOverrides, which is owned by the eye toggle rather than this form, and
// round-tripping it through the frontend is how a form save silently reverts
// every hidden/shown module.
//
// The bound fields (Agents, MaxConcurrency) travel with the values for the same
// reason FileView.MaxBytes does: a limit restated in the UI is a claim about a
// number the UI cannot see, and goes quietly false the moment the backend
// changes it.
type Settings struct {
	DefaultAgent          string  `json:"default_agent"`
	MaxConcurrentRuns     int     `json:"max_concurrent_runs"`
	MaxRunMinutes         int     `json:"max_run_minutes"`
	MaxRunsPerModule      int     `json:"max_runs_per_module"`
	MaxSpendUSDPerSession float64 `json:"max_spend_usd_per_session"`
	MaxSpendUSDPerMonth   float64 `json:"max_spend_usd_per_month"`
	MaxTurnsPerRun        int     `json:"max_turns_per_run"`
	NotifyInBackground    bool    `json:"notify_in_background"`

	// Tool paths. Unlike everything above, these are consulted per use rather
	// than captured when the engine is built, so a save applies immediately.
	EditorCommand string `json:"editor_command"`
	ClaudePath    string `json:"claude_path"`
	CodexPath     string `json:"codex_path"`
	// AgentModels: agent id → the model it is asked to run ("" = CLI default).
	// Live like the paths (Engine.SetAgentModel reads it per invocation).
	// Always a non-nil map on the way out, so the form can index it.
	AgentModels map[string]string `json:"agent_models"`

	// Agents lists the agent ids this build can actually run, so the picker
	// offers those instead of a free-text field that can name a nonexistent
	// adapter and fail at enqueue.
	Agents []string `json:"agents"`
	// MaxConcurrency is run.MaxConcurrency — the hard ceiling the engine clamps
	// to regardless of what is saved here.
	MaxConcurrency int `json:"max_concurrency"`
	// MaxTurnLimit is the ceiling SaveSettings clamps MaxTurnsPerRun to, sent
	// for the same reason MaxConcurrency is: the form states the real bound
	// instead of keeping its own copy.
	MaxTurnLimit int `json:"max_turn_limit"`
}

// DetectAgents reports, for every agent this build registers, where its binary
// resolves and what version it claims — the readout under Settings → Agents'
// path fields, which otherwise say "auto-detect" without saying what was
// detected. Same resolvers a run uses, so what it shows is what would run.
func (a *App) DetectAgents() []agent.Detection {
	out := make([]agent.Detection, 0, len(a.agentIDs))
	for _, id := range a.agentIDs {
		out = append(out, agent.Detect(a.appCtx(), id))
	}
	return out
}

// AgentAvailability reports, per registered agent, whether its CLI resolves on
// this machine — the same Available() Enqueue checks before billing anything.
// Resolver-only: DetectAgents also probes each binary's version under a 3s
// ceiling, which is right for the Settings tab and too slow for a picker that
// opens on a click. The Generate with… dialog disables an unavailable agent
// with the reason instead of letting the pick fail after the dialog is gone.
func (a *App) AgentAvailability() map[string]bool {
	out := make(map[string]bool, len(a.agentIDs))
	for _, id := range a.agentIDs {
		out[id] = a.engine != nil && a.engine.AgentAvailable(id)
	}
	return out
}

// maxRunMinutes is the upper clamp for max_run_minutes: a week. Above ~1.5e11
// the minutes-to-Duration multiplication overflows into a NEGATIVE duration,
// which withTimeout reads as "no ceiling" — so an absurd hand-edited value would
// silently remove the one automatic bound on a run. Applied at save and at
// startup (runTimeoutFor), since config.json is hand-editable.
const maxRunMinutes = 7 * 24 * 60

// runTimeoutFor converts the setting to the engine's Duration under the clamp.
func runTimeoutFor(minutes int) time.Duration {
	return time.Duration(clampInt(minutes, 0, maxRunMinutes)) * time.Minute
}

// resolveDefaultAgent returns the agent id the engine should start on: cfgID
// when this build registers it (ok=true), else a registered fallback (ok=false)
// — claude-code, the primary adapter, when present, otherwise the first id in
// sorted order. Called at startup, where config.json arrives unvalidated;
// SaveSettings refuses an unknown id outright instead, since there the user
// is at the keyboard to fix it.
func resolveDefaultAgent(cfgID string, ids []string) (string, bool) {
	if slices.Contains(ids, cfgID) {
		return cfgID, true
	}
	if slices.Contains(ids, "claude-code") {
		return "claude-code", false
	}
	if len(ids) > 0 {
		return ids[0], false
	}
	return cfgID, false
}

// GetSettings returns the current config plus its bounds.
func (a *App) GetSettings() Settings {
	a.cfgMu.Lock()
	cfg := a.cfg
	a.cfgMu.Unlock()

	// A copy of the startup-sorted list, so the frontend cannot reorder ours.
	agents := append([]string(nil), a.agentIDs...)

	return Settings{
		DefaultAgent:          cfg.DefaultAgent,
		MaxConcurrentRuns:     cfg.MaxConcurrentRuns,
		MaxRunMinutes:         cfg.MaxRunMinutes,
		MaxRunsPerModule:      cfg.MaxRunsPerModule,
		MaxSpendUSDPerSession: cfg.MaxSpendUSDPerSession,
		MaxSpendUSDPerMonth:   cfg.MaxSpendUSDPerMonth,
		MaxTurnsPerRun:        effectiveTurnLimit(cfg.MaxTurnsPerRun),
		NotifyInBackground:    cfg.NotifyInBackground,
		EditorCommand:         cfg.EditorCommand,
		ClaudePath:            cfg.ClaudePath,
		CodexPath:             cfg.CodexPath,
		AgentModels:           cloneModels(cfg.AgentModels),
		Agents:                agents,
		MaxConcurrency:        run.MaxConcurrency,
		MaxTurnLimit:          run.MaxTurnLimit,
	}
}

// SaveSettings validates and persists the editable config fields, returning what
// was ACTUALLY stored after clamping — the UI shows that rather than the values
// it submitted, so a clamped number is visible instead of the form quietly
// disagreeing with the file.
//
// Only ONE field waits for a restart: max_concurrent_runs, because the
// semaphore channel is sized when the engine is constructed and cannot be
// resized under in-flight runs. Everything else is read at its point of use
// and applied here live — the two spend caps, the turn limit, the wall-clock
// ceiling, the default agent and the per-agent models (engine setters, read
// per run), retention (read per save), and the tool paths (per call). The frontend's per-field
// SETTINGS_FIELDS.restart flag carries that split to the user; keeping it
// honest per field is the whole reason it is data rather than one blanket
// sentence.
func (a *App) SaveSettings(s Settings) (Settings, error) {
	// End to end, commit and live setters together — see App.saveMu. The
	// Settings form disables Save while one is in flight, so today this is
	// insurance, but the backend should not depend on the frontend for it.
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	if err := validateSettings(s, a.agentIDs); err != nil {
		return Settings{}, err
	}

	a.cfgMu.Lock()
	// Merge into a LOCAL COPY of the live config, persist it, and only then
	// assign it back. Merging (not replacing) keeps ModuleOverrides, which is
	// not part of this form; the copy-then-commit order keeps the contract
	// this function's return documents — "what was ACTUALLY stored" — true on
	// the failure path too: mutating a.cfg first would leave memory showing
	// the new values after a failed disk write, so reopening Settings would
	// display a lowered spend cap the engine is not enforcing and the file
	// does not carry — wrong in the spending direction.
	cfg := a.cfg
	cfg.DefaultAgent = s.DefaultAgent
	cfg.MaxConcurrentRuns = clampInt(s.MaxConcurrentRuns, 1, run.MaxConcurrency)
	cfg.MaxRunMinutes = clampInt(s.MaxRunMinutes, 0, maxRunMinutes)
	cfg.MaxRunsPerModule = maxInt(s.MaxRunsPerModule, 0)
	cfg.MaxSpendUSDPerSession = maxFloat(s.MaxSpendUSDPerSession, 0)
	cfg.MaxSpendUSDPerMonth = maxFloat(s.MaxSpendUSDPerMonth, 0)
	// Live: Notify reads it per call.
	cfg.NotifyInBackground = s.NotifyInBackground
	// Normalized before clamping: an unset (zero) value means the engine
	// default, not "clamp up to 1 turn" — a 1-turn limit would park every run
	// on its first tool call.
	cfg.MaxTurnsPerRun = clampInt(effectiveTurnLimit(s.MaxTurnsPerRun), 1, run.MaxTurnLimit)
	cfg.EditorCommand = strings.TrimSpace(s.EditorCommand)
	cfg.ClaudePath = strings.TrimSpace(s.ClaudePath)
	cfg.CodexPath = strings.TrimSpace(s.CodexPath)
	cfg.AgentModels = normalizeAgentModels(s.AgentModels)
	err := config.Save(cfg)
	if err == nil {
		a.cfg = cfg
	}
	a.cfgMu.Unlock()

	if err != nil {
		return Settings{}, err
	}
	// The agent path is consulted per run rather than captured at construction,
	// so pinning it here makes it live — no restart, unlike the limits above.
	// (OpenPath reads EditorCommand from a.cfg on each call, so that one needs
	// nothing.)
	agent.SetClaudePath(cfg.ClaudePath)
	agent.SetCodexPath(cfg.CodexPath)
	// The spend ceiling is live too: it is only read inside checkSpend, so
	// nothing has to be rebuilt to honour a new one. That is what makes setting
	// it to 0 actually mean "no limit" at the moment it is saved, rather than at
	// the next launch — keep this call and SETTINGS_FIELDS' restart flag for this
	// field in step.
	//
	// Nil only in the app-layer unit tests, which construct an App with just the
	// fields a case needs; startup always builds the engine before any bound
	// method can run.
	if a.engine != nil {
		a.engine.SetSpendCap(cfg.MaxSpendUSDPerSession)
		a.engine.SetMonthSpendCap(cfg.MaxSpendUSDPerMonth)
		a.engine.SetTurnLimit(cfg.MaxTurnsPerRun)
		a.engine.SetRunTimeout(runTimeoutFor(cfg.MaxRunMinutes))
		// Validated against agentIDs above, so these cannot fail; checked anyway
		// so a future divergence surfaces instead of silently keeping the old
		// agent. The file and a.cfg are already committed at this point, so the
		// error travels WITH what was stored — the form must not show an error
		// over empty values while the file holds the new ones.
		if err := a.engine.SetDefaultAgent(cfg.DefaultAgent); err != nil {
			return a.GetSettings(), err
		}
		// Every registered agent, not only the keys present: an agent whose pin
		// was cleared must go back to the CLI default, live.
		for _, id := range a.agentIDs {
			if err := a.engine.SetAgentModel(id, cfg.AgentModels[id]); err != nil {
				return a.GetSettings(), err
			}
		}
	}
	if a.store != nil {
		// Applies to the next save's prune — retention is read per save.
		a.store.SetRetention(cfg.MaxRunsPerModule)
	}
	return a.GetSettings(), nil
}

// validateSettings rejects what clamping cannot honestly repair. A number out of
// range has an obvious intent (clamp it and show the result); an unknown agent
// id does not — silently rewriting it to something else would run a different
// agent than the user asked for, and leaving it would fail every later run at
// enqueue with a far less clear message.
func validateSettings(s Settings, agentIDs []string) error {
	known := false
	for _, id := range agentIDs {
		if id == s.DefaultAgent {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("unknown agent %q — this build has: %v", s.DefaultAgent, agentIDs)
	}
	// A model name is refused here, where it was typed, rather than at the
	// adapter (where the same guard would fail the run). Unknown agent keys are
	// refused too: silently storing one would look accepted and never apply.
	for id, m := range s.AgentModels {
		if !slices.Contains(agentIDs, id) {
			return fmt.Errorf("model set for unknown agent %q — this build has: %v", id, agentIDs)
		}
		if m = strings.TrimSpace(m); m != "" && !agent.ValidModel(m) {
			return fmt.Errorf("model name %q for %s is not a plain model id (letters, digits and . _ : / [ ] -, not starting with a dash)", m, id)
		}
	}
	// Both tool settings are checked HERE rather than at first use: a typo'd
	// path or editor would otherwise surface much later, as a citation click
	// that does nothing or a run that reports the CLI missing — far from the
	// field that caused it.
	if p := strings.TrimSpace(s.ClaudePath); p != "" && !execfind.IsExecutable(p) {
		return fmt.Errorf("agent path %q is not an executable file", p)
	}
	if p := strings.TrimSpace(s.CodexPath); p != "" && !execfind.IsExecutable(p) {
		return fmt.Errorf("codex path %q is not an executable file", p)
	}
	if cmd := strings.TrimSpace(s.EditorCommand); cmd != "" {
		fields := tokenizeCommand(cmd)
		if len(fields) == 0 {
			return fmt.Errorf("editor command is empty")
		}
		bin := fields[0]
		// The COMMAND token must be a program, never a placeholder: editorArgv
		// execs argv directly, so "{file} --goto" would run the cited repository
		// file. Refused where it is typed; editorArgv refuses the same shape
		// again for a hand-edited config.json.
		if strings.Contains(bin, "{file}") || strings.Contains(bin, "{line}") {
			return fmt.Errorf("editor command %q: the first token must be the editor, not a placeholder", bin)
		}
		var err error
		if strings.ContainsRune(bin, filepath.Separator) {
			if !execfind.IsExecutable(bin) {
				err = fmt.Errorf("not an executable file")
			}
		} else if _, ok := agent.LookPathUser(bin); !ok {
			// The user's PATH (login shell + well-known dirs), not only the
			// launchd PATH a packaged app inherits — see openInEditor.
			err = fmt.Errorf("not found on PATH (the login shell's included)")
		}
		if err != nil {
			return fmt.Errorf("editor command %q: %v", bin, err)
		}
	}
	return nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt(v, lo int) int {
	if v < lo {
		return lo
	}
	return v
}

func maxFloat(v, lo float64) float64 {
	if v < lo {
		return lo
	}
	return v
}

// effectiveTurnLimit normalizes the stored value for display. The config key
// is omitempty, so an untouched config reads back 0 — which the engine treats
// as run.DefaultTurnLimit. Showing 0 in the form would offer a value that
// reads as "no turns" and cannot be saved back.
func effectiveTurnLimit(n int) int {
	if n <= 0 {
		return run.DefaultTurnLimit
	}
	return n
}

// RevealConfigDir opens ~/.clew in the OS file manager — where config.json, the report
// store, parked.json and clew.log live. Offered from Settings → Tools so the
// diagnostic surface is discoverable without reading the docs.
func (a *App) RevealConfigDir() error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	return openDir(dir)
}

// OpenLogFile opens ~/.clew/clew.log with the system handler. The log is where
// every silent degradation lands (skipped modules, set-aside corrupt configs,
// checker fallbacks), so "look at the log" must not require knowing the path.
func (a *App) OpenLogFile() error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "clew.log")
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no log file yet at %s", path)
	}
	return openFileDefault(path)
}

// normalizeAgentModels trims each pin and drops empty ones, so the stored map
// holds only real overrides and a cleared field reads as "CLI default" rather
// than as a pin to "".
func normalizeAgentModels(in map[string]string) map[string]string {
	out := map[string]string{}
	for id, m := range in {
		if m = strings.TrimSpace(m); m != "" {
			out[id] = m
		}
	}
	if len(out) == 0 {
		return nil // omitempty: a config with no pins carries no key
	}
	return out
}

// cloneModels copies the stored pins into a fresh, never-nil map for the UI.
func cloneModels(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for id, m := range in {
		out[id] = m
	}
	return out
}
