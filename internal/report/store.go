// Package report persists generated reports under
// ~/.clew/reports/<project>/<module>/ as plain files with JSON
// sidecar metadata, keyed by the commit SHA they were generated at.
// Plain files on purpose: cat them, grep them, point an editor at them.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"clew/internal/atomicfile"
	"clew/internal/config"
	"clew/internal/module"
	"clew/internal/textutil"
)

type Meta struct {
	ID        string    `json:"id"` // filename stem (<sha7>-<runID>-<reportID>), unique per saved report
	ProjectID string    `json:"project_id"`
	ModuleID  string    `json:"module_id"`
	ReportID  string    `json:"report_id"`
	Title     string    `json:"title"`
	Subject   string    `json:"subject,omitempty"` // per-run scope (e.g. deep-dive topic); groups history
	Kind      string    `json:"kind"`
	SHA       string    `json:"sha"`              // commit the report was generated at
	RunID     string    `json:"run_id,omitempty"` // groups reports saved by one run
	CreatedAt time.Time `json:"created_at"`
	CostUSD   float64   `json:"cost_usd"`
	Model     string    `json:"model,omitempty"` // agent model that produced it, if reported
	// What the run consumed. Every field is omitempty and 0 means "not
	// reported", not "free": an agent that reports no money (see agent.Result)
	// leaves CostUSD at 0 while still filling the token counts. Fields are flat
	// rather than a nested object so adding one never reshapes the sidecar JSON
	// or the generated TS model.
	DurationMS   int64  `json:"duration_ms,omitempty"`
	TokensIn     int64  `json:"tokens_in,omitempty"`
	TokensOut    int64  `json:"tokens_out,omitempty"`
	TokensCached int64  `json:"tokens_cached,omitempty"`
	File         string `json:"file"`
	// SpecOrigin records which layer the module spec that produced this report
	// came from — "" or "builtin" for a spec that ships in the binary, "global"
	// for ~/.clew/modules, "project" for one committed in the repo (see
	// module.Spec.Origin). The engine stamps only NON-builtin origins — a
	// shipped spec needs no badge — so "" is the ordinary shape of a built-in
	// run's sidecar, and reads as builtin, never as unknown.
	//
	// It lives on the Meta, not just on the module card that launched the run,
	// because the card is transient and the report is not: a report generated
	// from a repo-supplied spec that replaced a built-in must still say so a
	// month later, when someone is deciding whether to trust it or mark it
	// reviewed.
	SpecOrigin string `json:"spec_origin,omitempty"`
	// Dirty records that the working tree was NOT confirmed clean when this
	// report was generated. It carries the one fact the commit stamp cannot
	// express by itself: the agent reads the working tree, while SHA is HEAD at
	// run start, so on a dirty tree the report reflects uncommitted work too and
	// "the exact commit it reflects" is an overstatement. A citation can then
	// point at a line that exists only in someone's working copy — which the
	// source viewer, reading the git object store at that SHA, will not show.
	//
	// It also absorbs "we could not tell": if the check itself fails the engine
	// records dirty rather than clean, matching ProjectStaleness's precedent of
	// resolving an unknown to the non-reassuring answer. Absent and false are
	// one shape (omitempty): a clean run's sidecar simply lacks the field.
	Dirty bool `json:"dirty,omitempty"`
}

// Usage is what one agent invocation consumed, passed to Save as a group rather
// than as five more positional parameters. The engine maps it from agent.Result
// (report must not depend on the agent layer).
//
// Splitting a multi-report run: the consumption figures (CostUSD, tokens) are
// divided across the run's reports so that summing them reconstructs the run
// total EXACTLY — token counts are integers, so the engine hands the division's
// remainder to the run's first report rather than letting it round away.
// DurationMS is NOT divided — it is the run's wall-clock elapsed time, which is
// a property of the invocation, not a quantity each report owns a share of. So
// sum cost and tokens freely; group by RunID before summing durations.
type Usage struct {
	CostUSD      float64
	DurationMS   int64
	Model        string
	TokensIn     int64
	TokensOut    int64
	TokensCached int64
}

// Store has no mutex on purpose: the engine runs saves concurrently, but the
// design is race-safe without one. Every write is atomic (atomicfile temp+
// rename); a report becomes visible to List only once its .meta.json exists,
// and Save writes the body BEFORE the meta, so a half-written run is invisible
// (never counted, never pruned); prune's keep-set is built newest-first, so no
// run can ever prune a newer sibling, AND the saving run's own id is exempt so a
// run cannot prune ITSELF either — the case the newest-first ordering does not
// cover, because an older concurrent save would otherwise select the newer run as
// keeper and delete the files it had just written (see prune); and
// deletes are idempotent best-effort. keepRuns is atomic precisely so
// SetRetention can apply LIVE from the Settings form while saves read it.
// Don't add a lock to "fix" a race that isn't there.
//
// That reasoning covers write ATOMICITY, and it is only sound because the
// filename each Save computes is unique — which it has to be by construction,
// not by luck. See the stem comment in Save: two reports landing on one name
// destroy each other no matter how atomically each is written, and a lock
// would not help, because sequential saves collide just as readily.
type Store struct {
	root string
	// keepRuns is the per-identity retention cap (0 = unlimited). Atomic
	// because Settings applies it LIVE (SaveSettings → SetRetention) while
	// engine goroutines read it inside prune on every save.
	keepRuns atomic.Int64
	// warned dedupes the "skipped a damaged sidecar" log in List. NOT a lock over
	// store state — the no-mutex reasoning above still stands. List runs many
	// times per UI refresh (Get, find, prune, LatestRun and the Q&A/review paths
	// all funnel through it), so logging a permanently damaged sidecar on every
	// pass would bury the log it is trying to make useful. One line per path per
	// process is enough to diagnose it.
	warned sync.Map // path -> struct{}
}

func Open() (*Store, error) {
	root, err := config.Dir()
	if err != nil {
		return nil, err
	}
	return &Store{root: filepath.Join(root, "reports")}, nil
}

// SetRetention caps how many runs are kept per report identity — (project,
// module, subject), so each deep-dive topic keeps its own history rather than
// competing with the others for one pool. Older runs are pruned on the next
// Save. 0 or negative keeps everything.
func (s *Store) SetRetention(keep int) { s.keepRuns.Store(int64(keep)) }

// Ext is the on-disk file extension for a report kind.
func Ext(kind module.ReportKind) string {
	switch kind {
	case module.KindMermaid:
		return ".mmd"
	case module.KindJSON:
		return ".json"
	default:
		return ".md"
	}
}

// safeSeg reports whether s is usable as a single path segment: non-empty, not
// a "." / ".." traversal token, and free of path separators or NUL. module IDs
// and report IDs flow into report file paths from untrusted per-project specs;
// module.parseSpec validates them at load, and this guards again at the actual
// filesystem write so a traversal can never escape the reports root.
func safeSeg(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`+"\x00")
}

// projectDir is the project's directory under the store root, refusing a
// projectID that is not a safe single path segment. Save re-guards its own
// segments already; this is the SAME rule for every other method that builds a
// path from a caller-supplied projectID (List, ListReviews, the project-wide QA
// thread) — the store trusts no caller with its paths, our own frontend
// included, and guarding one method while trusting three others is not a
// posture, it is a gap.
func (s *Store) projectDir(projectID string) (string, error) {
	if !safeSeg(projectID) {
		return "", fmt.Errorf("unsafe project id %q", projectID)
	}
	return filepath.Join(s.root, projectID), nil
}

// TreeState records whether the working tree was confirmed clean when the run
// read it. An enum with an INVALID zero value rather than a bool, and that is the
// entire point: this is a fact only the caller knows, and the value a forgetful
// caller falls into must not be the flattering one. As a `Dirty bool` struct
// field it would default to false — "clean" — so a caller who simply left it out
// would publish a reassuring claim about somebody's uncommitted work. Save
// refuses TreeUnspecified, exactly as it refuses an empty SHA.
type TreeState int

const (
	TreeUnspecified TreeState = iota // zero value — Save refuses it
	TreeClean                        // working tree matched HEAD
	TreeDirty                        // uncommitted changes, or the check itself failed
)

// SaveReq is everything Save needs to know about a report and the run that
// produced it, passed as one named group.
//
// Named fields, not a positional list, for the same reason Usage was extracted
// first: the signature had grown to ten parameters including SIX consecutive
// strings, so transposing two of them compiled cleanly and silently corrupted
// both a report's provenance and its retention. Subject is part of a report's
// IDENTITY (prune keys on project+module+subject), so swapping Subject with
// SpecOrigin mis-scopes retention as well as mislabelling where the prompt came
// from — two invariants broken by one plausible typo, with nothing to catch it.
// A keyed struct literal cannot be got wrong that way, and `go vet`'s composites
// check rejects an unkeyed literal of an imported type, so the positional form
// cannot come back by accident.
type SaveReq struct {
	ProjectID string
	ModuleID  string
	RunID     string
	Decl      module.ReportDecl
	SHA       string
	Body      string
	// Subject scopes a parameterized module's report identity — a deep-dive
	// topic, a key-flow flow. Part of the retention key; see prune.
	Subject string
	// SpecOrigin is the layer the module spec came from (module.Spec.Origin);
	// "" means built-in. See Meta.SpecOrigin for why it is recorded per report.
	SpecOrigin string
	// Tree is REQUIRED — its zero value is refused. See TreeState.
	Tree  TreeState
	Usage Usage
}

// Save persists one report body plus its metadata sidecar.
func (s *Store) Save(r SaveReq) (Meta, error) {
	if !safeSeg(r.ProjectID) || !safeSeg(r.ModuleID) || !safeSeg(r.Decl.ID) {
		return Meta{}, fmt.Errorf("unsafe report path segment (project=%q module=%q report=%q)", r.ProjectID, r.ModuleID, r.Decl.ID)
	}
	// runID joins the filename (see stem below), so it has to clear the same bar
	// as the other segments.
	if !safeSeg(r.RunID) {
		return Meta{}, fmt.Errorf("unsafe run id %q", r.RunID)
	}
	// A report id whose body FILENAME would end in a sidecar suffix is refused.
	// The worst case: a json-kind id ending in ".meta" saves the BODY as
	// <stem>.meta.json — the very suffix List keys on — so agent-authored JSON
	// would be ingested as a Meta sidecar: a phantom report row whose ModuleID,
	// SHA, Subject and SpecOrigin are whatever the output claimed (the
	// self-declared-provenance forgery docs/invariants/01 exists to prevent),
	// occupying a slot in prune's keep-set for the identity it invents.
	// Report ids arrive from untrusted per-project specs, so the store refuses
	// this like every other unsafe segment; module.parseSpec rejects the
	// reserved suffixes earlier with a friendlier error. Checking id+ext equals
	// checking the whole filename: a "-" precedes the id in the stem and no
	// sidecar suffix contains one, so a match cannot span the separator.
	//
	// Case-FOLDED: the primary platform's filesystem (APFS) is case-insensitive
	// but case-preserving, so an id like "x.Meta" (kind json) writes a body file
	// x.Meta.json that resolves to the SAME on-disk file as x's sidecar
	// x.meta.json — a case-sensitive HasSuffix would wave it through and List
	// would ingest the agent's JSON as a Meta. Ext() and sidecarSuffixes are
	// already lowercase, so folding the id is what closes it.
	bodyName := strings.ToLower(r.Decl.ID + Ext(r.Decl.Kind))
	for _, suf := range sidecarSuffixes {
		if strings.HasSuffix(bodyName, suf) {
			return Meta{}, fmt.Errorf("refusing report id %q: its body file %q would end in %q, the store's sidecar suffix", r.Decl.ID, r.Decl.ID+Ext(r.Decl.Kind), suf)
		}
	}
	// "Every report carries the HEAD SHA at generation" is a core invariant
	// (staleness counts commits from it). The engine resolves HEAD before ever
	// calling Save, so guard the invariant here rather than trust every caller
	// — and guard the SHAPE, not only presence: the value joins the filename
	// stem below and later reaches git's argv (see ValidSHA).
	if !ValidSHA(r.SHA) {
		return Meta{}, fmt.Errorf("refusing to save report %q: %q is not a commit id (7–40 lowercase hex digits)", r.Decl.ID, r.SHA)
	}
	// Same guard, same reason: a report that does not say whether the tree was
	// clean is a report making an implicit claim it never established.
	if r.Tree == TreeUnspecified {
		return Meta{}, fmt.Errorf("refusing to save report %q without a working-tree state (TreeClean or TreeDirty)", r.Decl.ID)
	}
	projectID, moduleID, runID, decl, sha := r.ProjectID, r.ModuleID, r.RunID, r.Decl, r.SHA
	subject, u := r.Subject, r.Usage
	dir := filepath.Join(s.root, projectID, moduleID)
	// 0700/0600 throughout the store: report bodies embed code excerpts and
	// config the agent read, so they are owner-only, not world-readable, on a
	// shared machine. (Published reports under the repo are a separate, sharable
	// path — see app.PublishReport.)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Meta{}, err
	}
	// MkdirAll leaves an EXISTING directory's mode alone, and config.Dir
	// tightens only the store root — so a project or module directory created
	// looser by an earlier version (or by hand) is tightened here, on the
	// write path that owns it. Best-effort: the save must not fail on a mode.
	tightenDir(filepath.Join(s.root, projectID))
	tightenDir(dir)
	now := time.Now()
	// The stem must be unique per SAVED REPORT, not merely per (commit, second,
	// report id) — which is what a wall-clock stamp gives, and it is not enough:
	// two runs of a subject-scoped module (two deep-dive topics) at the same
	// commit within the same second would produce identical names and silently
	// overwrite each other — both Saves succeed, List shows one report, and the
	// surviving file carries one run's body under the other run's Meta. Seconds
	// are simply not a distinguishing key here, and no lock fixes that —
	// sequential saves collide too (TestSaveDistinguishesRunsInTheSameSecond).
	//
	// runID is unique by construction (the engine allocates it under a mutex and
	// never reuses one), and report ids are unique within a run (parseSpec
	// rejects duplicates), so (runID, reportID) is collision-free without a lock,
	// a retry loop, or a hash. It also carries the enqueue timestamp, so the name
	// stays chronologically sortable and the wall-clock stamp is not lost.
	stem := fmt.Sprintf("%s-%s-%s", Short(sha), runID, decl.ID)
	file := filepath.Join(dir, stem+Ext(decl.Kind))
	if err := atomicfile.WriteFile(file, []byte(r.Body), 0o600); err != nil {
		return Meta{}, err
	}
	m := Meta{
		ID: stem, ProjectID: projectID, ModuleID: moduleID, ReportID: decl.ID,
		Title: decl.Title, Subject: subject, Kind: string(decl.Kind), SHA: sha, RunID: runID,
		CreatedAt: now, CostUSD: u.CostUSD, Model: u.Model, File: file,
		DurationMS: u.DurationMS, TokensIn: u.TokensIn, TokensOut: u.TokensOut,
		TokensCached: u.TokensCached, SpecOrigin: r.SpecOrigin, Dirty: r.Tree == TreeDirty,
	}
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Meta{}, err
	}
	// The body and its sidecar are two atomic writes, not one atomic pair. The
	// .meta.json is what makes a report visible (List keys on it), so if it
	// fails, roll back the body we just wrote rather than leave an invisible,
	// unprunable orphan. A hard crash between the two writes can still strand a
	// body — inherent to a two-file write without a journal, and cheap to accept
	// for a local report store.
	//
	// The order is load-bearing and only holds because atomicfile fsyncs the
	// directory after each rename: that is what stops the two entries from becoming
	// durable out of order, so a crash can strand a BODY (invisible, swept by
	// SweepOrphans) but never a sidecar without one (which would list in the
	// sidebar and fail to open, and which nothing sweeps). removeReportFiles
	// keeps the same story from the delete side by removing the sidecar first.
	if err := atomicfile.WriteFile(filepath.Join(dir, stem+".meta.json"), append(mb, '\n'), 0o600); err != nil {
		// removeFile, like every other store unlink: a rollback that fails
		// leaves the orphan for SweepOrphans, and the log line is the only
		// trace of why the body is there.
		removeFile(file)
		return Meta{}, err
	}
	// Best-effort; a prune failure never fails a save. runID is passed so this
	// run is exempt from its own retention sweep — see prune.
	s.prune(projectID, moduleID, subject, runID)
	return m, nil
}

// tightenDir chmods an existing directory to 0700 when it is looser.
func tightenDir(dir string) {
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() && fi.Mode().Perm() != 0o700 {
		_ = os.Chmod(dir, 0o700)
	}
}

// runKey groups a report into its run: the run ID, or (for reports written
// before run IDs existed) the report's own ID — each such report is its own run.
func runKey(m Meta) string {
	if m.RunID != "" {
		return m.RunID
	}
	return m.ID
}

// prune enforces the retention cap, deleting the files of every run beyond the
// newest keepRuns for (projectID, moduleID, subject). A multi-report run (e.g.
// architecture's two diagrams) shares one run key, so it is kept or dropped whole.
//
// Subject is part of the key because it is part of the report's IDENTITY: a
// subject-scoped module (deep-dive) produces a distinct document per topic, not
// successive versions of one, and the UI groups history on report_id + subject
// to match. Pooling every subject under the module would let 25 dives on other
// files silently delete the only dive you ever ran on this one.
//
// keepRunID is the run that just saved, and it is exempt from this sweep. The
// keep-set is rebuilt from List, which orders by CreatedAt, so if a concurrent
// save of the SAME identity landed a newer run first, the scan would pick that one
// as the keeper and delete the very files the caller has just written — leaving
// Save to return a Meta pointing at nothing. The exemption makes "a save never
// destroys its own output" true by construction rather than only while saves for
// one identity happen to be serialized.
//
// It is applied AFTER the scan, as an extra keeper rather than as one of the
// keepRuns slots. Seeding it beforehand would make an older concurrent save evict
// the NEWER run to fit the cap — trading this bug for the one the newest-first
// ordering exists to prevent. So the cap can be transiently exceeded by a single
// run, which the next save corrects; one run over the limit for a moment is
// plainly better than either run losing a report.
func (s *Store) prune(projectID, moduleID, subject, keepRunID string) {
	keepRuns := int(s.keepRuns.Load())
	if keepRuns <= 0 {
		return
	}
	all, err := s.List(projectID) // newest-first
	if err != nil {
		// Retention that silently stops is disk growing under a limit the user
		// believes is in force. Once per project dir, like List's own skips.
		s.warnOnce(filepath.Join(s.root, projectID), "clew: retention skipped for %s — could not list its reports: %v", projectID, err)
		return
	}
	mine := func(m Meta) bool { return m.ModuleID == moduleID && m.Subject == subject }
	keep := map[string]bool{}
	for _, m := range all {
		if !mine(m) {
			continue
		}
		if k := runKey(m); !keep[k] && len(keep) < keepRuns {
			keep[k] = true
		}
	}
	if keepRunID != "" {
		keep[keepRunID] = true
	}
	for _, m := range all {
		if !mine(m) || keep[runKey(m)] {
			continue
		}
		removeReportFiles(m)
	}
}

// removeReportFiles deletes a report's body plus its sidecars. Removing the
// .meta.json is what makes the report disappear from List; the others are
// cleaned up so nothing dangles. Best-effort per file — a missing sidecar
// (e.g. no Q&A was ever asked) is not an error.
//
// The .meta.json goes FIRST, mirroring Save's ordering story from the other
// side: a PROCESS crash mid-delete then strands at worst an invisible body,
// which SweepOrphans reclaims — body-first would strand a sidecar with no
// body, a report that lists in the sidebar, fails to open, and which nothing
// sweeps. Process crashes only: there is no directory fsync between these
// unlinks (Save's ordering has atomicfile's), so a power loss can still land
// them out of order — accepted, since Store.Delete removes a stranded
// sidecar by hand. Prune calls this on retention-capped saves, so the window
// is routine, not exotic.
func removeReportFiles(m Meta) {
	base := strings.TrimSuffix(m.File, Ext(module.ReportKind(m.Kind)))
	// A failed unlink is logged: a permission change or a read-only volume
	// otherwise makes retention a silent no-op while disk grows under a limit
	// the user believes is in force. Absence is fine (a sidecar-less body, an
	// optional Q&A/review file) — only a present file that would not go is news.
	removeFile(base + ".meta.json")   // sidecar first (vanishes from List)
	removeFile(m.File)                // report body
	removeFile(base + ".qa.json")     // Q&A thread, if any
	removeFile(base + ".review.json") // human review/annotation, if any
}

// removeFile unlinks best-effort: absence is fine, a present file that would
// not go is logged (the same rule for every store unlink — SaveReview's
// clearing of an emptied review included).
func removeFile(p string) {
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		log.Printf("clew: could not remove %s: %v", filepath.Base(p), err)
	}
}

// Delete permanently removes a single report (body + sidecars) by ID. It
// errors only if the report can't be found; the file removal itself is
// best-effort, mirroring prune. Irreversible — callers confirm first.
func (s *Store) Delete(projectID, id string) error {
	m, err := s.find(projectID, id)
	if err != nil {
		return err
	}
	removeReportFiles(m)
	return nil
}

// warnOnce logs a damaged-sidecar skip the first time it is seen for a path.
// A skip has to be audible: it removes a report from the sidebar, from staleness
// counts, from the handbook, and from prune's scan — and every other silent
// degradation in this codebase says so in clew.log. ListPublishedReports goes
// further and surfaces an unreadable file in the UI rather than hiding it; the
// local store can't do that (a Meta is what makes a report exist here), so the
// log is the whole of the signal and must not be dropped.
func (s *Store) warnOnce(path string, format string, args ...any) {
	if _, seen := s.warned.LoadOrStore(path, struct{}{}); seen {
		return
	}
	log.Printf(format, args...)
}

// List returns all report metadata for a project, newest first.
//
// It distinguishes EMPTY from UNREADABLE. Conflating them — swallowing every
// callback error and discarding WalkDir's own — makes both look like "this
// project has no reports", and that is the one lie this function must not tell:
// the health dashboard turns an empty list into "Not generated yet" for every
// module and offers a bulk regenerate, so a directory that merely becomes
// unreadable (a mode change, a flaky or unmounted volume) would present as an
// empty knowledge base and steer the user toward paying to rebuild a whole
// project's reports sitting intact on disk.
//
// So: a missing directory is emptiness and stays silent (a project whose first
// module has not run yet). A directory that exists but cannot be walked is an
// error — we know nothing, and claiming zero would be a fabrication. A failure
// deeper in the tree is logged and skipped, keeping the reports we CAN read
// rather than discarding good data for one bad subdirectory; that mirrors the
// per-sidecar handling right below, which logs the same way (see warnOnce).
func (s *Store) List(projectID string) ([]Meta, error) {
	var out []Meta
	base, err := s.projectDir(projectID)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(base); err != nil {
		if os.IsNotExist(err) {
			return out, nil // no reports generated for this project yet
		}
		return nil, fmt.Errorf("reading reports for project %s: %w", projectID, err)
	}
	var fatal error
	filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == base {
				// The project's own reports directory is unreadable: every report is
				// hidden and we cannot even count them. Refuse rather than return 0.
				fatal = err
				return err
			}
			s.warnOnce(path, "clew: cannot read %s (%v); any reports under it are hidden until it can be read", path, err)
			return nil // keep walking siblings — a partial list beats none
		}
		if d.IsDir() || !strings.HasSuffix(path, ".meta.json") {
			return nil
		}
		m, ok := s.readMeta(path)
		if ok {
			out = append(out, m)
		}
		return nil
	})
	if fatal != nil {
		return nil, fmt.Errorf("reading reports for project %s: %w", projectID, fatal)
	}
	// Stable, with the id as tiebreak: two runs saved in the same clock tick
	// would otherwise flip order between refreshes, and LatestRun/LatestAny/
	// @last-report all read out[0].
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// readMeta decodes one .meta.json sidecar, logging (once per path) and
// reporting false for an unreadable or corrupt one. Shared by List and find so
// the two cannot disagree about what a sidecar means. File AND ID are
// reconstructed from where the sidecar actually lives rather than trusted from
// the JSON: the absolute path baked in at save time breaks if ~/.clew is ever
// moved, and an id that disagrees with its stem (a hand-edited sidecar) would
// list a report that find — which matches on the stem — cannot open.
//
// A sidecar whose sha fails ValidSHA is corrupt in the same sense as one that
// fails to parse: hidden and logged once, never returned. Meta.SHA reaches
// git's argv from the staleness loop, where guardRef refuses an empty or
// dash-leading ref with a plain error that the check reads as git FAILING —
// and after one failure it marks every later report unverified without asking
// — so one hand-edited `"sha": ""` would turn every refresh's freshness into
// "unverified" for the whole project. Save enforces the same rule on the way
// in; this is the check for what arrives from disk.
func (s *Store) readMeta(path string) (Meta, bool) {
	b, rerr := os.ReadFile(path)
	if rerr != nil {
		s.warnOnce(path, "clew: report sidecar %s is unreadable (%v); that report is hidden until it can be read", path, rerr)
		return Meta{}, false
	}
	var m Meta
	if uerr := json.Unmarshal(b, &m); uerr != nil {
		s.warnOnce(path, "clew: report sidecar %s is not valid JSON (%v); that report is hidden", path, uerr)
		return Meta{}, false
	}
	if !ValidSHA(m.SHA) {
		s.warnOnce(path, "clew: report sidecar %s carries %q as its commit, which is not a commit id; that report is hidden", path, m.SHA)
		return Meta{}, false
	}
	stem := strings.TrimSuffix(filepath.Base(path), ".meta.json")
	m.ID = stem
	m.File = filepath.Join(filepath.Dir(path), stem+Ext(module.ReportKind(m.Kind)))
	return m, true
}

// sidecarSuffixes are the files that hang off a report rather than being one.
var sidecarSuffixes = []string{".meta.json", ".qa.json", ".review.json"}

// SweepOrphans deletes report BODIES that have no .meta.json beside them and are
// older than olderThan. Save writes the body first and the sidecar second (the
// sidecar is what makes a report visible to List), so a hard crash between the
// two atomic writes strands a body that is invisible to the UI and invisible to
// prune — which builds its keep-set from List — and therefore leaks forever.
// Save's own rollback covers a *failed* sidecar write; only a crash reaches here.
//
// It deliberately does NOT touch a body whose sidecar exists but is unreadable
// or corrupt. That failure can be transient (a permission change, a flaky
// network volume) and the body is the irreplaceable half of the pair: deleting
// it would turn a recoverable problem into data loss. Those are logged by List
// instead, and left alone.
//
// The age guard is what makes this safe against a Save in flight: a body written
// seconds ago may be waiting for its sidecar. Mirrors config.SweepTempFiles —
// best-effort, side-effect only, safe in a background goroutine at startup.
func (s *Store) SweepOrphans(olderThan time.Duration) {
	cutoff := time.Now().Add(-olderThan)
	reclaimed := 0
	filepath.WalkDir(s.root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".md" && ext != ".mmd" && ext != ".json" {
			return nil
		}
		// A sidecar is not a body. This also excludes the project-wide
		// _ask.qa.json thread, which ends in .qa.json and lives at the project
		// root with no report to belong to.
		for _, suf := range sidecarSuffixes {
			if strings.HasSuffix(path, suf) {
				return nil
			}
		}
		if _, err := os.Stat(strings.TrimSuffix(path, ext) + ".meta.json"); err == nil {
			return nil // has its sidecar — a live report
		} else if !os.IsNotExist(err) {
			return nil // can't tell; leave it alone
		}
		info, ierr := d.Info()
		if ierr != nil || !info.ModTime().Before(cutoff) {
			return nil
		}
		if os.Remove(path) == nil {
			reclaimed++
		}
		return nil
	})
	if reclaimed > 0 {
		log.Printf("clew: reclaimed %d orphaned report body/bodies (written without metadata, most likely a crash mid-save)", reclaimed)
	}
}

// LatestRun returns every report saved by the module's most recent run
// — a multi-report module (architecture) stores several reports per run, and a
// prior:<id> feed needs all of them, not just the newest file. Every saved
// report carries a run ID (Save mints one per run).
//
// SUBJECT ASYMMETRY — read this before writing a prior:<subject-scoped-module>
// feed. This keys on (projectID, moduleID) while retention keys on (projectID,
// moduleID, SUBJECT). The set returned is never *mixed*, because a run is
// subject-homogeneous: the engine stamps one subject per run, so filtering by
// RunID already confines the result to one subject. What is undetermined is
// WHICH subject — for a subject-scoped module (deep-dive, key-flow) "the most
// recent run" means whichever TOPIC happened to run last, which is not a
// baseline anyone chose. No shipped module has that shape, and the prior feed
// therefore NAMES the subject it injected in-band (see resolveFeeds) rather than
// letting an arbitrary topic pass for "the previous run". A feed that needs a
// particular run — a specific topic, or an older baseline — uses the
// parameterised form: the engine's reserved `baseline` run option, resolved
// through RunByID below.
func (s *Store) LatestRun(projectID, moduleID string) ([]Meta, error) {
	all, err := s.List(projectID)
	if err != nil {
		return nil, err
	}
	var newest *Meta
	for i := range all {
		if all[i].ModuleID == moduleID {
			newest = &all[i]
			break
		}
	}
	if newest == nil {
		return nil, nil
	}
	var run []Meta
	for _, m := range all {
		if m.ModuleID == moduleID && m.RunID == newest.RunID {
			run = append(run, m)
		}
	}
	return run, nil
}

// RunByID returns every report of one SPECIFIC run — the parameterised
// prior: baseline. Unlike LatestRun, absence here is an ERROR, not an empty
// result: the caller named this exact run, so "not found" (usually pruned by
// retention since it was chosen) must fail the feed audibly rather than
// degrade into the no-baseline-yet note a latest lookup legitimately emits.
func (s *Store) RunByID(projectID, moduleID, runID string) ([]Meta, error) {
	if runID == "" {
		return nil, fmt.Errorf("empty baseline run id")
	}
	all, err := s.List(projectID)
	if err != nil {
		return nil, err
	}
	var run []Meta
	for _, m := range all {
		if m.ModuleID == moduleID && m.RunID == runID {
			run = append(run, m)
		}
	}
	if len(run) == 0 {
		return nil, fmt.Errorf("no stored %s run %s — it may have been pruned by retention since it was selected", moduleID, runID)
	}
	return run, nil
}

// LatestAny returns the newest report of any module — the default
// baseline for "what changed since I last looked".
func (s *Store) LatestAny(projectID string) (*Meta, error) {
	all, err := s.List(projectID)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return &all[0], nil
}

// Get finds a report by its ID and returns metadata plus body.
func (s *Store) Get(projectID, id string) (Meta, string, error) {
	m, err := s.find(projectID, id)
	if err != nil {
		return Meta{}, "", err
	}
	b, err := os.ReadFile(m.File)
	if err != nil {
		return Meta{}, "", err
	}
	return m, string(b), nil
}

// ReadHead reads at most max bytes of a report body, reporting whether the body
// was longer. For the SWEEPS — full-text search, the reverse citation index —
// which walk every stored report of a project rather than opening one the user
// asked for.
//
// Bounded at ingest, not after: os.ReadFile on a whole tree is the trap
// internal/project/git.go documents at length (capping a result is not capping a
// read), and this is the same shape one layer up. Retention caps runs per report
// IDENTITY, not the number of identities, so a well-used project's total body
// volume grows without limit — every deep-dive topic, every subject, keeps its own
// history — and these sweeps read all of it on a keystroke.
//
// The truncation is returned rather than logged because the CALLER has to decide
// what to say: a search that stopped early is not a search that found nothing.
func (s *Store) ReadHead(m Meta, max int) (body string, truncated bool, err error) {
	if max <= 0 {
		// Same trap as Diff's maxBytes: an unset cap must not read as "no cap",
		// which is how a bound gets silently removed by a caller passing a zero.
		return "", false, fmt.Errorf("ReadHead: max must be positive, got %d", max)
	}
	f, err := os.Open(m.File)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	// max+1 so the overflow is visible without keeping a byte more than needed.
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return "", false, err
	}
	if len(b) > max {
		cut, _ := textutil.CutClean(b, max)
		return string(cut), true, nil
	}
	return string(b), false, nil
}

// GetHead is Get with ReadHead's bound: the report located by id, its body read
// through the same LimitReader, and whether the body was longer. For the caller
// that opens ONE report by id to inject it into a prompt under a budget (the
// engine's Ask): the bound has to cover the READ, not only what is kept
// afterwards (invariant 08, form b) — Get followed by a clip pulls the whole
// body into memory first, which is the shape ReadHead exists to avoid.
func (s *Store) GetHead(projectID, id string, max int) (Meta, string, bool, error) {
	m, err := s.find(projectID, id)
	if err != nil {
		return Meta{}, "", false, err
	}
	body, truncated, err := s.ReadHead(m, max)
	if err != nil {
		return Meta{}, "", false, err
	}
	return m, body, truncated, nil
}

// find locates a report's metadata by ID without reading its body.
//
// By GLOB, not by List: the id IS the filename stem, and every report lives
// at <project>/<module>/<stem>.meta.json, so one directory listing per module
// finds it — where List reads and JSON-decodes every sidecar in the project,
// and find is behind every report open, Q&A load, review save and delete.
// The id is checked like every other segment first: a glob metacharacter in
// it would widen the match, and a separator would leave the project tree.
func (s *Store) find(projectID, id string) (Meta, error) {
	base, err := s.projectDir(projectID)
	if err != nil {
		return Meta{}, err
	}
	if !safeSeg(id) || strings.ContainsAny(id, `*?[`) {
		return Meta{}, fmt.Errorf("report %q not found", id)
	}
	matches, _ := filepath.Glob(filepath.Join(base, "*", id+".meta.json"))
	for _, path := range matches {
		// readMeta reconstructs the id from the stem the glob matched on, so a
		// readable sidecar here IS the report asked for.
		if m, ok := s.readMeta(path); ok {
			return m, nil
		}
	}
	return Meta{}, fmt.Errorf("report %q not found", id)
}

// qaPath is the Q&A sidecar for a report: <stem>.qa.json beside the report
// file, mirroring the .meta.json sidecar convention.
func qaPath(m Meta) string {
	return strings.TrimSuffix(m.File, Ext(module.ReportKind(m.Kind))) + ".qa.json"
}

// maxQABytes bounds a Q&A sidecar. The turn-count cap that shapes these threads
// (MAX_QA_TURNS) lives in the frontend, which owns the payload format; this is
// the storage layer's own backstop so the one write path taking an opaque
// client-supplied blob can't grow a file without limit. Deliberately generous —
// far above any real thread — so it never truncates ordinary use.
const maxQABytes = 8 << 20 // 8 MiB

// checkQASize rejects an oversized Q&A payload. Rejecting (rather than
// truncating) is deliberate: the blob is JSON the frontend parses back, and a
// truncated blob would be unparseable — losing the whole thread instead of one
// turn. The error surfaces in the UI.
func checkQASize(data string) error {
	if len(data) > maxQABytes {
		return fmt.Errorf("Q&A thread is too large to save (%d bytes, limit %d)", len(data), maxQABytes)
	}
	return nil
}

// SaveQA persists a report's follow-up Q&A thread (an opaque JSON blob the
// frontend owns) next to the report.
func (s *Store) SaveQA(projectID, id, data string) error {
	if err := checkQASize(data); err != nil {
		return err
	}
	m, err := s.find(projectID, id)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(qaPath(m), []byte(data), 0o600)
}

// LoadQA returns a report's saved Q&A thread, or "" if none has been saved.
func (s *Store) LoadQA(projectID, id string) (string, error) {
	m, err := s.find(projectID, id)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(qaPath(m))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// projectQAPath is the project-wide "ask the codebase" thread, stored at the
// project's report-dir root (not under any module). The leading underscore keeps
// it clear of module subdirs, and the .qa.json suffix keeps List from ever
// mistaking it for a report (List only picks up .meta.json). dir comes from
// projectDir, so the segment is already validated.
func (s *Store) projectQAPath(dir string) string {
	return filepath.Join(dir, "_ask.qa.json")
}

// SaveProjectQA persists the project-wide ask thread (an opaque JSON blob).
func (s *Store) SaveProjectQA(projectID, data string) error {
	if err := checkQASize(data); err != nil {
		return err
	}
	dir, err := s.projectDir(projectID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.WriteFile(s.projectQAPath(dir), []byte(data), 0o600)
}

// LoadProjectQA returns the saved project-wide ask thread, or "" if none.
func (s *Store) LoadProjectQA(projectID string) (string, error) {
	dir, err := s.projectDir(projectID)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.projectQAPath(dir))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Review is a human's curation of a report: a "reviewed" mark (a
// teammate-visible sign the agent output was checked and trusted) plus an
// optional free-text note/correction. Stored as a .review.json sidecar beside
// the report, mirroring .qa.json — but typed, since ListReviews reads the flag
// to surface marks across a project. A report with neither a mark nor a note
// has no sidecar at all.
type Review struct {
	Reviewed bool `json:"reviewed"`
	// omitzero (Go 1.24+), not omitempty: encoding/json never treats a zero
	// time.Time (a struct) as empty, so omitempty would still write the
	// "0001-01-01T00:00:00Z" zero value for a note-only, unreviewed report.
	ReviewedAt time.Time `json:"reviewed_at,omitzero"`
	Note       string    `json:"note,omitempty"` // markdown, human-written
}

// empty reports whether a review carries nothing worth persisting.
func (r Review) empty() bool { return !r.Reviewed && strings.TrimSpace(r.Note) == "" }

// reviewPath is the review sidecar for a report: <stem>.review.json beside the
// report file, mirroring the .qa.json convention.
func reviewPath(m Meta) string {
	return strings.TrimSuffix(m.File, Ext(module.ReportKind(m.Kind))) + ".review.json"
}

// maxReviewBytes bounds a review sidecar READ. SetReview caps the note it
// writes (64 KB); this is the belt for a hand-grown file, since ListReviews
// reads every sidecar of a project on each refresh.
const maxReviewBytes = 1 << 20

// readReview loads a review sidecar, returning the zero Review when absent.
func readReview(path string) (Review, error) {
	var r Review
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxReviewBytes+1))
	if err != nil {
		return r, err
	}
	if len(b) > maxReviewBytes {
		// Past the cap it cannot be a review this app wrote: treated like a
		// corrupt sidecar below — no review, and overwritable.
		return Review{}, nil
	}
	if err := json.Unmarshal(b, &r); err != nil {
		// A corrupt sidecar (external damage/tampering — atomicfile prevents torn
		// writes) degrades to "no review": uniformly skipped by ListReviews and,
		// crucially, overwritable by SetReview instead of wedging re-review.
		return Review{}, nil
	}
	return r, nil
}

// SaveReview persists a report's human review. A now-empty review (mark cleared
// and note blank) removes the sidecar rather than leaving an empty shell.
func (s *Store) SaveReview(projectID, id string, r Review) error {
	m, err := s.find(projectID, id)
	if err != nil {
		return err
	}
	if r.empty() {
		removeFile(reviewPath(m))
		return nil
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(reviewPath(m), append(b, '\n'), 0o600)
}

// LoadReview returns a report's review, or the zero Review if none was saved.
func (s *Store) LoadReview(projectID, id string) (Review, error) {
	m, err := s.find(projectID, id)
	if err != nil {
		return Review{}, err
	}
	return readReview(reviewPath(m))
}

// ListReviews returns every saved review in a project keyed by report ID, so
// the UI can mark reviewed/annotated reports without a call per report. Reports
// with no sidecar are simply absent from the map.
func (s *Store) ListReviews(projectID string) (map[string]Review, error) {
	out := map[string]Review{}
	base, berr := s.projectDir(projectID)
	if berr != nil {
		return nil, berr
	}
	filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// Quieter than List's equivalent — a lost review mark costs a checkmark,
			// not a report — but still logged rather than swallowed, so a tree that
			// has become unreadable is diagnosable from one place. Reviews are a
			// parallel overlay, so a partial map degrades cleanly and needs no error.
			s.warnOnce(path, "clew: cannot read %s (%v); any review marks under it are hidden", path, err)
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(path, ".review.json") {
			return nil
		}
		r, rerr := readReview(path)
		if rerr != nil || r.empty() {
			// Skip an unreadable sidecar, or a corrupt one (readReview degrades
			// corrupt JSON to an empty Review) — either is "no review", so leave
			// it absent from the map rather than seeding an empty entry.
			return nil
		}
		out[strings.TrimSuffix(filepath.Base(path), ".review.json")] = r
		return nil
	})
	return out, nil
}

// Short is the 7-character abbreviation of a commit SHA.
func Short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// shaRe is git's own spelling of a commit id: 7 to 40 lowercase hex digits —
// an abbreviation up to a full SHA-1. Lowercase only, because that is what
// every git read in this codebase returns and what Save stamps, so a value in
// any other case did not come from a run.
var shaRe = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// ValidSHA is the ONE rule for a stored report's commit stamp, applied on the
// way in (Save) and on the way out (readMeta). The value is not decoration: it
// is the report's filename stem prefix (Short), the key the staleness memo
// caches verdicts under, and a token handed to git's argv by every freshness
// check — where guardRef refuses an empty or dash-leading ref with a plain
// error, which the staleness loop cannot tell from git being down and answers
// by marking every later report unverified. Refusing the shape here keeps a
// hand-edited sidecar from poisoning every refresh. The published-report
// header (published.go, provenanceRe) applies the case-insensitive form of the
// same 7–40-hex rule, since that field is a claim handed to git rather than a
// stem the store wrote.
func ValidSHA(sha string) bool { return shaRe.MatchString(sha) }
