package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestDocsNameOnlyThingsThatExist pins the docs to the tree. CLAUDE.md and the
// invariant files name the tests that guard each rule, the vitest files, and
// the module count, as the way a reader finds the guard; a name that nothing
// defines points at nothing. Four checks, all plain file walks (no git):
//
//   - every Go test name a doc mentions (`TestXxx`, backticked or not; a
//     trailing `*` is a prefix) is defined by some `func TestXxx(` in the tree,
//   - every `*.test.ts` a doc mentions exists under frontend/src,
//   - CLAUDE.md's vitest roster — the "cover the extracted pure helpers only
//     (`a`, `b`, …" list — names every frontend/src/**/*.test.ts (style.test.ts
//     excepted, listed apart) and nothing that has no file,
//   - the "N built-in modules" CLAUDE.md states equals the specs/*.toml count.
func TestDocsNameOnlyThingsThatExist(t *testing.T) {
	docs := []string{"CLAUDE.md", "README.md", "CONTRIBUTING.md"}
	inv, err := filepath.Glob(filepath.Join("docs", "invariants", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	top, err := filepath.Glob(filepath.Join("docs", "*.md")) // features, modules, storage — the user-facing references
	if err != nil {
		t.Fatal(err)
	}
	inv = append(inv, top...)
	sort.Strings(inv)
	docs = append(docs, inv...)
	texts := map[string]string{}
	for _, d := range docs {
		b, err := os.ReadFile(d)
		if err != nil {
			t.Fatalf("reading %s: %v", d, err)
		}
		texts[d] = string(b)
	}

	goTests := definedGoTests(t)
	vitestFiles := vitestFilesUnder(t, filepath.Join("frontend", "src"))

	// (a) Go test names.
	testNameRe := regexp.MustCompile(`\bTest[A-Z][A-Za-z0-9_]*\*?`)
	for _, d := range docs {
		seen := map[string]bool{}
		for _, name := range testNameRe.FindAllString(texts[d], -1) {
			if seen[name] {
				continue
			}
			seen[name] = true
			if prefix, ok := strings.CutSuffix(name, "*"); ok {
				found := false
				for defined := range goTests {
					if strings.HasPrefix(defined, prefix) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("%s names %s, but no Go test starts with %s", d, name, prefix)
				}
				continue
			}
			if !goTests[name] {
				t.Errorf("%s names %s, but no `func %s(` exists in the tree", d, name, name)
			}
		}
	}

	// (b) vitest file names.
	tsFileRe := regexp.MustCompile(`\b[A-Za-z0-9_.-]+\.test\.ts\b`)
	for _, d := range docs {
		seen := map[string]bool{}
		for _, f := range tsFileRe.FindAllString(texts[d], -1) {
			if seen[f] {
				continue
			}
			seen[f] = true
			if _, ok := vitestFiles[f]; !ok {
				t.Errorf("%s names %s, but no such file exists under frontend/src", d, f)
			}
		}
	}

	// (c) CLAUDE.md's vitest roster against the files on disk.
	claude := texts["CLAUDE.md"]
	const marker = "cover the extracted pure helpers only ("
	i := strings.Index(claude, marker)
	if i < 0 {
		t.Fatalf("CLAUDE.md no longer carries the vitest roster marker %q", marker)
	}
	rosterRe := regexp.MustCompile("^(?:`[A-Za-z0-9_]+`(?:, )?)+")
	rosterText := rosterRe.FindString(claude[i+len(marker):])
	roster := map[string]bool{}
	for _, m := range regexp.MustCompile("`([A-Za-z0-9_]+)`").FindAllStringSubmatch(rosterText, -1) {
		roster[m[1]] = true
	}
	if len(roster) == 0 {
		t.Fatal("CLAUDE.md's vitest roster parsed as empty")
	}
	for name := range roster {
		if _, ok := vitestFiles[name+".test.ts"]; !ok {
			t.Errorf("CLAUDE.md's vitest roster lists `%s`, but frontend/src has no %s.test.ts", name, name)
		}
	}
	var files []string
	for f := range vitestFiles {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		if f == "style.test.ts" {
			continue // listed apart from the roster, as the stylesheet's own lint
		}
		if !roster[strings.TrimSuffix(f, ".test.ts")] {
			t.Errorf("frontend/src has %s (%s), but CLAUDE.md's vitest roster does not list `%s`", f, vitestFiles[f], strings.TrimSuffix(f, ".test.ts"))
		}
	}

	// (d) the module count.
	countRe := regexp.MustCompile(`(\d+) built-in modules`)
	m := countRe.FindStringSubmatch(claude)
	if m == nil {
		t.Fatal(`CLAUDE.md no longer states "N built-in modules"`)
	}
	stated, _ := strconv.Atoi(m[1])
	specs, err := filepath.Glob(filepath.Join("internal", "module", "specs", "*.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if stated != len(specs) {
		t.Errorf("CLAUDE.md states %d built-in modules; internal/module/specs holds %d *.toml files", stated, len(specs))
	}
}

// definedGoTests is the set of `func TestXxx(` names in every _test.go under the
// tree, skipping the vendored and generated trees that carry Go files of their
// own (frontend/node_modules) and the smoke clones.
func definedGoTests(t *testing.T) map[string]bool {
	t.Helper()
	funcRe := regexp.MustCompile(`(?m)^func (Test[A-Z][A-Za-z0-9_]*)\(`)
	out := map[string]bool{}
	skip := map[string]bool{"node_modules": true, "smoke": true, ".git": true, "build": true, "dist": true}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		for _, m := range funcRe.FindAllStringSubmatch(string(b), -1) {
			out[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no Go tests found in the tree — the walk is broken")
	}
	return out
}

// vitestFilesUnder maps each *.test.ts basename under root to its path.
func vitestFilesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".test.ts") {
			out[d.Name()] = path
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("no *.test.ts under %s — the walk is broken", root)
	}
	return out
}
