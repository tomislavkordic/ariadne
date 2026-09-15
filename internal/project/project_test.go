package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"clew/internal/config"
)

// makeID is path-deterministic — RemoveProject keeps reports on disk and
// re-adding the same path must map back to the same ID to recover them.
// Changing this mapping (algorithm, casing, hash) orphans every existing
// user's reports, so it is pinned against a golden value.
func TestMakeIDStable(t *testing.T) {
	if got := makeID("/Users/x/code/My Repo"); got != "my-repo-211621" {
		t.Errorf("makeID = %q, want my-repo-211621 (the mapping is a compatibility contract)", got)
	}
	// Same basename, different path → different ID.
	if makeID("/a/repo") == makeID("/b/repo") {
		t.Error("IDs must differ for different paths")
	}
}

// A hand-corrupted projects.json must not brick launch (LoadRegistry feeds
// app.go's must()): it is set aside as projects.json.invalid and the registry
// starts empty, recoverable by re-adding.
func TestLoadRegistryCorruptMovesAsideAndStartsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "projects.json")
	bad := []byte(`[{"id":"x",`)
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}

	r, err := LoadRegistry()
	if err != nil {
		t.Fatalf("corrupt projects.json must not error Load: %v", err)
	}
	if len(r.List()) != 0 {
		t.Errorf("want an empty registry, got %v", r.List())
	}
	kept, err := os.ReadFile(path + ".invalid")
	if err != nil || string(kept) != string(bad) {
		t.Errorf("broken file not set aside verbatim: %q err=%v", kept, err)
	}
	// The original path is now gone (renamed), so the next Load is clean.
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("corrupt projects.json should have been renamed away, stat err=%v", err)
	}
}

func TestRegistryAddGetRemove(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	r, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("Add(non-git) = %v, want a not-a-git-repository error", err)
	}

	p, err := r.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	// Idempotent: the same path returns the existing project, no duplicate.
	p2, err := r.Add(repo)
	if err != nil || p2.ID != p.ID {
		t.Errorf("second Add = (%+v, %v), want the original project back", p2, err)
	}
	if got := r.List(); len(got) != 1 {
		t.Fatalf("List = %v, want exactly one project", got)
	}

	// Persisted: a fresh registry sees it, and the file is user-private.
	r2, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r2.Get(p.ID); err != nil {
		t.Errorf("Get after reload: %v", err)
	}
	if fi, err := os.Stat(r.path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("projects.json perm = %v (%v), want 0600", fi.Mode().Perm(), err)
	}

	if err := r2.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := r2.Remove(p.ID); err == nil {
		t.Error("second Remove should report not found")
	}
	if _, err := r2.Get(p.ID); err == nil {
		t.Error("Get after Remove should report not found")
	}
}

// Two projects with the same folder name must keep one order across List
// calls (the picker re-lists after every add and remove, and the head watcher
// lists every 5s): name, then path, stable.
func TestRegistryListOrdersByNameThenPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, parent := range []string{"zeta", "alpha", "mid"} {
		repo := filepath.Join(t.TempDir(), parent, "api")
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "init", "-q", repo)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v: %s", err, out)
		}
		if _, err := r.Add(repo); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, repo)
	}
	sort.Strings(paths)
	for i := 0; i < 3; i++ {
		got := r.List()
		if len(got) != 3 {
			t.Fatalf("List = %d projects, want 3", len(got))
		}
		for j, p := range got {
			if p.Name != "api" || p.Path != paths[j] {
				t.Fatalf("List[%d] = %s %s, want api %s", j, p.Name, p.Path, paths[j])
			}
		}
	}
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
}

// Disk first, memory after: a failed write must not leave the UI showing a
// project the next launch forgets (Add) or missing one it still has (Remove,
// Relocate). The registry path is pointed at a DIRECTORY so the atomic write
// fails.
func TestRegistryWritesRollBackWhenSaveFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	initRepo(t, repo)
	r, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	r.path = t.TempDir() // a directory: WriteFile's rename onto it fails

	other := t.TempDir()
	initRepo(t, other)
	if _, err := r.Add(other); err == nil {
		t.Fatal("Add must fail when the registry cannot be written")
	}
	if got := r.List(); len(got) != 1 || got[0].ID != p.ID {
		t.Errorf("failed Add must leave memory as it was, got %v", got)
	}
	if err := r.Remove(p.ID); err == nil {
		t.Fatal("Remove must fail when the registry cannot be written")
	}
	if _, err := r.Get(p.ID); err != nil {
		t.Errorf("failed Remove must keep the project: %v", err)
	}
	if _, err := r.Relocate(p.ID, other); err == nil {
		t.Fatal("Relocate must fail when the registry cannot be written")
	}
	if got, _ := r.Get(p.ID); got.Path != repo {
		t.Errorf("failed Relocate must keep the old path, got %s", got.Path)
	}
}

// A moved repository keeps its ID — and with it every report, mark and thread
// keyed on that id. Remove + Add would mint a new id (makeID hashes the path)
// and strand the history on disk.
func TestRegistryRelocateKeepsTheID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	old := filepath.Join(t.TempDir(), "api")
	initRepo(t, old)
	r, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Add(old)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "api-v2")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	got, err := r.Relocate(p.ID, moved)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != p.ID || got.Path != moved || got.Name != "api-v2" {
		t.Errorf("Relocate = %+v, want the same id at the new path with the folder's name", got)
	}
	if got.ID == makeID(moved) {
		t.Error("the test is vacuous: the moved path hashes to the same id")
	}
	// Persisted, and a fresh registry sees the new path under the OLD id.
	r2, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := r2.Get(p.ID); err != nil || again.Path != moved {
		t.Errorf("after reload: %+v %v", again, err)
	}
	// Refusals: not a repo, unknown id, a path another project already holds.
	if _, err := r.Relocate(p.ID, t.TempDir()); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("non-repo: %v", err)
	}
	if _, err := r.Relocate("nope", moved); err == nil {
		t.Error("unknown id must fail")
	}
	second := filepath.Join(t.TempDir(), "other")
	initRepo(t, second)
	q, err := r.Add(second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Relocate(q.ID, moved); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Errorf("relocating onto another project's path must be refused, got %v", err)
	}
	// Relocating onto its own current path is a no-op success.
	if same, err := r.Relocate(p.ID, moved); err != nil || same.ID != p.ID {
		t.Errorf("self-relocate: %+v %v", same, err)
	}
}

// A hand-edited projects.json can carry entries the methods assume away; they
// are dropped at load (and logged), never served.
func TestLoadRegistryDropsInvalidEntries(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	raw := `[
	  {"id":"a-1","name":"a","path":"/tmp/a"},
	  {"id":"","name":"noid","path":"/tmp/x"},
	  {"id":"b-2","name":"b","path":""},
	  {"id":"a-1","name":"dup","path":"/tmp/dup"},
	  {"id":"c-3","path":"/tmp/c"}
	]`
	if err := os.WriteFile(filepath.Join(root, "projects.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	got := r.List()
	if len(got) != 2 {
		t.Fatalf("List = %v, want the two valid entries", got)
	}
	if a, err := r.Get("a-1"); err != nil || a.Path != "/tmp/a" {
		t.Errorf("the FIRST a-1 must win: %+v %v", a, err)
	}
	if c, err := r.Get("c-3"); err != nil || c.Name != "c" {
		t.Errorf("an empty name falls back to the folder name: %+v %v", c, err)
	}
}
