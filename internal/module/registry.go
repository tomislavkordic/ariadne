package module

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/template"

	"github.com/BurntSushi/toml"

	"clew/internal/config"
)

//go:embed specs/*.toml
var builtins embed.FS

type Registry struct {
	// specs (built-ins + ~/.clew/modules global overlay) is built at Load and
	// REPLACED wholesale by Reload (⌘K → Reload modules); every read goes
	// through mu (ListFor, Get, GetFor, baseSpec), so a reload cannot race a
	// bound-method call — Wails dispatches on multiple goroutines. mu also
	// guards `overrides`, the user's runtime hide/show preferences: SetEnabled
	// writes under it, List/ListFor read under it.
	mu    sync.RWMutex
	specs map[string]*Spec
	// overrides is the per-ID hide/show preference (config.json module_overrides),
	// applied over each spec's declared Enabled at list time. Kept separate from
	// specs so it also covers per-project modules, which aren't in specs.
	overrides map[string]bool
}

// Load parses the embedded built-in specs, then overlays any TOML files
// found in ~/.clew/modules (a matching ID overrides the built-in).
func Load() (*Registry, error) {
	r := &Registry{specs: map[string]*Spec{}, overrides: map[string]bool{}}
	entries, err := builtins.ReadDir("specs")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		b, err := builtins.ReadFile("specs/" + e.Name())
		if err != nil {
			return nil, err
		}
		if err := r.add(b, e.Name(), OriginBuiltin); err != nil {
			return nil, err
		}
	}
	root, err := config.Dir()
	if err != nil {
		// Built-ins alone, then — but audibly: the user's own modules not
		// appearing with no line in the log would read as a spec problem.
		log.Printf("clew: skipping the global module overlay — config dir unavailable: %v", err)
	} else {
		files, _ := filepath.Glob(filepath.Join(root, "modules", "*.toml"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				log.Printf("clew: skipping unreadable module %s: %v", f, err)
				continue
			}
			// A single malformed user module must not brick startup — skip it and
			// log, like per-project specs. (A bad *built-in* is still fatal above:
			// that's a code bug, caught by specs_test.)
			if err := r.add(b, f, OriginGlobal); err != nil {
				log.Printf("clew: skipping malformed module %s: %v", f, err)
			}
		}
	}
	return r, nil
}

// idRe is the safe charset for a module ID and a report ID. Both become
// filesystem path segments in the report store (<root>/<proj>/<moduleID>/ and
// the <sha7>-<runID>-<reportID> filename stem), and per-project specs are UNTRUSTED
// (they arrive with a cloned repo). Without this, an id like
// "../../../../tmp/x" makes store.Save's filepath.Join escape ~/.clew entirely.
// Anchored, no '/', no '.'-only, so "." and ".." can never slip through.
var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// validID rejects an id that isn't a safe single path segment (see idRe).
// maxIDLen bounds a module/report id: ids become file stems, and an
// unbounded one from a repo spec passed parse only to fail at Save with
// ENAMETOOLONG — after the agent had been billed.
const maxIDLen = 64

// windowsDeviceNames are the file stems Windows reserves whatever the
// extension (`nul.md` is the NUL device). idRe alone admits them, and a
// trailing dot, which Windows strips — so `foo.` and `foo` would be one file.
// Refused on every platform: an id is shared with whoever clones the repo, and
// a spec that loads on macOS but cannot save on Windows is the wrong shape.
var windowsDeviceNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com0": true, "com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt0": true, "lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func validID(id string) bool {
	// idRe's alphanumeric first character already excludes "." and "..", so
	// no separate dot-only guard is needed here.
	if len(id) > maxIDLen || !idRe.MatchString(id) || strings.HasSuffix(id, ".") {
		return false
	}
	stem, _, _ := strings.Cut(id, ".")
	return !windowsDeviceNames[strings.ToLower(stem)]
}

// reservedIDSuffixes are report-id endings the store's SIDECAR files use
// (mirroring report.sidecarSuffixes — the packages can't share the list
// without an import cycle, and the store's own Save guard is the
// enforcement; this is the early, friendlier error). A json-kind report id
// ending in ".meta" would save its BODY as <stem>.meta.json — the suffix
// Store.List keys on — so agent output would be ingested as a Meta sidecar:
// a phantom report row with self-declared provenance. ".qa"/".review"
// collide with the other sidecars the same way. Rejected for every kind,
// not only json: the reservation is simpler to state than the collision,
// and no honest id ends in a sidecar name.
var reservedIDSuffixes = []string{".meta", ".qa", ".review"}

// toolRe is the shape of one agent tool name. The list reaches the CLI as a
// comma-joined argv value, so a malformed entry degrades SILENTLY: an empty
// string yields `--tools ""` (whose CLI semantics are unverified — plausibly
// the unrestricted default, which would void the read-only invariant), and an
// embedded comma quietly splits one declared tool into two. Project specs are
// clamped wholesale (loadProjectSpecs), but a GLOBAL overlay spec passes its
// list through — the same hand-editable trust class the config clamps guard.
var toolRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// feedParams records the params a feed reads BY NAME, so a spec that declares the
// feed without them is rejected at load instead of misbehaving at run time.
//
// The diff feed resolves params["from"] and params["to"] literally (see
// run.resolveFeeds). A spec that declares `feeds = ["diff"]` but names its params
// something else therefore gets an empty `from`, making the range "..HEAD" —
// which git resolves to NO commits at all. The run then succeeds: the prompt
// carries an empty diff, and the agent writes a confident report about a range
// with no changes in it. Nothing else catches this — specs_test verifies that
// every template key is declared, not that a feed's inputs are — so the check
// belongs here, where the params are already in hand.
//
// Only feeds that read params appear here. Whether a feed NAME is known stays
// resolveFeeds' business: duplicating that list would let the two drift, and a
// drift would reject a valid feed at load, which is worse than the current
// behavior of failing the run before the agent starts.
var feedParams = map[string][]string{
	"diff": {"from", "to"},
}

// validFeed reports whether name is a feed resolveFeeds (internal/run) can
// produce: one of the four plain feeds, or prior:/sinceprior: over a module id
// that is itself a valid id. Kept in step with the engine's switch by
// TestParseSpecRejectsUnknownFeed and the engine's own feed tests.
func validFeed(name string) bool {
	switch name {
	case "churn", "authorship", "gitlog", "diff":
		return true
	}
	for _, pfx := range []string{"prior:", "sinceprior:"} {
		if strings.HasPrefix(name, pfx) {
			return validID(strings.TrimPrefix(name, pfx))
		}
	}
	return false
}

// validParamTypes are the param types the engine and the inputs form actually
// understand. Everything else is a typo, and every one of them degrades SILENTLY
// — which is why this is checked at parse, exactly like feedParams:
//
//	"ref"    – resolveParams rev-parses the value to a SHA before the prompt
//	           renders. A typo ("reff") skips that branch, so {{.Params.from}}
//	           carries the raw branch name where the spec author expected a
//	           commit, and {{.Refs.from}} — which exists precisely to show the
//	           label while the param holds the SHA — becomes the same string.
//	           The run succeeds and reports on the wrong thing. (Note the
//	           @last-report sentinel is resolved for ANY type, so it keeps
//	           working, which is what makes this so easy to miss in testing.)
//	"select" – the form renders a dropdown; anything else renders a free-text
//	           input, so a typo turns a fixed vocabulary into arbitrary input.
//	"string" – the default, filled in by applyDefaults so that an empty type is
//	           a deliberate value here and any remaining odd one is a real typo
//	           (same treatment as an empty Kind).
var validParamTypes = map[string]bool{"string": true, "ref": true, "select": true}

// validKind reports whether k is a renderable report kind. An unknown kind
// (a typo like "md" or a trailing space) is otherwise silently accepted:
// report.Ext maps it to ".md" so the file saves fine, but the in-app viewer
// only branches on the three known kinds and renders a BLANK pane with no
// error (export, meanwhile, falls back to markdown — so the same report shows
// differently in the two paths). Reject it at parse instead, loudly.
func validKind(k ReportKind) bool {
	switch k {
	case KindMarkdown, KindMermaid, KindJSON:
		return true
	}
	return false
}

// maxReportsPerSpec caps the [[reports]] a spec may declare. Every declared id
// lands in the manifest Render appends AFTER the boundedWriter ("Produce
// exactly these reports:"), and every one is an id the agent must emit or the
// run fails with "output missing report(s)" — on BOTH billed attempts, since
// the retry carries the same manifest. Within the 64 KB file cap a repo spec
// could otherwise declare thousands. The built-ins declare at most 2
// (specs_test pins that), so 16 is headroom for a custom multi-output module,
// never a bound a shipped spec can meet.
const maxReportsPerSpec = 16

// caseVariant returns the id in have that equals id under case folding but not
// byte-wise ("Overview" beside "overview"), or "" when there is none. A module
// id is a report-store directory name (reports/<proj>/<moduleID>/), and APFS
// and NTFS fold case: two such modules share one directory there, while every
// merge site (add, loadProjectSpecs, ListFor, GetFor) keys on the exact id, so
// neither records the other in Overrides — a shadow with no "replaces"
// disclosure and no ack. So a case-variant is refused where the exact match is
// the legitimate override (docs/invariants/01).
func caseVariant[V any](id string, have map[string]V) string {
	for k := range have {
		if k != id && strings.EqualFold(k, id) {
			return k
		}
	}
	return ""
}

// errCaseVariant words the refusal for both loaders and the checker, so the
// three surfaces name the collision the same way.
func errCaseVariant(id string, layer OriginLayer, other string) error {
	return fmt.Errorf("module id %q differs only in case from the %s module %q — on a case-insensitive filesystem both would store reports in one directory, and neither would be recorded as replacing the other; use the same id to replace it, or a distinct one", id, layer, other)
}

// parseSpec unmarshals one module's TOML and fills defaults. It does NOT clamp
// the tool set — a caller loading untrusted (per-project) specs must do that
// itself (see loadProjectSpecs) — but it DOES validate every id, since ids
// become filesystem paths and an untrusted spec must not be able to traverse.
func parseSpec(b []byte) (*Spec, error) {
	var s Spec
	if err := toml.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	// Provenance is the loader's to assign, never the spec's to claim. The
	// `toml:"-"` tags already keep the decoder off these fields; clearing them
	// here too means an untrusted per-project spec cannot label itself
	// "builtin" even if a future tag change or decoder quirk lets it through.
	// Cheap, and it is the one field whose whole purpose is to be trustworthy.
	s.Origin, s.Overrides, s.Path = "", "", ""
	if s.ID == "" || strings.TrimSpace(s.Prompt) == "" {
		return nil, fmt.Errorf("id and prompt are required")
	}
	if !validID(s.ID) {
		return nil, fmt.Errorf("invalid module id %q: must match %s", s.ID, idRe)
	}
	// The prompt must PARSE here (a syntax error fails at load, not on the first
	// Generate) and may only reference fields: no functions, variables or
	// nested templates — see checkTemplateTree for the allocation and
	// recursion vectors an untrusted per-project template otherwise opens.
	tpl, err := template.New(s.ID).Option("missingkey=error").Parse(s.Prompt)
	if err != nil {
		return nil, fmt.Errorf("module %s prompt: %w", s.ID, err)
	}
	if err := checkTemplateTree(tpl); err != nil {
		return nil, fmt.Errorf("module %s prompt: %w", s.ID, err)
	}
	applyDefaults(&s)
	// applyDefaults has resolved every empty kind (spec → markdown, each report
	// → the spec's kind), so any remaining non-standard value is a real typo.
	if !validKind(s.Kind) {
		return nil, fmt.Errorf("invalid module kind %q in module %s: want markdown, mermaid, or json", s.Kind, s.ID)
	}
	if len(s.Reports) > maxReportsPerSpec {
		return nil, fmt.Errorf("module %s declares %d reports; the cap is %d — every declared id is one the agent must emit, and a run missing any of them fails on both attempts", s.ID, len(s.Reports), maxReportsPerSpec)
	}
	seen := map[string]bool{}
	for _, r := range s.Reports {
		if !validID(r.ID) {
			return nil, fmt.Errorf("invalid report id %q in module %s: must match %s", r.ID, s.ID, idRe)
		}
		// Runs after applyDefaults, so a module id that BECAME the default
		// report id is checked too — see reservedIDSuffixes. Case-FOLDED for
		// the same reason store.Save's guard is: on a case-insensitive
		// filesystem "x.Meta" collides with the ".meta.json" sidecar just as
		// "x.meta" does (reservedIDSuffixes is lowercase).
		lc := strings.ToLower(r.ID)
		for _, suf := range reservedIDSuffixes {
			if strings.HasSuffix(lc, suf) {
				return nil, fmt.Errorf("report id %q in module %s ends in %q, which is reserved for the report store's sidecar files", r.ID, s.ID, suf)
			}
		}
		if !validKind(r.Kind) {
			return nil, fmt.Errorf("invalid report kind %q for report %s in module %s: want markdown, mermaid, or json", r.Kind, r.ID, s.ID)
		}
		// Case-INSENSITIVE duplicate check: two reports "Graph" and "graph" in
		// one run write body files that resolve to the same path on a
		// case-insensitive filesystem, silently overwriting each other. The
		// run is one directory, so the fold is enough here.
		if seen[lc] {
			return nil, fmt.Errorf("duplicate report id %q in module %s (case-insensitive: collides with an earlier report on a case-insensitive filesystem)", r.ID, s.ID)
		}
		seen[lc] = true
	}
	// Tool names are validated like every other declaration that reaches argv
	// — see toolRe. Runs after applyDefaults, so the read-only default has
	// been filled in and an explicit empty LIST never reaches here as such.
	for _, tool := range s.AllowedTools {
		if !toolRe.MatchString(tool) {
			return nil, fmt.Errorf("invalid tool %q in module %s: a tool name is one identifier (letters, digits, underscore) — it reaches the agent CLI verbatim", tool, s.ID)
		}
	}
	// A param declaration is a contract too, and every violation below would
	// otherwise be silently tolerated. They are checked here for the same reason
	// feedParams is:
	// what goes wrong downstream goes wrong QUIETLY — a run that succeeds and
	// reports on the wrong thing, or a form the user cannot complete.
	declared := map[string]bool{}
	for _, p := range s.Params {
		if p.Name == "" {
			return nil, fmt.Errorf("module %s declares a param with no name", s.ID)
		}
		if p.Name == "baseline" || p.Name == "agent" {
			// Reserved: the engine reads these from the RAW run params as its
			// run OPTIONS — `baseline` pins the prior run on prior:/sinceprior:
			// feeds (Engine.baselineRun), `agent` picks the adapter (Enqueue). A
			// spec param by either name would collide with it — the form's value
			// and the run option would fight over one key.
			return nil, fmt.Errorf("module %s declares a param named %q — that name is reserved for an engine run option (baseline pins the prior run on prior:/sinceprior: feeds; agent picks the adapter)", s.ID, p.Name)
		}
		if declared[p.Name] {
			return nil, fmt.Errorf("duplicate param %q in module %s: the inputs form would render two fields writing one value, and the last one silently wins", p.Name, s.ID)
		}
		declared[p.Name] = true
		if !validParamTypes[p.Type] {
			return nil, fmt.Errorf("invalid type %q for param %q in module %s: want string, ref, or select — see validParamTypes for what each one silently skips", p.Type, p.Name, s.ID)
		}
		if p.Type == "select" {
			// An empty dropdown cannot be answered: the form renders a <select>
			// with no <option>, so the user cannot pick anything and a required
			// param can never be satisfied — the run is unreachable from the UI.
			if len(p.Options) == 0 {
				return nil, fmt.Errorf("param %q in module %s is a select with no options: the form would render an empty dropdown nobody can answer", p.Name, s.ID)
			}
			// A default outside the options renders as a MISMATCH: the browser
			// shows the first option because none matches the value, while the
			// form submits the default — the user runs something other than what
			// the dropdown showed them.
			if p.Default != "" && !slices.Contains(p.Options, p.Default) {
				return nil, fmt.Errorf("param %q in module %s defaults to %q, which is not among its options %v: the dropdown would display one value and submit another", p.Name, s.ID, p.Default, p.Options)
			}
		} else if len(p.Options) > 0 {
			// Options are read only in the select branch, so these are dead
			// declarations — and the author plainly wanted a dropdown. Fixable
			// either way, which is why the message names both directions.
			return nil, fmt.Errorf("param %q in module %s declares options but is type %q, so they are ignored and no dropdown appears: set type = \"select\", or drop the options", p.Name, s.ID, p.Type)
		}
	}
	// subject_param(s) and file_param NAME params, so a typo here is not
	// cosmetic. applyDefaults has already folded the singular subject_param
	// into SubjectParams; the two spellings may not BOTH be declared, because
	// which one wins would be silent.
	// After applyDefaults' fold, a singular-only spec has SubjectParams ==
	// [SubjectParam]; anything else with both fields set means the author
	// declared both and one would silently lose.
	if s.SubjectParam != "" && (len(s.SubjectParams) != 1 || s.SubjectParams[0] != s.SubjectParam) {
		return nil, fmt.Errorf("module %s declares both subject_param and subject_params — use subject_params alone (the singular is shorthand for a one-element list)", s.ID)
	}
	subjectSeen := map[string]bool{}
	for _, name := range s.SubjectParams {
		if !declared[name] {
			return nil, fmt.Errorf("module %s lists %q in its subject params but declares no param by that name: the engine would stamp an EMPTY piece into every subject, collapsing distinct runs onto one report identity (retention keys on project+module+subject, so each run would evict the last)",
				s.ID, name)
		}
		// A repeated piece stamps the same value twice into every subject
		// ("HEAD · HEAD"): a different identity than the author meant, kept
		// forever in the report titles. Almost certainly a copy-paste slip.
		if subjectSeen[name] {
			return nil, fmt.Errorf("module %s lists %q twice in subject_params — each piece is stamped into the subject, so the value would appear twice in every title", s.ID, name)
		}
		subjectSeen[name] = true
	}
	if s.FileParam != "" {
		if !declared[s.FileParam] {
			return nil, fmt.Errorf("module %s sets file_param = %q but declares no param by that name: the card would offer a file picker for an input this module does not have",
				s.ID, s.FileParam)
		}
		// The picker writes a repo-relative PATH into the param. A `ref` param
		// would then be rev-parsed (resolveParams) and fail every run the
		// picker starts; a `select` could never hold an arbitrary path.
		for _, p := range s.Params {
			if p.Name == s.FileParam && p.Type != "string" {
				return nil, fmt.Errorf("module %s sets file_param = %q, but that param is type %q — the file picker writes a path, which only a string param can take", s.ID, s.FileParam, p.Type)
			}
		}
	}
	// subject_from is a two-value selector; anything else is a typo that would
	// silently fall back to the resolved value — for a ref param that means a
	// 40-char SHA in every title and a fresh history per run, the exact damage
	// this field exists to prevent. applyDefaults has already normalized ""
	// to "params", so any other value here is a real mistake.
	if s.SubjectFrom != "params" && s.SubjectFrom != "refs" {
		return nil, fmt.Errorf("module %s sets subject_from = %q; the only values are \"params\" (the resolved value, default) and \"refs\" (the display label)",
			s.ID, s.SubjectFrom)
	}
	if s.SubjectFrom == "refs" && len(s.SubjectParams) == 0 {
		return nil, fmt.Errorf("module %s sets subject_from = \"refs\" without a subject_param — there is no subject to stamp from either side", s.ID)
	}
	// A feed name is checked HERE, not at run time: resolveFeeds refuses an
	// unknown one only when a run starts, so a typo ("churnn") would pass the
	// loader and Validate and fail on the first Generate — unbilled, but far
	// from the line that caused it. The vocabulary is resolveFeeds' own.
	for _, f := range s.Feeds {
		if !validFeed(f) {
			return nil, fmt.Errorf("module %s declares an unknown feed %q: the feeds are churn, authorship, gitlog, diff, prior:<module-id> and sinceprior:<module-id>", s.ID, f)
		}
	}
	// A feed's contract includes the params it reads — see feedParams.
	for _, f := range s.Feeds {
		for _, need := range feedParams[f] {
			if !declared[need] {
				return nil, fmt.Errorf("module %s declares the %q feed, which reads the %q param, but no param named %q is declared — the feed would resolve an empty range and report no changes",
					s.ID, f, need, need)
			}
		}
	}
	return &s, nil
}

// add parses one spec into the base registry, stamping the layer it came from.
// A later layer shadowing an earlier one records what it replaced in Overrides,
// so the UI can say "replaces the built-in" rather than just "not a built-in".
// An id that is a case-variant of one already in the registry — a built-in's,
// or an earlier file's in the same global layer — is refused (caseVariant):
// for a global file that is a skip-and-log like any malformed spec; for a
// built-in it fails Load, since two shipped ids folding to one is a code bug.
func (r *Registry) add(b []byte, src string, origin OriginLayer) error {
	s, err := parseSpec(b)
	if err != nil {
		return fmt.Errorf("%s: %w", src, err)
	}
	if other := caseVariant(s.ID, r.specs); other != "" {
		return fmt.Errorf("%s: %w", src, errCaseVariant(s.ID, r.specs[other].Origin, other))
	}
	s.Origin = origin
	if origin != OriginBuiltin {
		s.Path = src // a real file; built-ins are embedded and keep ""
	}
	if prev, ok := r.specs[s.ID]; ok {
		s.Overrides = prev.Origin
	}
	r.specs[s.ID] = s
	return nil
}

// Reload re-reads the built-in and global layers — the same work Load does at
// startup — and swaps them in under the lock, keeping the hide/show overrides.
// It exists because the global overlay (~/.clew/modules) was otherwise read
// once per process: a module created, copied or edited there needed a
// relaunch to appear, which destroys in-flight runs and the activity log to
// notice one file. Per-project specs need no reload (ListFor re-globs them).
// A failure (a built-in that will not parse — a code bug, caught by
// specs_test) leaves the current registry untouched; a malformed GLOBAL file
// is skipped and logged exactly as at startup, so a typo cannot empty the
// sidebar. Runs already in flight keep the *Spec they resolved.
func (r *Registry) Reload() error {
	fresh, err := Load()
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.specs = fresh.specs
	r.mu.Unlock()
	return nil
}

// baseSpec is the locked read of one base-layer spec, for callers outside the
// list/get paths (the custom-module checker's shadow notes).
func (r *Registry) baseSpec(id string) (*Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.specs[id]
	return s, ok
}

// baseSnapshot is the locked copy of the base-layer map (pointers to the
// shared, parse-immutable specs) for a caller that needs the whole id set
// outside the lock — the project loader's case-variant check (GetFor) and the
// checker's. Released before any per-file work, so a Reload queued behind it
// is never waited on from inside a read (the checker's deadlock rule).
func (r *Registry) baseSnapshot() map[string]*Spec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]*Spec, len(r.specs))
	for id, s := range r.specs {
		out[id] = s
	}
	return out
}

// BuiltinTOML returns the embedded source of a built-in spec, for "Edit
// module…" on a built-in card: a built-in has no file to open, so the edit is
// a COPY of this into ~/.clew/modules/<id>.toml, where it overlays the
// built-in after Reload (⌘K → Reload modules) or the next launch. The file name is the id (specs_test pins the
// pairing), so an id that is not a built-in simply has no file.
func BuiltinTOML(id string) ([]byte, bool) {
	b, err := builtins.ReadFile("specs/" + id + ".toml")
	if err != nil {
		return nil, false
	}
	return b, true
}

// ReadOnlyTools is the default agent tool set — and the ENFORCED set for
// untrusted per-project specs (see loadProjectSpecs): read-only, no
// Bash/Write/Edit. Treated as immutable; never append to it.
var ReadOnlyTools = []string{"Read", "Grep", "Glob"}

func applyDefaults(s *Spec) {
	if s.Kind == "" {
		s.Kind = KindMarkdown
	}
	// A nameless spec would render a BLANK sidebar row and a blank default
	// report title. The id is the honest stand-in (and what the checker's
	// "no name" note tells the author the card shows).
	if strings.TrimSpace(s.Name) == "" {
		s.Name = s.ID
	}
	if len(s.AllowedTools) == 0 {
		s.AllowedTools = ReadOnlyTools // read-only by default
	}
	// An omitted param type means a plain string. Filled in here so parseSpec can
	// treat any remaining unrecognised value as a typo rather than having to
	// tolerate "" as a fourth legal spelling — the same reason every empty Kind is
	// resolved before validKind runs.
	// Same normalization for subject_from: "" is the default spelling of
	// "params", resolved here so parseSpec can reject anything else as a typo.
	if s.SubjectFrom == "" {
		s.SubjectFrom = "params"
	}
	// The singular subject_param is shorthand for a one-element list, folded
	// here so the engine and parseSpec read only SubjectParams. Folded ONLY
	// when the list is empty — both declared is a parseSpec error, and eating
	// the singular here would hide which spelling the author meant.
	if s.SubjectParam != "" && len(s.SubjectParams) == 0 {
		s.SubjectParams = []string{s.SubjectParam}
	}
	for i := range s.Params {
		if s.Params[i].Type == "" {
			s.Params[i].Type = "string"
		}
	}
	if len(s.Reports) == 0 {
		s.Reports = []ReportDecl{{ID: s.ID, Title: s.Name, Kind: s.Kind}}
	}
	for i := range s.Reports {
		if s.Reports[i].Kind == "" {
			s.Reports[i].Kind = s.Kind
		}
	}
}

// Bounds on the untrusted per-project spec read, mirroring the published-file
// pair (maxPublishedBytes/maxPublishedFiles in app_published.go) — the same
// threat with the same shape: files committed in a cloned repo, read on a hot
// path. This one is hotter, in fact: ListFor runs on every ListModules
// (refreshProject fires it on every run:done and head change) and GetFor on
// every run, so an unbounded ReadFile here pulls whatever a clone committed
// through memory once per refresh.
const (
	// maxSpecBytes caps one spec file, read via LimitReader so the cap bounds
	// the READ, not just what is kept — capping after os.ReadFile would spike
	// once per file per refresh. Generous: the largest built-in is ~3KB.
	maxSpecBytes = 64 * 1024
	// maxProjectSpecs caps how many spec files one repo can make every refresh
	// parse. Files are globbed in name order, so which ones survive the cap is
	// stable, not racy.
	maxProjectSpecs = 100
)

// ErrModulesDirEscapes is projectModulesDir's refusal: the repository's
// .clew/modules resolves outside the repository (a committed symlink), so
// neither the loader nor the checker reads it — the checker reports it.
var ErrModulesDirEscapes = errors.New(".clew/modules resolves outside the project")

// projectModulesDir is the ONE containment check for a repository's module
// directory, shared by loadProjectSpecs and CheckCustom. It returns the
// directory to glob, "" with a nil error when there is none, and
// ErrModulesDirEscapes (wrapped with the real path) when a link would lead out
// of the tree. Any other Lstat/EvalSymlinks failure is returned as is.
func projectModulesDir(projectDir string) (string, error) {
	modDir := filepath.Join(projectDir, ".clew", "modules")
	real, err := filepath.EvalSymlinks(modDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	root, err := filepath.EvalSymlinks(projectDir)
	if err != nil || !(real == root || strings.HasPrefix(real, root+string(os.PathSeparator))) {
		return "", fmt.Errorf("%w (%s)", ErrModulesDirEscapes, real)
	}
	return modDir, nil
}

// loadProjectSpecs parses TOML modules committed under <projectDir>/.clew/modules
// into a map by ID — a repo's own modules, shared with whoever clones it. It runs
// per list/run call (the project changes at runtime), and a malformed, unreadable,
// oversized, or over-the-count file is skipped and logged rather than breaking
// the whole set. base is the built-in + global layer the result merges over:
// a file whose id is a case-variant of an id there, or of an earlier project
// file's (files are taken by name, so the earlier one stands), is skipped and
// logged like a malformed one — see caseVariant. An EXACT match is the
// override the merge sites record in Overrides.
func loadProjectSpecs(projectDir string, base map[string]*Spec) map[string]*Spec {
	if projectDir == "" {
		return nil
	}
	// Containment first, like the published-reports read path: a cloned repo can
	// commit `.clew/modules -> /elsewhere` (or a symlinked `.clew`), and globbing
	// through it would read arbitrary *.toml files off this machine as specs.
	// Tools are clamped either way, so the exposure was small — but reading
	// outside the tree on the strength of a link the repo shipped is the wrong
	// default, and the write side (clewSubdir) already refuses it. Not found
	// is simply "no project modules"; a link out of the tree is logged and
	// treated the same. The check itself is projectModulesDir, shared with
	// CheckCustom so the Custom modules dialog can never validate a file this
	// loader refuses.
	modDir, err := projectModulesDir(projectDir)
	if err != nil {
		log.Printf("clew: skipping %s: %v", filepath.Join(projectDir, ".clew", "modules"), err)
		return nil
	}
	if modDir == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(modDir, "*.toml"))
	if len(files) == 0 {
		return nil
	}
	if len(files) > maxProjectSpecs {
		log.Printf("clew: %s has %d module specs; loading the first %d (by name) and skipping the rest",
			projectDir, len(files), maxProjectSpecs)
		files = files[:maxProjectSpecs]
	}
	out := map[string]*Spec{}
	for _, f := range files {
		b, err := readProjectSpec(f)
		if err != nil {
			log.Printf("clew: skipping unreadable project module %s: %v", f, err)
			continue
		}
		s, err := parseSpec(b)
		if err != nil {
			log.Printf("clew: skipping malformed project module %s: %v", f, err)
			continue
		}
		if other := caseVariant(s.ID, base); other != "" {
			log.Printf("clew: skipping project module %s: %v", f, errCaseVariant(s.ID, base[other].Origin, other))
			continue
		}
		if other := caseVariant(s.ID, out); other != "" {
			log.Printf("clew: skipping project module %s: %v", f, errCaseVariant(s.ID, OriginProject, other))
			continue
		}
		// These specs come from a cloned (untrusted) repo. Never let repo
		// content escalate the agent's tools: force the read-only set,
		// whatever the TOML declared. (The turn budget is not the spec's to
		// declare at ANY trust level — it is the engine's global limit — so
		// there is no turn clamp left to apply here.)
		s.AllowedTools = ReadOnlyTools
		// Origin is set here rather than left to the merge site so that every
		// path out of this function carries it — parseSpec already cleared any
		// value the TOML tried to claim. Overrides needs the base registry, so
		// the merge sites (ListFor/GetFor) fill that in.
		s.Origin = OriginProject
		s.Path = f
		out[s.ID] = s
	}
	return out
}

// readSpecBounded reads one spec file through the byte cap. A file past the cap
// is an ERROR, not a truncation: a spec cut mid-TOML would either fail to parse
// (fine, but with a misleading message) or — worse — parse to a spec missing
// the tables the author wrote, and run a half-prompt without anyone saying so.
// Refusing whole is the honest failure, and 64KB is 20× the largest built-in.
// readProjectSpec is readSpecBounded for a file the REPO shipped: the
// directory is containment-checked (projectModulesDir), but a per-file symlink
// inside it — `.clew/modules/x.toml -> ~/.clew/modules/private.toml`, or any
// TOML on the machine — would still be followed by os.Open, and its prompt
// would then show in View prompt and Dry run. Refused on Lstat, never
// followed; the checker (CheckCustom) reads through the same function, so the
// refusal shows up as a Problem row rather than a silent skip.
func readProjectSpec(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink — the loader does not follow a repository's symlinks (docs/invariants/02)", filepath.Base(path))
	}
	return readSpecBounded(path)
}

func readSpecBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSpecBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSpecBytes {
		return nil, fmt.Errorf("spec exceeds %dKB", maxSpecBytes/1024)
	}
	return b, nil
}

// sortSpecs orders specs for reading: by weight (unweighted last), then name,
// then id — a total order, so two modules that share a weight and a name (a
// repo's own "Overview" beside the built-in one, say) cannot swap places
// between two refreshes the way an unstable two-key sort let them. The UI
// groups them by category client-side.
func sortSpecs(specs []*Spec) {
	rank := func(s *Spec) int {
		if s.Weight == 0 {
			return 1 << 30
		}
		return s.Weight
	}
	sort.SliceStable(specs, func(i, j int) bool {
		if rank(specs[i]) != rank(specs[j]) {
			return rank(specs[i]) < rank(specs[j])
		}
		if specs[i].Name != specs[j].Name {
			return specs[i].Name < specs[j].Name
		}
		return specs[i].ID < specs[j].ID
	})
}

// List returns the base modules (built-ins + ~/.clew/modules overlay). Use
// ListFor to also include a project's own committed modules.
func (r *Registry) List() []*Spec { return r.ListFor("") }

// ListFor returns the modules available to a project: the base registry overlaid
// with the project's own <projectDir>/.clew/modules (a matching ID overrides the
// built-in / global spec). The user's hide/show overrides are applied to each
// result's Enabled. Elements are copies, so callers (and Wails' JSON marshal) can
// read Enabled without racing a concurrent SetEnabled; sub-slices
// (params/feeds/...) are immutable after parse, so the shallow copy is safe.
func (r *Registry) ListFor(projectDir string) []*Spec {
	r.mu.RLock()
	merged := make(map[string]*Spec, len(r.specs))
	for id, s := range r.specs {
		c := *s
		merged[id] = &c
	}
	overrides := make(map[string]bool, len(r.overrides))
	for k, v := range r.overrides {
		overrides[k] = v
	}
	r.mu.RUnlock()

	for id, s := range loadProjectSpecs(projectDir, merged) {
		c := *s
		// Project modules win over built-in / global — but record what was
		// displaced, so the UI can distinguish "this repo added a module" from
		// "this repo replaced the module you trust".
		if base, ok := merged[id]; ok {
			c.Overrides = base.Origin
		}
		merged[id] = &c
	}

	out := make([]*Spec, 0, len(merged))
	for id, s := range merged {
		if ov, ok := overrides[id]; ok {
			s.Enabled = ov
		}
		out = append(out, s)
	}
	sortSpecs(out)
	return out
}

// Get returns a base spec (built-in or ~/.clew/modules). Callers read fields
// fixed at parse time (prompt, tools, feeds, …); Enabled is not consulted here —
// List/ListFor apply the user's hide/show overrides. Use GetFor to resolve a
// module in a project's context.
func (r *Registry) Get(id string) (*Spec, error) {
	// Read under the lock even though `specs` is immutable after Load (see the
	// struct comment). GetFor takes it for the same read just below, and
	// two spellings of one access is how the unlocked one quietly becomes wrong the
	// day anything mutates the map. The lock is free here — uncontended RLock — so
	// consistency costs nothing.
	r.mu.RLock()
	s, ok := r.specs[id]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown module %q", id)
	}
	return s, nil
}

// GetFor resolves a module in a project's context: the project's own
// <projectDir>/.clew/modules spec wins over the base registry, so a repo can pin
// or override a module for everyone who clones it.
func (r *Registry) GetFor(projectDir, id string) (*Spec, error) {
	if projectDir != "" {
		// One snapshot serves both the loader's case-variant check and the
		// Overrides lookup, so the two read the same base state.
		base := r.baseSnapshot()
		if s, ok := loadProjectSpecs(projectDir, base)[id]; ok {
			// Same Overrides bookkeeping as ListFor: this is the spec the ENGINE
			// runs, and its origin is stamped onto every report it produces, so
			// it has to carry the full provenance and not just Origin. (loadProjectSpecs
			// returns a fresh map per call, so mutating s is safe — unlike Get,
			// which hands back the shared base-registry pointer.)
			if b, ok := base[id]; ok {
				s.Overrides = b.Origin
			}
			return s, nil
		}
	}
	return r.Get(id)
}

// SetEnabled records a hide/show override for a module ID, applied over its
// declared Enabled at list time. It accepts any ID — built-in, global, or
// per-project — so an override can be set for a project module the base registry
// has never seen (a stale override for a removed module is simply ignored).
func (r *Registry) SetEnabled(id string, enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.overrides == nil {
		r.overrides = map[string]bool{}
	}
	r.overrides[id] = enabled
}

// SetOverrides replaces the whole hide/show override set — used once at startup
// to seed it from config.json's module_overrides.
func (r *Registry) SetOverrides(m map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.overrides = make(map[string]bool, len(m))
	for k, v := range m {
		r.overrides[k] = v
	}
}
