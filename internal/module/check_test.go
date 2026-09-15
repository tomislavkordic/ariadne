package module

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeSpec(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func findCheck(t *testing.T, checks []Check, base string) Check {
	t.Helper()
	for _, c := range checks {
		if filepath.Base(c.File) == base {
			return c
		}
	}
	t.Fatalf("no check for %s in %+v", base, checks)
	return Check{}
}

func hasSubstr(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestCheckCustomReportsWhatTheLoaderOnlyLogs pins the reason this exists: each
// way a custom module can silently fail to appear (bad TOML, an undeclared
// template key) comes back as a Problem naming the file, and the facts an author
// tends to miss (shadowing, the repo tool clamp) come back as Notes on a file
// that is otherwise OK.
func TestCheckCustomReportsWhatTheLoaderOnlyLogs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".clew", "modules")
	proj := t.TempDir()
	pmods := filepath.Join(proj, ".clew", "modules")

	writeSpec(t, global, "good.toml", `
id = "good"
name = "Good"
category = "Practices"
weight = 5
prompt = "Describe {{.ProjectName}} using {{.Params.topic}} and {{.Feeds.churn}}."
feeds = ["churn"]
[[params]]
name = "topic"
`)
	writeSpec(t, global, "broken.toml", "id = \"broken\"\nprompt = \"x\nname = ")
	writeSpec(t, global, "undeclared.toml", `
id = "undeclared"
name = "Undeclared"
prompt = "Uses {{.Params.nope}}"
`)
	// A global file over a built-in id: the registry merges it at Load, so the
	// check must recognise the shadow from the merged entry's Overrides.
	writeSpec(t, global, "overview.toml", `
id = "overview"
name = "My overview"
category = "Start here"
weight = 1
prompt = "Overview of {{.ProjectName}}"
`)
	// A repo module widening its tools: loads, but clamped — a Note, not a Problem.
	writeSpec(t, pmods, "wide.toml", `
id = "wide"
name = "Wide"
prompt = "Run things on {{.ProjectName}}"
allowed_tools = ["Read", "Bash"]
`)
	// A repo module shadowing a GLOBAL one.
	writeSpec(t, pmods, "good.toml", `
id = "good"
name = "Repo good"
category = "Practices"
weight = 5
prompt = "Repo version of {{.ProjectName}}"
`)

	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	checks := r.CheckCustom(proj)
	if len(checks) != 6 {
		t.Fatalf("got %d checks, want 6: %+v", len(checks), checks)
	}

	good := findCheck(t, checks, "good.toml")
	if !good.OK || good.ID != "good" || good.Layer != OriginGlobal || len(good.Problems) != 0 {
		t.Errorf("good.toml: %+v", good)
	}
	broken := findCheck(t, checks, "broken.toml")
	if broken.OK || broken.ID != "" || !hasSubstr(broken.Problems, "does not parse") {
		t.Errorf("broken.toml should fail to parse: %+v", broken)
	}
	undeclared := findCheck(t, checks, "undeclared.toml")
	if undeclared.OK || !hasSubstr(undeclared.Problems, "does not render") || !hasSubstr(undeclared.Problems, "nope") {
		t.Errorf("undeclared.toml should fail to render, naming the key: %+v", undeclared)
	}
	shadow := findCheck(t, checks, "overview.toml")
	if !shadow.OK || !hasSubstr(shadow.Notes, "replaces the builtin module") {
		t.Errorf("overview.toml should be OK with a shadowing note: %+v", shadow)
	}
	wide := findCheck(t, checks, "wide.toml")
	if !wide.OK || wide.Layer != OriginProject || !hasSubstr(wide.Notes, "clamped") || !hasSubstr(wide.Notes, "no category") {
		t.Errorf("wide.toml should be OK with clamp + category notes: %+v", wide)
	}
	// The second good.toml is the PROJECT one; find it by layer.
	var repoGood *Check
	for i := range checks {
		if checks[i].ID == "good" && checks[i].Layer == OriginProject {
			repoGood = &checks[i]
		}
	}
	if repoGood == nil || !repoGood.OK || !hasSubstr(repoGood.Notes, "replaces the global module") {
		t.Errorf("repo good.toml should note that it shadows the global module: %+v", repoGood)
	}
}

func TestCheckCustomFlagsDuplicateIDsAndTheProjectCap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := t.TempDir()
	pmods := filepath.Join(proj, ".clew", "modules")
	writeSpec(t, pmods, "a.toml", "id = \"same\"\nname = \"A\"\nprompt = \"a\"\n")
	writeSpec(t, pmods, "b.toml", "id = \"same\"\nname = \"B\"\nprompt = \"b\"\n")

	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	checks := r.CheckCustom(proj)
	a, b := findCheck(t, checks, "a.toml"), findCheck(t, checks, "b.toml")
	if !a.OK {
		t.Errorf("the first file with an id is fine: %+v", a)
	}
	if b.OK || !hasSubstr(b.Problems, "duplicate id") || !hasSubstr(b.Problems, "a.toml") {
		t.Errorf("the second file should be flagged as a duplicate of a.toml: %+v", b)
	}

	// Past the cap: the loader takes the first maxProjectSpecs by name and drops
	// the rest — those must be REPORTED as dropped, not validated as if loaded.
	for i := 0; i < maxProjectSpecs; i++ {
		writeSpec(t, pmods, fmt.Sprintf("m%03d.toml", i),
			fmt.Sprintf("id = \"m%d\"\nname = \"M\"\nprompt = \"p\"\n", i))
	}
	checks = r.CheckCustom(proj)
	dropped := 0
	for _, c := range checks {
		if hasSubstr(c.Problems, "beyond the") {
			dropped++
			// The contract is [] for both lists on every row; a nil Notes
			// would serialise as null.
			if c.Notes == nil {
				t.Errorf("a beyond-the-cap row has nil Notes: %+v", c)
			}
		}
	}
	// 102 files total (a, b, m000..m099); a and b sort before "m", so the last
	// two m-files fall past the cap.
	if dropped != 2 {
		t.Errorf("want 2 files reported as beyond the cap, got %d", dropped)
	}
	// No project dir: only the (empty) global layer, and never nil.
	if got := r.CheckCustom(""); got == nil || len(got) != 0 {
		t.Errorf("no project + no global modules should be an empty, non-nil slice: %v", got)
	}
}

// A repository whose .clew/modules is a symlink out of the tree: the loader
// refuses it (invariant 02), so the checker must report ONE refusal rather
// than validate the linked files as if they loaded.
func TestCheckCustomRefusesEscapingModulesDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := t.TempDir()
	outside := t.TempDir()
	writeSpec(t, outside, "sneaky.toml", "id = \"sneaky\"\nname = \"S\"\nenabled = true\nprompt = \"p\"\n")
	if err := os.MkdirAll(filepath.Join(proj, ".clew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(proj, ".clew", "modules")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var projRows []Check
	for _, c := range r.CheckCustom(proj) {
		if c.Layer == OriginProject {
			projRows = append(projRows, c)
		}
	}
	if len(projRows) != 1 || projRows[0].OK || len(projRows[0].Problems) != 1 ||
		!strings.Contains(projRows[0].Problems[0], "outside the repository") {
		t.Fatalf("want one refusal row for the escaping directory, got %+v", projRows)
	}
	if _, err := r.GetFor(proj, "sneaky"); err == nil {
		t.Error("the loader must not resolve a module from the escaping directory")
	}
	if r.CheckedFiles(proj)[filepath.Join(outside, "sneaky.toml")] {
		t.Error("CheckedFiles must not list a file the loader refuses")
	}
	// The refusal row is about the DIRECTORY; it is not a file to open.
	if r.CheckedFiles(proj)[projRows[0].File] {
		t.Error("CheckedFiles must not list the refused directory itself")
	}
}

// A .clew/modules the loader cannot resolve for a reason OTHER than an escape
// — here a .clew this user cannot search — is reported as that error, not as
// a symlink refusal: the wording must not accuse a repository of an escape it
// did not commit.
func TestCheckCustomWordsANonEscapeDirErrorPlainly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs unix permission bits and a non-root user")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := t.TempDir()
	clew := filepath.Join(proj, ".clew")
	writeSpec(t, filepath.Join(clew, "modules"), "a.toml", "id = \"a\"\nname = \"A\"\nprompt = \"a\"\n")
	if err := os.Chmod(clew, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(clew, 0o700) })
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var projRows []Check
	for _, c := range r.CheckCustom(proj) {
		if c.Layer == OriginProject {
			projRows = append(projRows, c)
		}
	}
	if len(projRows) != 1 || projRows[0].OK || len(projRows[0].Problems) != 1 {
		t.Fatalf("want one refusal row for the unreadable directory, got %+v", projRows)
	}
	if p := projRows[0].Problems[0]; strings.Contains(p, "symlink") || !strings.Contains(p, "the loader skips this directory") {
		t.Errorf("a permission failure must be worded as itself, not as an escape: %q", p)
	}
	if r.CheckedFiles(proj)[projRows[0].File] {
		t.Error("CheckedFiles must not list the directory row")
	}
}

// A per-FILE symlink inside a contained .clew/modules is not followed either:
// the loader skips it and the checker names it, so a repo cannot make the app
// read TOML from elsewhere on the machine one file at a time.
func TestProjectSpecSymlinkIsNotFollowed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := t.TempDir()
	outside := t.TempDir()
	target := writeSpec(t, outside, "private.toml", "id = \"private\"\nname = \"P\"\nenabled = true\nprompt = \"p\"\n")
	modDir := filepath.Join(proj, ".clew", "modules")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(modDir, "link.toml")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	writeSpec(t, modDir, "real.toml", "id = \"real\"\nname = \"R\"\nenabled = true\nprompt = \"p\"\n")
	if specs := loadProjectSpecs(proj, nil); specs["private"] != nil || specs["real"] == nil {
		t.Fatalf("loader must skip the symlink and keep the real file, got %v", specs)
	}
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range r.CheckCustom(proj) {
		if filepath.Base(c.File) == "link.toml" {
			found = true
			if len(c.Problems) == 0 || !strings.Contains(strings.Join(c.Problems, " "), "symlink") {
				t.Errorf("the checker must name the symlink as a problem, got %+v", c)
			}
		}
	}
	if !found {
		t.Error("the checker must list the symlinked file")
	}
}

// Two silences the loader keeps that the checker must not: `enabled` defaults
// to FALSE (the card lands in the Hidden section, where an author who omitted
// the key never looks), and an omitted `name` renders as the id.
func TestCheckCustomNotesEnabledAndName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".clew", "modules")
	writeSpec(t, global, "quiet.toml", "id = \"quiet\"\nprompt = \"p {{.ProjectName}}\"\n")
	writeSpec(t, global, "loud.toml", "id = \"loud\"\nname = \"Loud\"\nenabled = true\ncategory = \"C\"\nweight = 1\nprompt = \"p {{.ProjectName}}\"\n")
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	checks := r.CheckCustom("")
	quiet := findCheck(t, checks, "quiet.toml")
	if !quiet.OK || !hasSubstr(quiet.Notes, "enabled is not true") || !hasSubstr(quiet.Notes, "no name") {
		t.Errorf("quiet.toml should load with enabled + name notes: %+v", quiet)
	}
	loud := findCheck(t, checks, "loud.toml")
	if !loud.OK || len(loud.Notes) != 0 {
		t.Errorf("loud.toml declares everything and should carry no notes: %+v", loud)
	}
}

// checkFile must not take the registry's read lock around baseSpec, which takes
// it itself: a recursive RLock deadlocks when a Reload (a writer) lands between
// the two, freezing every later ListFor with it. Both are ⌘K commands, so the
// check must finish under a concurrent reload loop.
func TestCheckCustomDoesNotDeadlockAgainstReload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".clew", "modules")
	for i := 0; i < 5; i++ {
		writeSpec(t, global, fmt.Sprintf("m%d.toml", i), fmt.Sprintf("id = \"m%d\"\nname = \"M\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n", i))
	}
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	reloads := make(chan struct{})
	go func() {
		defer close(reloads)
		for {
			select {
			case <-stop:
				return
			default:
				_ = r.Reload()
			}
		}
	}()
	done := make(chan int)
	go func() {
		n := 0
		for i := 0; i < 50; i++ {
			n += len(r.CheckCustom(""))
		}
		done <- n
	}()
	select {
	case n := <-done:
		if n != 250 {
			t.Errorf("checked %d files over 50 rounds, want 250", n)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("CheckCustom deadlocked against a concurrent Reload")
	}
	close(stop)
	<-reloads
}

// With no config dir the global layer is skipped by the loader; the checker
// says so instead of returning an empty list that reads as "no global modules".
func TestCheckCustomReportsUnavailableConfigDir(t *testing.T) {
	r := &Registry{specs: map[string]*Spec{}, overrides: map[string]bool{}}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	checks := r.CheckCustom("")
	if len(checks) != 1 || checks[0].OK || checks[0].Layer != OriginGlobal || !hasSubstr(checks[0].Problems, "unavailable") {
		t.Fatalf("checks = %+v, want one global Problem row naming the unavailable directory", checks)
	}
	// The row names a directory that is not there to open; OpenModuleFile's
	// allow-list must not carry it.
	if files := r.CheckedFiles(""); len(files) != 0 {
		t.Errorf("CheckedFiles must not list the directory row, got %v", files)
	}
}

// The loaders refuse a case-variant id with a log line (TestLoadRefusesCaseVariantIDs);
// the checker turns that into a Problem row naming the id it collides with,
// for a global file over a built-in, a repo file over a built-in, and two repo
// files that fold to one id.
func TestCheckCustomFlagsCaseVariantIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	global := filepath.Join(home, ".clew", "modules")
	proj := t.TempDir()
	pmods := filepath.Join(proj, ".clew", "modules")

	writeSpec(t, global, "Overview.toml", "id = \"Overview\"\nname = \"Global variant\"\nprompt = \"g {{.ProjectName}}\"\n")
	writeSpec(t, pmods, "OVERVIEW.toml", "id = \"OVERVIEW\"\nname = \"Repo variant\"\nprompt = \"p {{.ProjectName}}\"\n")
	writeSpec(t, pmods, "a.toml", "id = \"Repo-Thing\"\nname = \"A\"\nprompt = \"p {{.ProjectName}}\"\n")
	writeSpec(t, pmods, "b.toml", "id = \"repo-thing\"\nname = \"B\"\nprompt = \"p {{.ProjectName}}\"\n")

	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	checks := r.CheckCustom(proj)

	g := findCheck(t, checks, "Overview.toml")
	if g.OK || !hasSubstr(g.Problems, `differs only in case from the builtin module "overview"`) {
		t.Errorf("global Overview.toml should be a Problem naming the built-in: %+v", g)
	}
	p := findCheck(t, checks, "OVERVIEW.toml")
	if p.OK || p.Layer != OriginProject || !hasSubstr(p.Problems, `differs only in case from the builtin module "overview"`) {
		t.Errorf("repo OVERVIEW.toml should be a Problem naming the built-in: %+v", p)
	}
	a := findCheck(t, checks, "a.toml")
	if !a.OK || len(a.Problems) != 0 {
		t.Errorf("the first repo file by name loads and is OK: %+v", a)
	}
	b := findCheck(t, checks, "b.toml")
	if b.OK || !hasSubstr(b.Problems, `differs only in case from "Repo-Thing" in a.toml`) || len(b.Problems) != 1 {
		t.Errorf("b.toml should carry ONE Problem naming a.toml's id: %+v", b)
	}
}
