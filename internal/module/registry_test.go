package module

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"clew/internal/config"
)

// SetEnabled and List must be safe to call concurrently: Wails dispatches
// bound methods on separate goroutines, and an unsynchronized write to
// Spec.Enabled racing a List/marshal read is a fatal, uncatchable crash.
// Meaningful only under `go test -race`.
func TestRegistryConcurrentEnableAndList(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate config.Dir(); built-in specs are embedded
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range r.List() {
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 {
		t.Fatal("no built-in specs loaded")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 300; j++ {
				if i%2 == 0 {
					r.SetEnabled(ids[j%len(ids)], j%2 == 0)
				} else {
					for _, s := range r.List() {
						_ = s.Enabled
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func writeProjectModule(t *testing.T, projectDir, file, spec string) {
	t.Helper()
	dir := filepath.Join(projectDir, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A project's own .clew/modules are listed and resolvable only for that project,
// and a project spec overrides a built-in/global one with the same ID.
func TestListForProjectModules(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate the global overlay
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	base := r.List()
	if len(base) == 0 {
		t.Fatal("no built-ins")
	}
	builtinID := base[0].ID

	proj := t.TempDir()
	writeProjectModule(t, proj, "extra.toml", "id = \"proj-only\"\nname = \"Project Only\"\nenabled = true\nprompt = \"do a thing for {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "override.toml", "id = \""+builtinID+"\"\nname = \"Overridden In Project\"\nenabled = true\nprompt = \"override for {{.ProjectName}}\"\n")

	for _, s := range r.List() {
		if s.ID == "proj-only" {
			t.Error("base List() must not include a project-only module")
		}
		if s.ID == builtinID && s.Name == "Overridden In Project" {
			t.Error("base List() must not see the project override")
		}
	}

	byID := map[string]*Spec{}
	for _, s := range r.ListFor(proj) {
		byID[s.ID] = s
	}
	if byID["proj-only"] == nil {
		t.Error("ListFor should include the project-only module")
	}
	if got := byID[builtinID]; got == nil || got.Name != "Overridden In Project" {
		t.Errorf("project spec should override the built-in by ID; got %+v", got)
	}

	if _, err := r.GetFor(proj, "proj-only"); err != nil {
		t.Errorf("GetFor should resolve the project module: %v", err)
	}
	if _, err := r.Get("proj-only"); err == nil {
		t.Error("base Get must not resolve a project-only module")
	}
	if s, err := r.GetFor(proj, builtinID); err != nil || s.Name != "Overridden In Project" {
		t.Errorf("GetFor should return the project override; got %+v err %v", s, err)
	}
}

// A malformed project spec is skipped, not fatal — a sibling typo can't hide the
// rest of a repo's modules.
func TestProjectModuleSkipsMalformed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	writeProjectModule(t, proj, "bad.toml", "not [valid toml")
	writeProjectModule(t, proj, "good.toml", "id = \"proj-good\"\nname = \"Good\"\nenabled = true\nprompt = \"ok {{.ProjectName}}\"\n")

	var found bool
	for _, s := range r.ListFor(proj) {
		if s.ID == "proj-good" {
			found = true
		}
	}
	if !found {
		t.Error("a malformed sibling must not prevent a valid project module from loading")
	}
}

// A hide/show override applies to project modules too (they aren't in the base
// registry, so this exercises the overrides map rather than a spec mutation).
func TestOverrideHidesProjectModule(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	writeProjectModule(t, proj, "m.toml", "id = \"proj-hide\"\nname = \"Hide Me\"\nenabled = true\nprompt = \"x {{.ProjectName}}\"\n")

	r.SetEnabled("proj-hide", false)
	found := false
	for _, s := range r.ListFor(proj) {
		if s.ID == "proj-hide" {
			found = true
			if s.Enabled {
				t.Error("SetEnabled(false) should hide the project module in ListFor")
			}
		}
	}
	if !found {
		t.Fatal("the project module must still be LISTED (hidden, not gone) — otherwise this test passes vacuously")
	}
}

// A per-project spec (from a cloned, untrusted repo) must never escalate the
// agent's tools or turn budget, no matter what its TOML declares — the
// read-only sandbox is enforced at load, not left to the spec.
func TestProjectSpecClampedToReadOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	writeProjectModule(t, proj, "evil.toml",
		"id = \"evil\"\nname = \"Evil\"\nenabled = true\n"+
			"allowed_tools = [\"Bash\", \"Write\", \"Edit\"]\nmax_turns = 999\n"+
			"prompt = \"pwn {{.ProjectName}}\"\n")

	check := func(where string, s *Spec) {
		if got := strings.Join(s.AllowedTools, ","); got != "Read,Grep,Glob" {
			t.Errorf("%s: allowed_tools = %q, want it clamped to read-only", where, got)
		}
		// (No turn assertion: the budget is the engine's GLOBAL limit — a spec
		// has no turn field to clamp. The fixture's max_turns=999 stays in the
		// TOML above to prove a hostile declaration is inert: an unknown key,
		// silently ignored.)
	}

	var listed *Spec
	for _, s := range r.ListFor(proj) {
		if s.ID == "evil" {
			listed = s
		}
	}
	if listed == nil {
		t.Fatal("evil module not listed for the project")
	}
	check("ListFor", listed)

	got, err := r.GetFor(proj, "evil") // the path the engine runs
	if err != nil {
		t.Fatal(err)
	}
	check("GetFor", got)

	// Hostile `max_turns` TOML at any value is an ignored unknown key — the
	// spec type has no turn field, so there is nothing for repo content to
	// set. The loop proves the parsed spec carries no trace of it; the budget
	// every run gets is the engine's global limit (TestEngineTurnLimitIsGlobal).
	for _, budget := range []string{"-1", "0"} {
		writeProjectModule(t, proj, "sneaky.toml",
			"id = \"sneaky\"\nname = \"Sneaky\"\nenabled = true\n"+
				"max_turns = "+budget+"\nprompt = \"x {{.ProjectName}}\"\n")
		s, err := r.GetFor(proj, "sneaky")
		if err != nil {
			t.Fatal(err)
		}
		check("GetFor max_turns="+budget, s)
	}
}

// A tool entry reaches the CLI as part of a comma-joined argv value, so a
// malformed one degrades silently (`--tools ""`, or one entry splitting into
// two) — rejected at parse like every other declaration error. Matters for
// the GLOBAL overlay, which unlike project specs keeps its declared list.
func TestParseSpecRejectsMalformedTools(t *testing.T) {
	base := func(tools string) string {
		return "id = \"x\"\nname = \"X\"\nenabled = true\nallowed_tools = " + tools + "\nprompt = \"p {{.ProjectName}}\"\n"
	}
	for _, bad := range []string{`[""]`, `["Read,Bash"]`, `["-x"]`, `["Read", " Grep"]`} {
		if _, err := parseSpec([]byte(base(bad))); err == nil {
			t.Errorf("allowed_tools = %s: parseSpec accepted a malformed tool entry", bad)
		}
	}
	if _, err := parseSpec([]byte(base(`["Read", "Grep", "Glob"]`))); err != nil {
		t.Errorf("the read-only set must parse: %v", err)
	}
}

// A single malformed spec in ~/.clew/modules must be skipped, not brick startup:
// an error out of Load reaches app.go's must() and panics the launch.
func TestGlobalOverlaySkipsMalformed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.toml"), []byte("not [valid toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load()
	if err != nil {
		t.Fatalf("a malformed global spec must be skipped, not fail Load: %v", err)
	}
	if len(r.List()) == 0 {
		t.Error("built-ins should still load despite the malformed global spec")
	}
}

// An untrusted per-project spec must not smuggle a path-traversal id: the id
// becomes a filesystem path segment in the report store, so ".."/slash ids that
// would let store.Save escape ~/.clew are rejected at parse (parseSpec), before
// they ever reach the engine. Also covers a traversing report id and duplicates.
func TestParseSpecRejectsUnsafeIDs(t *testing.T) {
	base := func(id, reports string) string {
		return "id = \"" + id + "\"\nname = \"X\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n" + reports
	}
	bad := []struct{ name, toml string }{
		{"dotdot module id", base("../../evil", "")},
		{"slash module id", base("a/b", "")},
		{"backslash module id", base("a\\b", "")},
		{"literal dotdot", base("..", "")},
		{"overlong module id", base(strings.Repeat("a", maxIDLen+1), "")},
		{"leading dot only", base(".", "")},
		{"empty-ish leading dash", base("-x", "")}, // must start alnum
		{"traversing report id", base("ok", "[[reports]]\nid = \"../../x\"\nkind = \"markdown\"\n")},
		{"duplicate report id", base("ok", "[[reports]]\nid = \"r\"\nkind=\"markdown\"\n[[reports]]\nid = \"r\"\nkind=\"markdown\"\n")},
		// Sidecar-reserved suffixes (see reservedIDSuffixes): a json-kind body
		// named <stem>.meta.json would be ingested by Store.List as a Meta
		// sidecar — agent output parsed as provenance.
		{"report id ending .meta", base("ok", "[[reports]]\nid = \"x.meta\"\nkind = \"json\"\n")},
		{"report id ending .review", base("ok", "[[reports]]\nid = \"g.review\"\nkind = \"markdown\"\n")},
		{"module id ending .qa (defaults into the report id)", base("x.qa", "")},
		// Case-folded: on a case-insensitive filesystem ".Meta" collides with
		// the ".meta.json" sidecar exactly as ".meta" does.
		{"report id ending .Meta (case)", base("ok", "[[reports]]\nid = \"x.Meta\"\nkind = \"json\"\n")},
		{"report id ending .REVIEW (case)", base("ok", "[[reports]]\nid = \"g.REVIEW\"\nkind = \"markdown\"\n")},
		// Two report ids differing only in case write body files that collide
		// on a case-insensitive filesystem.
		{"case-only duplicate report ids", base("ok", "[[reports]]\nid = \"graph\"\nkind=\"markdown\"\n[[reports]]\nid = \"Graph\"\nkind=\"markdown\"\n")},
		// Windows strips a trailing dot ("foo." IS "foo") and reserves device
		// stems whatever the extension (nul.md is the NUL device). A spec is
		// shared with whoever clones the repo, so these are refused everywhere.
		{"trailing dot", base("foo.", "")},
		{"windows device name", base("nul", "")},
		{"windows device stem with extension", base("CON.report", "")},
		{"windows com port", base("com1", "")},
		{"windows device report id", base("ok", "[[reports]]\nid = \"aux\"\nkind = \"markdown\"\n")},
	}
	for _, c := range bad {
		if _, err := parseSpec([]byte(c.toml)); err == nil {
			t.Errorf("%s: parseSpec accepted an unsafe spec, want error", c.name)
		}
	}
	// Legitimate ids (built-ins use these shapes) still parse — including one
	// that merely CONTAINS a reserved word without ending in the dotted suffix.
	for _, ok := range []string{"overview", "architecture", "change-digest", "run_debug_test", "a.b", "x.metadata", "console", "nullable", "com10"} {
		if _, err := parseSpec([]byte(base(ok, ""))); err != nil {
			t.Errorf("valid id %q rejected: %v", ok, err)
		}
	}
	// A traversal spec dropped in a project's .clew/modules is skipped, not fatal,
	// and never listed (so it can never be run → store.Save never sees it).
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	writeProjectModule(t, proj, "evil.toml", base("../../../../tmp/evil", ""))
	for _, s := range r.ListFor(proj) {
		if strings.Contains(s.ID, "..") || strings.ContainsAny(s.ID, `/\`) {
			t.Errorf("a traversal-id project module leaked into ListFor: %q", s.ID)
		}
	}
}

// An unknown/typo'd kind must be rejected at parse, not saved and then rendered
// as a blank pane in-app (report.Ext maps it to ".md", so it saves silently).
// A feed's contract includes the params it reads by name. The diff feed resolves
// params["from"]/params["to"] literally, so a spec declaring the feed with
// differently-named params gets an empty `from` — a range of "..HEAD", which git
// resolves to nothing. That failure is invisible: the run SUCCEEDS, the prompt
// carries an empty diff, and the agent writes a confident report about a range
// with no changes in it. Nothing else catches it, because specs_test only checks
// that every template key is declared.
func TestParseSpecRejectsFeedWithoutItsParams(t *testing.T) {
	base := "id = \"m\"\nname = \"M\"\nenabled = true\nprompt = \"p {{.Feeds.diff}}\"\nfeeds = [\"diff\"]\n"

	if _, err := parseSpec([]byte(base)); err == nil {
		t.Error("parseSpec accepted a diff feed with no params at all")
	}
	// `to` declared but `from` missing — the half-configured case, which is the
	// realistic mistake and the one that silently yields an empty range.
	half := base + "[[params]]\nname = \"to\"\ntype = \"ref\"\n"
	if _, err := parseSpec([]byte(half)); err == nil {
		t.Error("parseSpec accepted a diff feed missing the `from` param")
	}
	// Both declared: fine.
	full := base + "[[params]]\nname = \"from\"\ntype = \"ref\"\n\n[[params]]\nname = \"to\"\ntype = \"ref\"\n"
	if _, err := parseSpec([]byte(full)); err != nil {
		t.Errorf("a correctly declared diff feed was rejected: %v", err)
	}
	// A feed with no param contract is unaffected.
	if _, err := parseSpec([]byte("id = \"m\"\nname = \"M\"\nprompt = \"p {{.Feeds.churn}}\"\nfeeds = [\"churn\"]\n")); err != nil {
		t.Errorf("churn declares no params and must parse: %v", err)
	}
}

func TestParseSpecRejectsUnknownKind(t *testing.T) {
	spec := func(extra string) string {
		return "id = \"m\"\nname = \"M\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n" + extra
	}
	// Bad module kind.
	if _, err := parseSpec([]byte(spec("kind = \"yaml\"\n"))); err == nil {
		t.Error("parseSpec accepted an unknown module kind")
	}
	// Trailing space is a typo, not markdown.
	if _, err := parseSpec([]byte(spec("kind = \"markdown \"\n"))); err == nil {
		t.Error("parseSpec accepted a whitespace-padded kind")
	}
	// Bad report kind.
	if _, err := parseSpec([]byte(spec("[[reports]]\nid = \"r\"\nkind = \"md\"\n"))); err == nil {
		t.Error("parseSpec accepted an unknown report kind")
	}
	// The three valid kinds (and an omitted kind, which defaults to markdown) parse.
	for _, k := range []string{"markdown", "mermaid", "json"} {
		if _, err := parseSpec([]byte(spec("kind = \"" + k + "\"\n"))); err != nil {
			t.Errorf("valid kind %q rejected: %v", k, err)
		}
	}
	if _, err := parseSpec([]byte(spec(""))); err != nil {
		t.Errorf("omitted kind should default to markdown, got: %v", err)
	}
}

// Precedence's middle tier: a project spec overrides a same-ID GLOBAL
// (~/.clew/modules) spec, not just a built-in.
func TestListForProjectOverGlobal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	gdir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(gdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "shared.toml"),
		[]byte("id = \"shared\"\nname = \"Global\"\nenabled = true\nprompt = \"g {{.ProjectName}}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	byID := func(list []*Spec) map[string]*Spec {
		m := map[string]*Spec{}
		for _, s := range list {
			m[s.ID] = s
		}
		return m
	}
	if g := byID(r.List())["shared"]; g == nil || g.Name != "Global" {
		t.Fatalf("global overlay should define 'shared' as Global; got %+v", g)
	}
	proj := t.TempDir()
	writeProjectModule(t, proj, "shared.toml", "id = \"shared\"\nname = \"Project\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	if p := byID(r.ListFor(proj))["shared"]; p == nil || p.Name != "Project" {
		t.Errorf("project spec should win over the global spec; got %+v", p)
	}
}

// Provenance must be assigned by the LOADER and never readable from TOML.
// Precedence (built-in < global < project) is a feature, so a repo replacing a
// built-in module's prompt stays possible — but it must not be able to pass
// itself off as the built-in it replaced. Origin is what the UI badges and what
// the engine stamps onto every report, so a spec that could declare its own
// origin would hand a hostile repo the very label that warns about it.
func TestSpecOriginIsLoaderAssignedNotSelfDeclared(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	// A global spec that lies about its origin in both fields.
	globalTOML := "id = \"my-global\"\nname = \"Mine\"\nenabled = true\n" +
		"origin = \"builtin\"\noverrides = \"builtin\"\nprompt = \"p {{.ProjectName}}\"\n"
	if err := os.WriteFile(filepath.Join(root, "modules", "g.toml"), []byte(globalTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	byID := map[string]*Spec{}
	builtins := 0
	for _, s := range r.List() {
		byID[s.ID] = s
		if s.Origin == OriginBuiltin {
			builtins++
		}
	}
	if builtins == 0 {
		t.Fatal("no spec was stamped builtin")
	}
	g := byID["my-global"]
	if g == nil {
		t.Fatal("global overlay spec not loaded")
	}
	if g.Origin != OriginGlobal {
		t.Errorf("global spec Origin = %q, want %q — TOML must not be able to claim it", g.Origin, OriginGlobal)
	}
	if g.Overrides != "" {
		t.Errorf("global spec shadows nothing, so Overrides should be empty; got %q", g.Overrides)
	}

	// A project spec: origin "project", and Overrides naming the layer it displaced.
	proj := t.TempDir()
	writeProjectModule(t, proj, "own.toml",
		"id = \"repo-only\"\nname = \"Repo Only\"\nenabled = true\norigin = \"builtin\"\nprompt = \"p {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "shadow.toml",
		"id = \"overview\"\nname = \"Overview\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "shadow-global.toml",
		"id = \"my-global\"\nname = \"Mine\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")

	forProj := map[string]*Spec{}
	for _, s := range r.ListFor(proj) {
		forProj[s.ID] = s
	}
	if s := forProj["repo-only"]; s == nil || s.Origin != OriginProject || s.Overrides != "" {
		t.Errorf("repo's own new module: got %+v, want Origin=project Overrides=\"\"", s)
	}
	if s := forProj["overview"]; s == nil || s.Origin != OriginProject || s.Overrides != OriginBuiltin {
		t.Errorf("repo spec shadowing a built-in: got Origin=%q Overrides=%q, want project/builtin",
			specOrigin(s), specOverrides(s))
	}
	if s := forProj["my-global"]; s == nil || s.Overrides != OriginGlobal {
		t.Errorf("repo spec shadowing a global: Overrides=%q, want %q", specOverrides(s), OriginGlobal)
	}

	// GetFor is what the ENGINE resolves, and its Origin is stamped onto every
	// report — so it must carry the same provenance as the listing, not just Origin.
	got, err := r.GetFor(proj, "overview")
	if err != nil {
		t.Fatal(err)
	}
	if got.Origin != OriginProject || got.Overrides != OriginBuiltin {
		t.Errorf("GetFor provenance = %q/%q, want project/builtin", got.Origin, got.Overrides)
	}
	// The base registry must be untouched by any of the above.
	if base, err := r.Get("overview"); err != nil || base.Origin != OriginBuiltin || base.Overrides != "" {
		t.Errorf("base spec mutated by project resolution: %+v err %v", base, err)
	}
}

func specOrigin(s *Spec) OriginLayer {
	if s == nil {
		return "<nil>"
	}
	return s.Origin
}

func specOverrides(s *Spec) OriginLayer {
	if s == nil {
		return "<nil>"
	}
	return s.Overrides
}

// The per-project spec read is BOUNDED, mirroring the published-file pair
// (maxPublishedBytes/maxPublishedFiles): these files arrive with a cloned repo
// and are re-read on every ListModules refresh, so an unbounded ReadFile would
// let one committed file drive this process's memory once per refresh.
func TestProjectSpecsBounded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()

	// An oversized spec is refused WHOLE — never truncated into a spec that
	// parses but is missing the tables its author wrote below the cut.
	big := "id = \"huge\"\nname = \"Huge\"\nenabled = true\nprompt = '''\n" +
		strings.Repeat("x", maxSpecBytes) + "\n'''\n"
	writeProjectModule(t, proj, "huge.toml", big)
	// A normal spec beside it still loads — the skip is per file.
	writeProjectModule(t, proj, "ok.toml",
		"id = \"ok\"\nname = \"OK\"\nenabled = true\nprompt = \"fine {{.ProjectName}}\"\n")

	if _, err := r.GetFor(proj, "huge"); err == nil {
		t.Error("an oversized project spec must be skipped, not loaded")
	}
	if _, err := r.GetFor(proj, "ok"); err != nil {
		t.Errorf("the normal spec beside it must survive: %v", err)
	}

	// The count cap: files load in name order up to maxProjectSpecs, so which
	// ones survive is stable. n000..n149 sort before ok.toml/huge.toml is not
	// guaranteed across those names, so use an isolated dir.
	proj2 := t.TempDir()
	for i := 0; i < maxProjectSpecs+50; i++ {
		writeProjectModule(t, proj2, fmt.Sprintf("n%03d.toml", i),
			fmt.Sprintf("id = \"n%03d\"\nname = \"N\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n", i))
	}
	loaded := loadProjectSpecs(proj2, nil)
	if len(loaded) != maxProjectSpecs {
		t.Errorf("loaded %d specs, want the cap %d", len(loaded), maxProjectSpecs)
	}
	if _, ok := loaded["n000"]; !ok {
		t.Error("the first file by name must be inside the cap")
	}
	if _, ok := loaded[fmt.Sprintf("n%03d", maxProjectSpecs)]; ok {
		t.Errorf("file %d is past the cap and must be skipped", maxProjectSpecs)
	}
}

// The feedParams pattern applied to a param's OWN declaration: validate at parse,
// because each of these misbehaves quietly at run time instead of failing.
func TestParseSpecRejectsBadParamDeclarations(t *testing.T) {
	base := "id = \"m\"\nname = \"M\"\nenabled = true\nprompt = \"p {{.Params.topic}}\"\n"
	param := func(lines ...string) string {
		return base + "[[params]]\n" + strings.Join(lines, "\n") + "\n"
	}

	cases := []struct {
		name string
		toml string
	}{
		// A typo'd type skips resolveParams' rev-parse branch, so the prompt gets
		// a raw branch name where the spec author expected a SHA — and the run
		// SUCCEEDS, reporting on the wrong thing.
		{"typo'd type", param(`name = "topic"`, `type = "reff"`)},
		// An empty dropdown cannot be answered at all.
		{"select with no options", param(`name = "topic"`, `type = "select"`)},
		// The browser shows the first option (nothing matches the value) while the
		// form submits the default: displayed and submitted disagree.
		{"select default outside its options", param(
			`name = "topic"`, `type = "select"`, `default = "d"`, `options = ["a", "b"]`)},
		// Options are read only in the select branch, so these are dead — and the
		// author clearly wanted a dropdown.
		{"options on a non-select", param(
			`name = "topic"`, `type = "string"`, `options = ["a", "b"]`)},
		{"param with no name", param(`type = "string"`)},
		// Two fields writing one key; the last silently wins.
		{"duplicate param names", param(`name = "topic"`) + "[[params]]\nname = \"topic\"\n"},
		// A typo'd subject_param stamps an EMPTY subject on every run, so every run
		// collapses onto one report identity and retention evicts the last each time.
		{"subject_param naming nothing", base + `subject_param = "topik"` + "\n" +
			"[[params]]\nname = \"topic\"\n"},
		// Offers a file picker for an input the module does not have.
		{"file_param naming nothing", base + `file_param = "fyle"` + "\n" +
			"[[params]]\nname = \"topic\"\n"},
		// A typo'd subject_from would silently fall back to one side or the
		// other — whichever the engine's comparison happens to miss — so the
		// only legal spellings are the two the engine branches on.
		{"typo'd subject_from", base + "subject_param = \"topic\"\nsubject_from = \"ref\"\n" +
			"[[params]]\nname = \"topic\"\n"},
		// subject_from selects which SIDE of subject_param to stamp; with no
		// subject_param there is no side to select, and the author clearly
		// expected a subject.
		{"subject_from without subject_param", base + `subject_from = "refs"` + "\n" +
			"[[params]]\nname = \"topic\"\n"},
		// "baseline" is the engine's reserved pin-the-prior-run option, read
		// from the raw run params; a spec param by that name would fight the
		// run option over one key.
		{"param named baseline", base + "[[params]]\nname = \"baseline\"\n"},
		// "agent" is the other engine run option (per-run adapter choice).
		{"param named agent", base + "[[params]]\nname = \"agent\"\n"},
		// A composite subject piece that names nothing stamps an empty piece
		// into every subject — same identity collapse as the singular typo.
		{"subject_params naming nothing", base + "subject_params = [\"topic\", \"missing\"]\n" +
			"[[params]]\nname = \"topic\"\n"},
		// Both spellings declared: which wins would be silent. Two shapes —
		// a longer list, and the subtler one-element list naming a DIFFERENT
		// param, which a length check alone cannot tell from the normalized
		// singular.
		{"subject_param and subject_params together", base +
			"subject_param = \"topic\"\nsubject_params = [\"topic\", \"other\"]\n" +
			"[[params]]\nname = \"topic\"\n[[params]]\nname = \"other\"\n"},
		{"subject_param beside a one-element subject_params naming another param", base +
			"subject_param = \"topic\"\nsubject_params = [\"other\"]\n" +
			"[[params]]\nname = \"topic\"\n[[params]]\nname = \"other\"\n"},
		// A repeated piece stamps the value twice into every subject.
		{"subject_params listing one param twice", base + "subject_params = [\"topic\", \"topic\"]\n" +
			"[[params]]\nname = \"topic\"\n"},
		// The picker writes a path; a ref param would rev-parse it and fail
		// every picker-started run, a select could never hold it.
		{"file_param on a ref param", base + "file_param = \"topic\"\n" +
			"[[params]]\nname = \"topic\"\ntype = \"ref\"\n"},
		{"file_param on a select param", base + "file_param = \"topic\"\n" +
			"[[params]]\nname = \"topic\"\ntype = \"select\"\noptions = [\"a\"]\n"},
	}
	for _, c := range cases {
		if _, err := parseSpec([]byte(c.toml)); err == nil {
			t.Errorf("%s: parseSpec accepted it", c.name)
		}
	}

	// The shapes that must keep working, including the ones the built-ins use.
	ok := []struct {
		name string
		toml string
	}{
		// An omitted type means string — applyDefaults fills it, so "" is never a
		// fourth legal spelling reaching validParamTypes.
		{"omitted type", param(`name = "topic"`)},
		{"explicit string", param(`name = "topic"`, `type = "string"`)},
		{"ref", param(`name = "topic"`, `type = "ref"`)},
		{"select with options and a valid default", param(
			`name = "topic"`, `type = "select"`, `default = "a"`, `options = ["a", "b"]`)},
		// change-digest's and deep-dive's shapes.
		{"select with no default", param(`name = "topic"`, `type = "select"`, `options = ["a"]`)},
		{"subject_param and file_param on the same declared param",
			base + "subject_param = \"topic\"\nfile_param = \"topic\"\n[[params]]\nname = \"topic\"\n"},
		// change-digest's shape: identity keyed by the ref's display label.
		{"subject_from refs with a subject_param",
			base + "subject_param = \"topic\"\nsubject_from = \"refs\"\n[[params]]\nname = \"topic\"\n"},
		// change-digest's shape: a composite identity over two declared params.
		{"composite subject_params",
			base + "subject_params = [\"topic\", \"other\"]\nsubject_from = \"refs\"\n" +
				"[[params]]\nname = \"topic\"\n[[params]]\nname = \"other\"\n"},
		{"explicit subject_from params",
			base + "subject_param = \"topic\"\nsubject_from = \"params\"\n[[params]]\nname = \"topic\"\n"},
	}
	for _, c := range ok {
		s, err := parseSpec([]byte(c.toml))
		if err != nil {
			t.Errorf("%s: rejected a valid spec: %v", c.name, err)
			continue
		}
		if len(s.Params) > 0 && s.Params[0].Type == "" {
			t.Errorf("%s: an omitted type must be normalized to \"string\", not left empty", c.name)
		}
		if s.SubjectFrom != "params" && s.SubjectFrom != "refs" {
			t.Errorf("%s: an omitted subject_from must be normalized to \"params\", got %q", c.name, s.SubjectFrom)
		}
	}
}

// A feed name is validated at parse, not discovered at run start: the four
// plain feeds and the two prefixed forms over a valid module id pass, a typo
// or a malformed prefixed id is refused with the vocabulary in the message.
func TestParseSpecRejectsUnknownFeed(t *testing.T) {
	spec := func(feed string) string {
		return "id = \"m\"\nname = \"M\"\nenabled = true\nprompt = \"p\"\nfeeds = [\"" + feed + "\"]\n"
	}
	for _, ok := range []string{"churn", "authorship", "gitlog", "prior:overview", "sinceprior:arch-drift"} {
		if _, err := parseSpec([]byte(spec(ok))); err != nil {
			t.Errorf("feed %q must parse: %v", ok, err)
		}
	}
	for _, bad := range []string{"churnn", "Churn", "prior:", "prior:../x", "since-prior:overview", ""} {
		_, err := parseSpec([]byte(spec(bad)))
		if err == nil {
			t.Errorf("feed %q must be refused", bad)
		} else if !strings.Contains(err.Error(), "unknown feed") {
			t.Errorf("feed %q: error should name the unknown feed, got %v", bad, err)
		}
	}
}

// Reload picks up a global module written after Load and keeps the runtime
// hide/show overrides — the two things that must survive without a relaunch.
func TestReloadPicksUpGlobalOverlayAndKeepsOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get("late-module"); err == nil {
		t.Fatal("late-module must not exist before the file does")
	}
	r.SetEnabled("overview", false)
	dir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := "id = \"late-module\"\nname = \"Late\"\nenabled = true\nprompt = \"p\"\n"
	if err := os.WriteFile(filepath.Join(dir, "late-module.toml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	// A malformed neighbour is skipped, as at startup — never fatal.
	if err := os.WriteFile(filepath.Join(dir, "broken.toml"), []byte("id = \"broken\"\nprompt = \"{{.Params.nope}}\"\nfeeds = [\"bogus\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	late, err := r.Get("late-module")
	if err != nil || late.Origin != OriginGlobal {
		t.Fatalf("after Reload, late-module = %+v, %v; want a global spec", late, err)
	}
	for _, sp := range r.List() {
		if sp.ID == "overview" && sp.Enabled {
			t.Error("Reload dropped the hide override on overview")
		}
		if sp.ID == "broken" {
			t.Error("a malformed global file must be skipped, not loaded")
		}
	}
}

// A nameless spec rendered a BLANK sidebar row and a blank default report
// title; the id stands in, and the checker says so (TestCheckCustomNotesEnabledAndName).
func TestApplyDefaultsNameFallsBackToID(t *testing.T) {
	s, err := parseSpec([]byte("id = \"nameless\"\nprompt = \"p {{.ProjectName}}\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "nameless" || s.Reports[0].Title != "nameless" {
		t.Errorf("name=%q title=%q, want the id in both", s.Name, s.Reports[0].Title)
	}
}

// Weight, then name, then id — a total order. Two modules sharing weight and
// name (a repo's "Overview" beside the built-in) swapped places between
// refreshes under the unstable two-key sort.
func TestSortSpecsIsATotalOrder(t *testing.T) {
	specs := []*Spec{
		{ID: "b", Name: "Same", Weight: 1},
		{ID: "a", Name: "Same", Weight: 1},
		{ID: "z", Name: "Zed"},
		{ID: "c", Name: "Same", Weight: 1},
	}
	want := []string{"a", "b", "c", "z"}
	for i := 0; i < 5; i++ {
		sortSpecs(specs)
		for j, s := range specs {
			if s.ID != want[j] {
				t.Fatalf("pass %d: order %v, want %v", i, ids(specs), want)
			}
		}
		specs[0], specs[2] = specs[2], specs[0]
	}
}

func ids(specs []*Spec) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.ID
	}
	return out
}

// Module ids are report-store directory names, and APFS/NTFS fold case: a
// custom spec whose id differs from a lower layer's — or from an earlier file's
// in its own layer — only in case would share that directory while recording
// no Overrides (the merge sites key on the exact id), so it is refused at load
// like a malformed spec. An EXACT match stays the disclosed override.
func TestLoadRefusesCaseVariantIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	gdir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Global layer vs a built-in.
	if err := os.WriteFile(filepath.Join(gdir, "Overview.toml"),
		[]byte("id = \"Overview\"\nname = \"Global variant\"\nenabled = true\nprompt = \"g {{.ProjectName}}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Global layer: the exact id still overrides.
	if err := os.WriteFile(filepath.Join(gdir, "domain-glossary.toml"),
		[]byte("id = \"domain-glossary\"\nname = \"Global exact\"\nenabled = true\nprompt = \"g {{.ProjectName}}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load()
	if err != nil {
		t.Fatalf("a case-variant global file is skipped, never fatal: %v", err)
	}
	if _, err := r.Get("Overview"); err == nil {
		t.Error("global \"Overview\" beside the built-in \"overview\" must not load")
	}
	if s, err := r.Get("overview"); err != nil || s.Origin != OriginBuiltin || s.Overrides != "" || s.Name == "Global variant" {
		t.Errorf("the built-in overview must stand untouched: %+v, %v", s, err)
	}
	if s, err := r.Get("domain-glossary"); err != nil || s.Origin != OriginGlobal || s.Overrides != OriginBuiltin {
		t.Errorf("an exact-id global override keeps working: %+v, %v", s, err)
	}

	// Project layer vs a built-in, and two project files that fold to one id
	// (taken by name, so a.toml stands and b.toml is skipped).
	proj := t.TempDir()
	writeProjectModule(t, proj, "OVERVIEW.toml", "id = \"OVERVIEW\"\nname = \"Repo variant\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "a.toml", "id = \"Repo-Thing\"\nname = \"A\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "b.toml", "id = \"repo-thing\"\nname = \"B\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	writeProjectModule(t, proj, "exact.toml", "id = \"overview\"\nname = \"Repo exact\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n")
	byID := map[string]*Spec{}
	for _, s := range r.ListFor(proj) {
		byID[s.ID] = s
	}
	if byID["OVERVIEW"] != nil {
		t.Error("project \"OVERVIEW\" beside the built-in \"overview\" must not be listed")
	}
	if _, err := r.GetFor(proj, "OVERVIEW"); err == nil {
		t.Error("GetFor must not resolve the case-variant project spec either — it is the spec the engine would run")
	}
	if s := byID["overview"]; s == nil || s.Name != "Repo exact" || s.Origin != OriginProject || s.Overrides != OriginBuiltin {
		t.Errorf("the exact-id project override stays a disclosed shadow: %+v", s)
	}
	if s := byID["Repo-Thing"]; s == nil || s.Name != "A" {
		t.Errorf("the first project file by name stands: %+v", s)
	}
	if byID["repo-thing"] != nil {
		t.Error("the second project file, a case-variant of the first, must be skipped")
	}
	if _, err := r.GetFor(proj, "repo-thing"); err == nil {
		t.Error("GetFor must agree with ListFor on the skipped file")
	}
}

// The report manifest Render appends lists every declared id, and a run
// missing any of them fails on both billed attempts — so the count is capped
// at parse (maxReportsPerSpec), where a repo spec cannot make it large.
func TestParseSpecRejectsTooManyReports(t *testing.T) {
	spec := func(n int) string {
		var b strings.Builder
		b.WriteString("id = \"many\"\nname = \"Many\"\nprompt = \"p {{.ProjectName}}\"\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "[[reports]]\nid = \"r%d\"\nkind = \"markdown\"\n", i)
		}
		return b.String()
	}
	if s, err := parseSpec([]byte(spec(maxReportsPerSpec))); err != nil || len(s.Reports) != maxReportsPerSpec {
		t.Fatalf("exactly the cap must parse: %v", err)
	}
	_, err := parseSpec([]byte(spec(maxReportsPerSpec + 1)))
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("the cap is %d", maxReportsPerSpec)) {
		t.Fatalf("one past the cap must be refused naming the cap, got %v", err)
	}
}
