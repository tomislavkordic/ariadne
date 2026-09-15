package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"clew/internal/config"
	"clew/internal/module"
	"clew/internal/project"
	"clew/internal/run"
)

// --- modules & runs ---

// ListModules returns the modules available to a project: built-ins, the global
// ~/.clew/modules overlay, and the project's own .clew/modules (project wins by
// ID). An EMPTY projectID yields just the base list — that is the no-project-open
// case, not a failure.
//
// An unknown projectID is an ERROR, and that distinction is the point. Swallowing
// the lookup and serving the base list means silently dropping every module the
// repository supplies — including one that REPLACES a built-in — so the sidebar
// would show the built-in's name, description and (absent) provenance badge for a
// card whose Generate button runs the repo's prompt. That inverts the one
// invariant this surface exists to uphold (docs/invariants/01): overriding is a
// feature, passing for the module you replaced is not. Better a visible failure
// than a list that is quietly wrong about whose prompt is about to run — the
// frontend logs the rejection to the activity panel and leaves the previous list
// alone, the same posture as a failed ListReports.
func (a *App) ListModules(projectID string) ([]*module.Spec, error) {
	dir := ""
	if projectID != "" {
		p, err := a.projects.Get(projectID)
		if err != nil {
			return nil, err
		}
		dir = p.Path
	}
	return a.modules.ListFor(dir), nil
}

// ModulePrompt returns the prompt template a module would run for this
// project, resolved through the same project-aware lookup the engine uses
// (GetFor) — so for a repo-shadowed module the viewer shows the REPO's prompt,
// the one the run would execute, not the built-in it displaced. The prompt is
// deliberately not part of the ModuleSpec JSON (json:"-"): every sidebar
// refresh ships the full module list, and the one surface that needs the
// prompt is a viewer the user opens on purpose.
//
// A failed project lookup is returned, never swallowed: falling back to the base
// list here would display the BUILT-IN prompt for a module the engine would run
// from the repository — the exact opposite of what this viewer is for, and worse
// than showing nothing, because the user opened it specifically to read the
// prompt that is about to run.
func (a *App) ModulePrompt(projectID, moduleID string) (string, error) {
	dir := ""
	if projectID != "" {
		p, err := a.projects.Get(projectID)
		if err != nil {
			return "", err
		}
		dir = p.Path
	}
	spec, err := a.modules.GetFor(dir, moduleID)
	if err != nil {
		return "", err
	}
	return spec.Prompt, nil
}

// moduleTemplate is the starting spec a scaffolded module gets. It carries the
// facts that are otherwise only in the docs — the ordering gotcha that silently
// misparses, the read-only clamp, the available feeds/param types/kinds — as
// comments, because the first thing anyone does with this file is edit it and
// unknown keys are ignored in silence.
const moduleTemplate = `# A custom Ariadne module. Edit freely, then hit Generate on its card.
#
# ORDERING GOTCHA: every top-level key (prompt included) must come BEFORE any
# [[params]] / [[reports]] table. TOML attaches keys to the table above them, so
# a "prompt" written after [[params]] silently becomes part of that param.

id = "%s"                  # unique; letters, digits, . _ - (first character a letter
                           # or digit); also the on-disk report path segment. A
                           # report id may not end in .meta / .qa / .review — those
                           # are the report store's sidecar suffixes.
name = "My module"
description = "What this module answers, in one line — shown on its card."
kind = "markdown"          # markdown | mermaid | json (omitted = markdown)
category = "Custom"        # any name; unknown categories sort after known ones
weight = 1                 # order within the category
enabled = true             # keep it: omitted or false hides the card (it lands
                           # in the sidebar's Hidden section, with no message)

# The turn budget is NOT a spec key: it is the global limit in Settings →
# Runs (a run that hits it parks; Resume continues the same session). Tools
# default to Read, Grep, Glob and are forced to that set for a repo-supplied
# spec whatever this file asks for — leave allowed_tools alone: agents never
# run git or a shell, the feeds below exist for that.
# allowed_tools = ["Read", "Grep", "Glob"]

# Optional git data the ENGINE gathers and injects (agents never run git):
#   churn | authorship | gitlog | diff | prior:<module-id> | sinceprior:<module-id>
# Names are checked when the file loads. A feed's own params are required —
# a "diff" feed needs from/to params below.
# feeds = ["churn"]

# Placeholders the prompt may use. Naming a param or feed the spec does not
# declare fails the run before anything is billed (Validate catches it too):
#   {{.ProjectName}}  {{.ProjectPath}}  {{.HeadSHA}}  {{.Date}}
#   {{.Params.topic}}   a declared param's resolved value (a ref becomes a SHA)
#   {{.Refs.topic}}     a ref param's display label (the branch name)
#   {{.Feeds.churn}}    a declared feed; in the key, : and - become _
#                       (prior:overview is {{.Feeds.prior_overview}})

prompt = '''
Give an experienced developer a two-minute orientation to {{.ProjectName}}:
what it is for, how the code is organised, and where to start reading.

Ground every claim in files you actually read and cite them as file:line —
Ariadne verifies citations against the commit the report was generated at
({{.HeadSHA}}). Replace this text with the question you want answered, and
ask for exactly the structure you want back.
'''

# Params prompt the user before the run. type = string | ref | select (omitted
# = string) — and the loader REJECTS the near-misses rather than degrading
# quietly: a mistyped type (a "ref" that never becomes a SHA), a select with no
# options (an empty dropdown nobody can answer) or a default outside them,
# options on a non-select, and a subject_param / file_param naming a param that
# isn't declared below.
# default prefills the form (for a select it must be one of the options).
# file_param = "path" names a param that takes a repo file: the card then
# offers a file picker for it.
# subject_param scopes the report's identity by that param's value; add
# subject_from = "refs" to key on a ref param's display label (the branch name)
# instead of the resolved SHA, so re-running on one branch versions one history.
# subject_params = ["a", "b"] composes several params into one identity.
# [[params]]
# name = "topic"
# label = "What should it cover?"
# type = "string"
# required = true
# default = ""
# options = ["a", "b"]     # select only, and required for it

# Declare [[reports]] only for a MULTI-output module (each validates by its own
# kind); a single-report module needs none — its id is used.
# [[reports]]
# id = "my-module"
# title = "My module"
# kind = "markdown"
`

// CreateModuleTemplate scaffolds a new custom module and opens it in the
// editor, returning its path. scope is "global" (~/.clew/modules, yours alone)
// or "project" (<repo>/.clew/modules, committed and shared with whoever clones
// the repo — which is also why a project spec is UNTRUSTED and clamped).
//
// It never overwrites: the id/filename gets a numeric suffix until it is free.
// Someone's real module is unrecoverable if clobbered, and a scaffold action is
// exactly the kind of thing that gets clicked twice.
func (a *App) CreateModuleTemplate(projectID, scope string) (string, error) {
	var dir string
	perm := os.FileMode(0o600) // ~/.clew is user-private throughout
	switch scope {
	case "global":
		root, err := config.Dir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(root, "modules")
	case "project":
		p, err := a.projects.Get(projectID)
		if err != nil {
			return "", err
		}
		// The one write into the repo besides publishing, so it takes the same
		// symlink-safe path (clewSubdir): a cloned repo committing
		// `.clew -> ~/.clew` must not redirect the scaffold out of the tree.
		dir, err = clewSubdir(p.Path, "modules", "scaffold a module")
		if err != nil {
			return "", err
		}
		// Committed and read by teammates, so this one follows the repo's
		// conventions rather than ~/.clew's private modes.
		perm = 0o644
	default:
		return "", fmt.Errorf("unknown module scope %q", scope)
	}

	id, path := "my-module", ""
	for i := 1; ; i++ {
		if i > 1 {
			id = fmt.Sprintf("my-module-%d", i)
		}
		path = filepath.Join(dir, id+".toml")
		// Lstat, not Stat: a dangling symlink at this name must count as
		// occupied (Stat would say "not exist" and the write below would
		// follow it), so the loop moves on to the next free name.
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
		if i > 99 { // absurd; refuse rather than spin
			return "", fmt.Errorf("too many scaffolded modules in %s", dir)
		}
	}
	// O_EXCL: fails if anything — including a symlink that appeared since the
	// Lstat — already sits at the path, so the template is never written
	// through a link. Never overwrites, which is also what the loop promises.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(fmt.Sprintf(moduleTemplate, id))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	// Best-effort open: the file exists either way, and the caller reports the
	// path, so a missing editor must not read as a failed creation.
	if err := a.openInEditor(path, 0); err != nil {
		log.Printf("clew: created %s but could not open an editor: %v", path, err)
	}
	return path, nil
}

// ModuleReload is what ReloadModules found: how many modules the base layers
// now hold, and how many of them are the user's own (~/.clew/modules).
type ModuleReload struct {
	Total  int `json:"total"`
	Global int `json:"global"`
}

// ReloadModules re-reads the built-in and global module layers (⌘K → Reload
// modules) so a module created, copied or edited under ~/.clew/modules shows
// up without a relaunch. Per-project modules never needed this (ListModules
// re-globs them). Hide/show overrides survive; a malformed global file is
// skipped and logged as at startup, and Validate custom modules says why.
func (a *App) ReloadModules() (ModuleReload, error) {
	if err := a.modules.Reload(); err != nil {
		return ModuleReload{}, err
	}
	out := ModuleReload{}
	for _, s := range a.modules.List() {
		out.Total++
		if s.Origin == module.OriginGlobal {
			out.Global++
		}
	}
	return out, nil
}

// ModuleEdit is what EditModule did: the file it opened, whether it had to
// create it first, and the layer that file belongs to.
type ModuleEdit struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
	Origin  string `json:"origin"` // "global" | "project"
}

// EditModule opens a module's TOML in the editor — the card menu's "Edit
// module…". A global or project module opens its own file (Spec.Path, which
// the loader stamped). A built-in has no file: it is COPIED, verbatim, to
// ~/.clew/modules/<id>.toml and that copy is opened — a global overlay, so it
// shadows the built-in after ⌘K → Reload modules (ReloadModules) or the next
// launch; the frontend's notice says so. Never overwrites: a copy that
// already exists (written after this launch, so the built-in still resolves)
// is opened as it is. Same private modes as the scaffold (dir 0700, file 0600).
func (a *App) EditModule(projectID, moduleID string) (ModuleEdit, error) {
	dir := ""
	if projectID != "" {
		p, err := a.projects.Get(projectID)
		if err != nil {
			return ModuleEdit{}, err
		}
		dir = p.Path
	}
	spec, err := a.modules.GetFor(dir, moduleID)
	if err != nil {
		return ModuleEdit{}, err
	}
	out := ModuleEdit{Origin: string(spec.Origin)}
	switch spec.Origin {
	case module.OriginGlobal, module.OriginProject:
		if spec.Path == "" {
			return ModuleEdit{}, fmt.Errorf("module %s has no source file recorded", moduleID)
		}
		out.Path = spec.Path
	default:
		src, ok := module.BuiltinTOML(spec.ID)
		if !ok {
			return ModuleEdit{}, fmt.Errorf("module %s is built in but its source could not be read", moduleID)
		}
		root, err := config.Dir()
		if err != nil {
			return ModuleEdit{}, err
		}
		mdir := filepath.Join(root, "modules")
		if err := os.MkdirAll(mdir, 0o700); err != nil {
			return ModuleEdit{}, err
		}
		out.Origin = string(module.OriginGlobal)
		out.Path = filepath.Join(mdir, spec.ID+".toml")
		// O_EXCL: created only if nothing is there — a copy written earlier this
		// session (or a symlink) is left alone and opened.
		f, err := os.OpenFile(out.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		switch {
		case err == nil:
			_, werr := f.Write(src)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return ModuleEdit{}, werr
			}
			out.Created = true
		case os.IsExist(err):
			// keep and open the existing copy
		default:
			return ModuleEdit{}, err
		}
	}
	// Best-effort open, like the scaffold: the file exists (or already did),
	// and the caller reports the path, so a missing editor is a log line.
	if err := a.openInEditor(out.Path, 0); err != nil {
		log.Printf("clew: could not open %s in an editor: %v", out.Path, err)
	}
	return out, nil
}

// OpenModuleFile opens one of the files the Custom modules dialog listed —
// the "Open" on a row, which is how an author reaches a file that does not
// even parse (Edit module… resolves by module id, and a broken file has none).
// The path comes from the webview, so it is accepted ONLY if the checker
// lists it for this project right now (module.CheckedFiles): the same two
// directories, the same containment, nothing else on the machine.
func (a *App) OpenModuleFile(projectID, path string) error {
	dir := ""
	if projectID != "" {
		p, err := a.projects.Get(projectID)
		if err != nil {
			return err
		}
		dir = p.Path
	}
	if !a.modules.CheckedFiles(dir)[path] {
		return fmt.Errorf("%s is not a custom module file of this project", path)
	}
	return a.openInEditor(path, 0)
}

// ValidateModules checks every custom module file visible to a project — the
// ~/.clew/modules overlay always, plus <repo>/.clew/modules when a project is
// open — and returns one verdict per file (module.Check). It exists because the
// loader's honest response to a malformed custom spec is to skip it and log,
// which leaves its author with no card and no error; this is where they find
// out why. An empty projectID validates the global layer alone; an unknown one
// is an error, for the same reason ListModules refuses to guess.
func (a *App) ValidateModules(projectID string) ([]module.Check, error) {
	dir := ""
	if projectID != "" {
		p, err := a.projects.Get(projectID)
		if err != nil {
			return nil, err
		}
		dir = p.Path
	}
	return a.modules.CheckCustom(dir), nil
}

// SetModuleEnabled flips a module on or off and persists the override
// to config.json so it survives restarts.
//
// Memory first, disk second, and deliberately not rolled back if the write fails:
// `enabled` is a visibility preference, so the honest failure is "the toggle
// worked, it just won't survive a restart" (returned as an error for the UI to
// surface) rather than refusing a harmless UI action because ~/.clew is briefly
// unwritable. Nothing downstream depends on the two agreeing — the engine
// deliberately does not enforce `enabled` at all.
//
// The id is not checked against the registry: overrides apply across every layer
// and a PROJECT module's id is unknown to the base registry, while this method
// takes no project. It IS checked against the loader's id rule (validOverrideID):
// an id no spec at any layer can ever carry would only ever be a phantom entry,
// and config.json's module_overrides map has no other bound — every accepted
// id is persisted for the life of the file, so admitting arbitrary strings from
// the webview lets it grow without limit. The callers are the sidebar's own
// toggles, which only ever pass ids they render.
func (a *App) SetModuleEnabled(id string, enabled bool) error {
	if !validOverrideID(id) {
		return fmt.Errorf("invalid module id %q", id)
	}
	a.modules.SetEnabled(id, enabled)
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if a.cfg.ModuleOverrides == nil {
		a.cfg.ModuleOverrides = map[string]bool{}
	}
	a.cfg.ModuleOverrides[id] = enabled
	return config.Save(a.cfg)
}

// validOverrideID mirrors the loader's validID (internal/module/registry.go):
// the same charset (idRe), the same 64-byte ceiling, no trailing dot, no
// Windows device stem, never "..". The loader's rule is unexported and this
// package must not widen module's API for a preference check, so the rule is
// restated here; TestValidOverrideIDAgreesWithTheLoader pins the two to one
// table of ids through the loader's own parse, so a change to either side
// fails a test rather than opening a gap. An override for an id the loader
// would never load is a phantom entry, and SetModuleEnabled refuses it.
func validOverrideID(id string) bool {
	if id == ".." || len(id) > 64 || !overrideIDRe.MatchString(id) || strings.HasSuffix(id, ".") {
		return false
	}
	stem, _, _ := strings.Cut(id, ".")
	return !overrideDeviceStems[strings.ToLower(stem)]
}

var overrideIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

var overrideDeviceStems = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com0": true, "com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt0": true, "lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func (a *App) RunModule(projectID, moduleID string, params map[string]string) (string, error) {
	return a.engine.Enqueue(projectID, moduleID, params)
}

// dryRunTimeout bounds a dry run's git work. Generous next to the feeds' own
// per-call timeouts, tight next to max_run_minutes: nothing here is billed,
// but a preview that hangs a bound-method thread for an hour is not a preview.
const dryRunTimeout = 2 * time.Minute

// DryRunModule assembles exactly what a run of the module would send — HEAD,
// the resolved params, every feed and its size, the rendered prompt — and
// stops before the agent. It costs git work only: no agent, no money, no
// report, no queue slot. `params` takes the same reserved options a run does
// (`baseline`, `agent`).
func (a *App) DryRunModule(projectID, moduleID string, params map[string]string) (run.DryRun, error) {
	ctx, cancel := context.WithTimeout(a.appCtx(), dryRunTimeout)
	defer cancel()
	return a.engine.DryRun(ctx, projectID, moduleID, params)
}

// RunHistory lists recorded runs, newest first — every run that reached a
// terminal event, failures included, which is what the reports list cannot
// show. "" lists every project's; limit ≤ 0 means the engine's ceiling.
func (a *App) RunHistory(projectID string, limit int) run.RunHistory {
	return a.engine.RunHistory(projectID, limit)
}

// ResumeRun wakes a run parked at the turn ceiling (see run:paused). Manual on
// purpose — nothing in this app runs, or re-runs, without a click.
func (a *App) ResumeRun(runID string) error {
	return a.engine.ResumeRun(runID)
}

// ParkedRuns lets a frontend mounting mid-park sync its chips, the same job
// QueueState does for the queue-wide usage-limit pause.
func (a *App) ParkedRuns() []run.Status {
	return a.engine.Parked()
}

// SpendStatus is what this session has spent on agent runs plus the ceiling it is
// measured against — the two numbers the activity panel shows together.
//
// It is read from the engine rather than accumulated in the UI because the
// engine's total is the one the cap enforces: recordUsage records EVERY billed
// attempt, including the retry, a run that failed after billing, and every Q&A
// turn. Summing only successfully-saved reports' cost shares in the UI drifts
// steadily below the number that eventually refuses a run — the readout a user
// paces themselves by would disagree with the limit that stops them, and always
// in the reassuring direction. One source of truth instead.
//
// The same reasoning carries the TOKEN totals, which is why they ride on this
// struct rather than being summed from stored reports in the UI: stored reports
// only cover attempts that produced an artifact AND survived retention, so that
// sum drifts below what the session actually consumed. Tokens are reported even
// when CostUSD is 0 — an agent that reports tokens but not money (Codex)
// then shows what it used instead of an empty panel.
//
// Input is split from cached input because cached is work that was SKIPPED; the
// UI adds them for its headline figure and names the split in the tooltip.
//
// CapUSD is 0 when no ceiling is configured, matching config's "0 disables it".
type SpendStatus struct {
	SpentUSD float64 `json:"spent_usd"`
	CapUSD   float64 `json:"cap_usd"`
	// MonthCapUSD is the calendar-month ceiling (Engine.MonthSpendCap — the
	// enforced value, like CapUSD), checked against LedgerMonthUSD below.
	MonthCapUSD  float64 `json:"month_cap_usd"`
	TokensIn     int64   `json:"tokens_in"`
	TokensOut    int64   `json:"tokens_out"`
	TokensCached int64   `json:"tokens_cached"`
	// The persistent ledger (spend.jsonl): money since the earliest surviving
	// entry, and the current calendar month. 0/empty means "nothing recorded";
	// LedgerSince is part of the all-time claim — rotation drops history past
	// two files, so "all-time" is honest only as "since this date".
	LedgerAllUSD   float64 `json:"ledger_all_usd,omitempty"`
	LedgerMonthUSD float64 `json:"ledger_month_usd,omitempty"`
	LedgerSince    string  `json:"ledger_since,omitempty"` // YYYY-MM-DD
}

// UsageReport is the persistent spend ledger aggregated for the Usage dialog —
// by month, module, project, attempt kind and model — with project ids resolved
// to names where the registry still knows them (a removed project keeps its id,
// so its spend is not orphaned into an anonymous row). Read from disk per call:
// this runs when someone opens a dialog, not on the enqueue path.
func (a *App) UsageReport() run.UsageReport {
	r := a.engine.SpendReport()
	for i := range r.Projects {
		if p, err := a.projects.Get(r.Projects[i].Key); err == nil {
			r.Projects[i].Label = p.Name
		}
	}
	return r
}

// ClearSpendLedger deletes the persistent usage history (spend.jsonl and its
// rotated predecessor) and zeroes the month total the monthly cap reads. The
// frontend gates it behind a confirmation that names what is lost; the session
// total is separate (the activity bar's Reset).
func (a *App) ClearSpendLedger() error { return a.engine.ClearSpendLedger() }

// SessionSpend reports what this process has consumed — money against the
// configured ceiling (config.json max_spend_usd_per_session), plus tokens.
func (a *App) SessionSpend() SpendStatus {
	// The ENGINE's ceiling, not a.cfg's. Both are live (SaveSettings applies a
	// new cap through SetSpendCap), but the engine's is the one checkSpend reads
	// to refuse a run — and if the two ever diverge, the number the user paces
	// against has to be the one that actually stops them. Same reason the totals
	// beside it come from here instead of being tallied in the UI.
	in, out, cached := a.engine.SessionTokens()
	all, month, since := a.engine.LedgerTotals()
	st := SpendStatus{
		SpentUSD: a.engine.SpentUSD(), CapUSD: a.engine.SpendCap(),
		MonthCapUSD: a.engine.MonthSpendCap(),
		TokensIn:    in, TokensOut: out, TokensCached: cached,
		LedgerAllUSD: all, LedgerMonthUSD: month,
	}
	if !since.IsZero() {
		st.LedgerSince = since.Format("2006-01-02")
	}
	return st
}

// ResetSessionSpend clears the running total the cap is measured against, so a
// session that has hit the ceiling can continue without relaunching the app —
// which would also throw away every in-flight run and the activity log just to
// record a decision about money. Returns the figures afterwards so the caller
// shows what is now enforced rather than assuming.
func (a *App) ResetSessionSpend() SpendStatus {
	a.engine.ResetSpend()
	return a.SessionSpend()
}

// QueueState reports whether the run queue is paused on a provider usage
// limit, so a frontend mounting mid-pause can sync instead of waiting for the
// next queue:* event.
func (a *App) QueueState() run.QueueState {
	return a.engine.QueueState()
}

// ResumeQueue releases a usage-limit pause. Resuming is a click on purpose —
// nothing in this app runs, or re-runs, without one.
func (a *App) ResumeQueue() {
	a.engine.Resume()
}

// ReviewRange is what a branch review would cover: the commit the digest
// starts from (the merge-base, or the base itself for unrelated histories) and
// how many commits the branch adds over it. The dialog shows it live as the
// pickers change, and ReviewBranch refuses a zero.
type ReviewRange struct {
	From  string `json:"from"`
	Count int    `json:"count"`
}

// ReviewRange computes the range a review of `branch` over `base` would digest.
func (a *App) ReviewRange(projectID, branch, base string) (ReviewRange, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return ReviewRange{}, err
	}
	return a.reviewRange(p.Path, branch, base)
}

func (a *App) reviewRange(repoPath, branch, base string) (ReviewRange, error) {
	from := reviewFrom(a.appCtx(), repoPath, branch, base)
	n, err := project.CountRange(a.appCtx(), repoPath, from, branch)
	if err != nil {
		return ReviewRange{}, err
	}
	return ReviewRange{From: from, Count: n}, nil
}

// ReviewBranch runs the change-digest module (reviewer audience) on the changes
// `branch` adds over `base` — from their merge-base to the branch tip, the same
// range a pull request shows. Returns a run ID; results stream via run:* events
// like any module run. Falls back to a plain base..branch range if the two have
// no common ancestor. An EMPTY range (the branch is merged, or behind the base)
// is refused before anything is enqueued — the sibling ReviewWorktree refuses a
// clean tree for the same reason: a paid run to describe no changes.
func (a *App) ReviewBranch(projectID, branch, base string) (string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	rg, err := a.reviewRange(p.Path, branch, base)
	if err != nil {
		return "", err
	}
	if rg.Count == 0 {
		return "", fmt.Errorf("%s adds no commits over %s — nothing to review", branch, base)
	}
	return a.engine.Enqueue(projectID, "change-digest", map[string]string{
		"from": rg.From, "to": branch, "audience": "reviewer",
	})
}

// ReviewWorktree digests the UNCOMMITTED changes — `change-digest` from HEAD to
// the working-tree sentinel. Same module, same feed: only the range differs
// (see project.WorktreeRef), which is why this needs no new module.
//
// The one report it produces is the one that SHOULD carry the dirty stamp: the
// agent read work in progress, and Meta.Dirty says so for as long as it is
// stored.
// It refuses a CLEAN tree before enqueueing. Checked here rather than gated in
// the UI on purpose: a dirty flag on Staleness would either go stale (that memo
// is keyed on HEAD, and dirtiness changes without HEAD moving) or put a git
// subprocess on the debounced-refresh path, where a cache hit costs zero today.
// Here the check runs exactly when the user asks and the refusal is free — no
// agent invocation, so nothing is billed to be told nothing changed.
func (a *App) ReviewWorktree(projectID string) (string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	dirty, derr := project.Dirty(a.appCtx(), p.Path)
	if derr != nil {
		return "", derr
	}
	if !dirty {
		return "", fmt.Errorf("no uncommitted changes to review — the working tree is clean")
	}
	return a.engine.Enqueue(projectID, "change-digest", map[string]string{
		"from": "HEAD", "to": project.WorktreeRef, "audience": "reviewer",
	})
}

// reviewFrom is the low end of a branch review's range: the merge-base of base
// and branch, so the digest covers only what the branch ADDS — the same range a
// pull request shows. Using base itself would fold in every commit base has that
// branch lacks, which on any long-lived base is most of the diff and reads as
// changes the branch made.
//
// Extracted so that invariant is pinned by a test (TestReviewFromUsesMergeBase).
// Inline in ReviewBranch the only coverage is of project.MergeBase itself, so
// dropping the merge-base step leaves every test green while silently widening
// every branch review.
//
// Falls back to base when the two have no common ancestor (unrelated histories),
// which is the best available range rather than an error.
func reviewFrom(ctx context.Context, repoPath, branch, base string) string {
	mb, err := project.MergeBase(ctx, repoPath, base, branch)
	if err == nil && mb != "" {
		return mb
	}
	// Only git's own refusal (unrelated histories) is the silent fallback. An
	// infrastructure failure — a timeout on a wedged repo — widens a PAID review
	// to the base's whole range, so it is at least said in the log.
	if err != nil && !project.IsGitRefusal(err) {
		log.Printf("clew: merge-base of %s and %s failed (%v); reviewing the whole %s..%s range instead", base, branch, err, base, branch)
	}
	return base
}

// ListRepoFiles returns every tracked file in the project's working tree
// (repo-relative) — the picker for "Explain a file".
func (a *App) ListRepoFiles(projectID string) ([]string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	return project.ListFiles(a.appCtx(), p.Path)
}

// ExplainFile runs a file-scoped deep dive: it reuses the deep-dive module
// (no new module needed) with the path phrased as the topic, so the agent
// traces one file's role, key types, edges, and where to change it.
func (a *App) ExplainFile(projectID, path string) (string, error) {
	if _, err := a.projects.Get(projectID); err != nil {
		return "", err
	}
	// The bare path is the deep-dive topic — it becomes the report's subject
	// ("Deep dive: <path>"); the module's prompt structure supplies the framing.
	return a.engine.Enqueue(projectID, "deep-dive", map[string]string{"topic": path})
}
