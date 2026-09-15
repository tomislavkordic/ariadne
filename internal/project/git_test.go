package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func testRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "second")
	git("branch", "side", "HEAD~1")
	return dir
}

func TestCommitsAndBranches(t *testing.T) {
	dir := testRepo(t)

	commits, err := Commits(t.Context(), dir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 || commits[0].Subject != "second" || commits[1].Subject != "first" {
		t.Fatalf("unexpected commits: %+v", commits)
	}
	if commits[0].Short == "" || commits[0].Author != "t" || commits[0].Date == "" {
		t.Errorf("commit fields incomplete: %+v", commits[0])
	}

	branches, current, err := Branches(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if current != "main" {
		t.Errorf("current = %q, want main", current)
	}
	if len(branches) != 2 {
		t.Errorf("branches = %v, want [main side]", branches)
	}
}

func TestBehindAndAheadCounts(t *testing.T) {
	dir := testRepo(t)
	head, _ := HeadSHA(t.Context(), dir)

	// At HEAD: neither behind nor ahead of itself.
	if n, err := BehindCount(t.Context(), dir, head); err != nil || n != 0 {
		t.Errorf("behind self = %d, want 0 (err %v)", n, err)
	}
	if n, err := AheadCount(t.Context(), dir, head); err != nil || n != 0 {
		t.Errorf("ahead self = %d, want 0 (err %v)", n, err)
	}

	// Check out the first commit: the old HEAD is now 1 ahead of us,
	// and we are 0 "behind" it in rev-list terms — the case the
	// staleness banner must distinguish from "current".
	if err := Checkout(t.Context(), dir, "side"); err != nil { // side = first commit
		t.Fatal(err)
	}
	if n, err := AheadCount(t.Context(), dir, head); err != nil || n != 1 {
		t.Errorf("ahead = %d, want 1 after checking out an older commit (err %v)", n, err)
	}
	if n, err := BehindCount(t.Context(), dir, head); err != nil || n != 0 {
		t.Errorf("behind = %d, want 0 after checking out an older commit (err %v)", n, err)
	}

	// A SHA no longer in history (rewritten/force-pushed) must ERROR, not
	// silently return 0 — "Catch me up" relies on this to re-baseline its
	// last-seen commit (App.CommitsSince → this error → the frontend .catch).
	if _, err := BehindCount(t.Context(), dir, "0000000000000000000000000000000000000000"); err == nil {
		t.Error("BehindCount on an unknown SHA should error")
	}
}

// AheadCountTo counts against the head it is GIVEN, not the live HEAD, so
// ProjectStaleness can report Behind and Ahead against the one commit its
// HeadSHA names even when a checkout lands between the two rev-lists.
func TestAheadCountTo(t *testing.T) {
	dir := testRepo(t)
	ctx := t.Context()
	head, err := HeadSHA(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	side, err := ResolveRef(ctx, dir, "side") // the first commit
	if err != nil {
		t.Fatal(err)
	}
	// The live HEAD is main: head is not ahead of it. Against side as the head,
	// the same commit is one ahead — the answer a checkout of side would give
	// BOTH figures, whichever git ran first.
	if n, err := AheadCount(ctx, dir, head); err != nil || n != 0 {
		t.Errorf("AheadCount(head) = %d, %v; want 0, nil", n, err)
	}
	if n, err := AheadCountTo(ctx, dir, head, side); err != nil || n != 1 {
		t.Errorf("AheadCountTo(head, side) = %d, %v; want 1, nil", n, err)
	}
	if n, err := BehindCountTo(ctx, dir, head, side); err != nil || n != 0 {
		t.Errorf("BehindCountTo(head, side) = %d, %v; want 0, nil", n, err)
	}
	// Both refs are guarded, and the refusal is the typed ErrBadRef.
	if _, err := AheadCountTo(ctx, dir, "--output=x", head); !errors.Is(err, ErrBadRef) {
		t.Errorf("AheadCountTo(dash-leading sha) = %v, want errors.Is ErrBadRef", err)
	}
	if _, err := AheadCountTo(ctx, dir, head, "--output=x"); !errors.Is(err, ErrBadRef) {
		t.Errorf("AheadCountTo(dash-leading head) = %v, want errors.Is ErrBadRef", err)
	}
	if _, err := AheadCountTo(ctx, dir, head, ""); !errors.Is(err, ErrBadRef) {
		t.Errorf("AheadCountTo(empty head) = %v, want errors.Is ErrBadRef, not a count against ..sha", err)
	}
	if _, err := AheadCountTo(ctx, dir, "", head); !errors.Is(err, ErrBadRef) {
		t.Errorf("AheadCountTo(empty sha) = %v, want errors.Is ErrBadRef", err)
	}
	// A head gone from history is git's own refusal, never a count.
	if _, err := AheadCountTo(ctx, dir, head, "0000000000000000000000000000000000000000"); !IsGitRefusal(err) {
		t.Errorf("AheadCountTo(unknown head) = %v, want a git refusal", err)
	}
}

func TestFileLinesAt(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "three.txt"), []byte("a\nb\nc\n"), 0o644) // 3 lines, trailing newline
	os.WriteFile(filepath.Join(dir, "notrail.txt"), []byte("x\ny\nz"), 0o644) // 3 lines, no trailing newline
	os.WriteFile(filepath.Join(dir, "empty.txt"), []byte(""), 0o644)          // 0 lines
	git("add", ".")
	git("commit", "-qm", "first")
	first, _ := HeadSHA(t.Context(), dir)

	cases := []struct {
		path       string
		wantLines  int
		wantExists bool
	}{
		{"three.txt", 3, true},   // trailing newline must not inflate the count
		{"notrail.txt", 3, true}, // missing trailing newline must not drop the last line
		{"empty.txt", 0, true},
		{"nope.txt", 0, false},
	}
	for _, c := range cases {
		lines, exists, err := FileLinesAt(t.Context(), dir, first, c.path)
		if err != nil {
			t.Fatalf("FileLinesAt(t.Context(), %q): %v", c.path, err)
		}
		if exists != c.wantExists || lines != c.wantLines {
			t.Errorf("FileLinesAt(t.Context(), %q) = (%d, %v), want (%d, %v)", c.path, lines, exists, c.wantLines, c.wantExists)
		}
	}

	// A file added later must read as absent at the earlier commit — the
	// whole point of verifying citations at the report's own SHA.
	os.WriteFile(filepath.Join(dir, "later.txt"), []byte("new\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "second")
	if _, exists, _ := FileLinesAt(t.Context(), dir, first, "later.txt"); exists {
		t.Errorf("later.txt must be absent at the first commit")
	}
	head, _ := HeadSHA(t.Context(), dir)
	if lines, exists, _ := FileLinesAt(t.Context(), dir, head, "later.txt"); !exists || lines != 1 {
		t.Errorf("later.txt at HEAD = (%d, %v), want (1, true)", lines, exists)
	}
}

func TestFileAt(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "nonl.txt"), []byte("abcdé"), 0o644) // no newline; é is 2 bytes (0xC3 0xA9)
	git("add", ".")
	git("commit", "-qm", "first")
	first, _ := HeadSHA(t.Context(), dir)

	// Exact content at the commit, no cap.
	if got, exists, trunc, err := FileAt(t.Context(), dir, first, "a.txt", 0); err != nil || !exists || trunc || got != "one\ntwo\nthree\n" {
		t.Errorf("FileAt(t.Context(), a.txt) = (%q, %v, %v, %v)", got, exists, trunc, err)
	}
	// An absent path is (empty, false, false, nil) — never an error.
	if got, exists, trunc, err := FileAt(t.Context(), dir, first, "nope.txt", 0); err != nil || exists || trunc || got != "" {
		t.Errorf("FileAt(t.Context(), nope.txt) = (%q, %v, %v, %v), want empty/absent/no-error", got, exists, trunc, err)
	}
	// A tiny cap truncates at the last newline within the cap and flags it:
	// "one\ntwo\n…" capped to 6 bytes is "one\ntw"; the last '\n' is at index 3.
	if got, exists, trunc, err := FileAt(t.Context(), dir, first, "a.txt", 6); err != nil || !exists || !trunc || got != "one" {
		t.Errorf("FileAt(t.Context(), a.txt, cap 6) = (%q, %v, %v, %v), want (\"one\", true, true, nil)", got, exists, trunc, err)
	}
	// A one-line file with no newline, capped mid-rune: cut at the byte cap with
	// the trailing partial UTF-8 rune trimmed — no stray U+FFFD. "abcdé" is 6
	// bytes; cap 5 splits é (0xC3|0xA9), so the trim drops it → "abcd".
	if got, exists, trunc, err := FileAt(t.Context(), dir, first, "nonl.txt", 5); err != nil || !exists || !trunc || got != "abcd" {
		t.Errorf("FileAt(t.Context(), nonl.txt, cap 5) = (%q, %v, %v, %v), want (\"abcd\", true, true, nil)", got, exists, trunc, err)
	}
	// Content is read at the given commit: a file added later is absent earlier.
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("later\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "second")
	if _, exists, _, _ := FileAt(t.Context(), dir, first, "b.txt", 0); exists {
		t.Errorf("b.txt must be absent at the first commit")
	}
	head, _ := HeadSHA(t.Context(), dir)
	if got, exists, _, _ := FileAt(t.Context(), dir, head, "b.txt", 0); !exists || got != "later\n" {
		t.Errorf("FileAt(t.Context(), b.txt at HEAD) = (%q, %v), want (\"later\\n\", true)", got, exists)
	}
	// A dash-leading ref is rejected (the flag-injection guard).
	if _, _, _, err := FileAt(t.Context(), dir, "--output=x", "a.txt", 0); err == nil {
		t.Errorf("FileAt must reject a dash-leading ref")
	}
}

func TestListFilesAndResolveUnique(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	mk := func(p string) {
		full := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte("package x\n"), 0o644)
	}
	git("init", "-q", "-b", "main")
	mk("internal/api/api.go")
	mk("internal/http/server/routes.go")
	mk("cmd/tomlv/main.go")
	mk("cmd/other/main.go") // makes bare main.go ambiguous
	git("add", ".")
	git("commit", "-qm", "first")
	sha, _ := HeadSHA(t.Context(), dir)

	files, err := ListFilesAt(t.Context(), dir, sha)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 {
		t.Fatalf("ListFilesAt = %v, want 4 files", files)
	}
	if wt, _ := ListFiles(t.Context(), dir); len(wt) != 4 {
		t.Errorf("ListFiles = %v, want 4", wt)
	}

	cases := []struct {
		rel    string
		want   string
		wantOK bool
	}{
		{"api.go", "internal/api/api.go", true},                      // bare, unique
		{"server/routes.go", "internal/http/server/routes.go", true}, // partial suffix, unique
		{"internal/api/api.go", "internal/api/api.go", true},         // exact
		{"routes.go", "internal/http/server/routes.go", true},        // bare, unique
		{"main.go", "", false},                                       // ambiguous → no guess
		{"nope.go", "", false},                                       // no match
		{"pi.go", "", false},                                         // "api.go" endsWith "pi.go" but not on a boundary
	}
	for _, c := range cases {
		got, ok := ResolveUnique(files, c.rel)
		if ok != c.wantOK || got != c.want {
			t.Errorf("ResolveUnique(%q) = (%q, %v), want (%q, %v)", c.rel, got, ok, c.want, c.wantOK)
		}
	}
}

// The checkout-aware fold: only a citation that spells THIS checkout's path
// (absolute, minus the leading "/" citationRe can't match, or the repo's
// directory name) folds onto a tracked file. A generic ends-with-a-tracked-
// path fold would verify hallucinated paths as "ok" and, when the checkout dir
// shares a name with a tracked directory, fold onto the wrong file — the
// two rejection cases below pin both. Pure: dir is a string the
// fold never stats, so no fixture repo is needed.
func TestResolveUniqueIn(t *testing.T) {
	// The checkout is deliberately NAMED "vendor" while the repo also tracks a
	// vendor/ directory — the collision that made longest-tail matching wrong.
	dir := "/Users/t/checkouts/vendor"
	tracked := []string{
		"internal/api/api.go",
		"cmd/tomlv/main.go",
		"cmd/other/main.go",
		"lib/util.go",
		"vendor/lib/util.go",
	}
	cases := []struct {
		rel    string
		want   string
		wantOK bool
	}{
		{"api.go", "internal/api/api.go", true},                                       // forward suffix still works through the wrapper
		{"Users/t/checkouts/vendor/internal/api/api.go", "internal/api/api.go", true}, // absolute citation
		{"Users/t/checkouts/vendor/lib/util.go", "lib/util.go", true},                 // the collision case: the ROOT file, not vendor/lib/util.go
		{"Users/t/checkouts/vendor/vendor/lib/util.go", "vendor/lib/util.go", true},   // the nested file, spelled in full
		{"vendor/cmd/tomlv/main.go", "cmd/tomlv/main.go", true},                       // repo-directory-name prefix
		{"vendor/lib/util.go", "vendor/lib/util.go", true},                            // an exact tracked path is never stripped
		{"src/api.go", "", false},                                                     // hallucinated deeper path — must NOT fold onto api.go
		{"Users/other/place/api.go", "", false},                                       // someone else's absolute path — not this checkout
		{"vendor/main.go", "", false},                                                 // strips to the ambiguous bare main.go — no guess
	}
	for _, c := range cases {
		got, ok := ResolveUniqueIn(dir, tracked, c.rel)
		if ok != c.wantOK || got != c.want {
			t.Errorf("ResolveUniqueIn(%q) = (%q, %v), want (%q, %v)", c.rel, got, ok, c.want, c.wantOK)
		}
	}
}

// IsGitRefusal separates "git answered no" from "the question never
// completed" — the verdict-vs-failure split verifyBody's SHAKnown, ViewFile's
// commit-gone fallback, and CommitsSince's re-baseline all decide on. The
// cancellation exclusion is the load-bearing part: a child killed mid-question
// also exits non-zero, and reading that as "git said no" would report a
// commit sitting right there as gone from history.
func TestIsGitRefusal(t *testing.T) {
	dir := testRepo(t)
	if _, err := ResolveRef(t.Context(), dir, "no-such-ref"); !IsGitRefusal(err) {
		t.Errorf("an unknown ref is git's own refusal, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ResolveRef(ctx, dir, "HEAD"); err == nil || IsGitRefusal(err) {
		t.Errorf("a canceled call must not read as a refusal: %v", err)
	}
	if IsGitRefusal(nil) {
		t.Error("nil is not a refusal")
	}
}

func TestCheckoutSwitchesAndGuardsDirtyTree(t *testing.T) {
	dir := testRepo(t)

	// Branch checkout works and moves HEAD.
	if err := Checkout(t.Context(), dir, "side"); err != nil {
		t.Fatal(err)
	}
	if _, current, _ := Branches(t.Context(), dir); current != "side" {
		t.Errorf("current = %q after checkout, want side", current)
	}

	// Commit checkout detaches.
	commits, _ := Commits(t.Context(), dir, 1)
	if err := Checkout(t.Context(), dir, commits[0].SHA); err != nil {
		t.Fatal(err)
	}
	if _, current, _ := Branches(t.Context(), dir); current != "HEAD" {
		t.Errorf("current = %q after detached checkout, want HEAD", current)
	}

	// Dirty tree refuses.
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("dirty\n"), 0o644)
	err := Checkout(t.Context(), dir, "main")
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("dirty checkout must refuse, got %v", err)
	}
}

// In detached-HEAD state git branch emits a synthetic "(HEAD detached at …)"
// line; it must never surface as a branch (it's not a checkoutable ref, so
// selecting it in the UI dropdown would error).
func TestBranchesOmitsDetachedPseudoEntry(t *testing.T) {
	dir := testRepo(t)

	commits, _ := Commits(t.Context(), dir, 1)
	if err := Checkout(t.Context(), dir, commits[0].SHA); err != nil {
		t.Fatal(err)
	}

	branches, current, err := Branches(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if current != "HEAD" {
		t.Fatalf("current = %q, want HEAD (detached)", current)
	}
	for _, b := range branches {
		if strings.HasPrefix(b, "(") {
			t.Errorf("branches leaked a synthetic pseudo-entry: %q", b)
		}
	}
	if len(branches) != 2 {
		t.Errorf("branches = %v, want only the two real branches (main, side)", branches)
	}
}

// MergeBase(t.Context(), main, side) is the commit where side diverged — here the first
// commit (testRepo branches side at HEAD~1), which is also side's own tip.
// Dirty backs the report's dirty-tree stamp, so what counts as "dirty" is a
// provenance decision, not a git detail: the agent reads the WORKING TREE, so
// anything the tree has that the commit doesn't — including an untracked file —
// makes the commit stamp an incomplete description of what the agent saw.
func TestDirty(t *testing.T) {
	dir := testRepo(t)
	if dirty, err := Dirty(t.Context(), dir); err != nil || dirty {
		t.Fatalf("a freshly committed tree: Dirty = %v, %v; want false, nil", dirty, err)
	}

	// A modified tracked file.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := Dirty(t.Context(), dir); err != nil || !dirty {
		t.Errorf("modified tracked file: Dirty = %v, %v; want true, nil", dirty, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, _ := Dirty(t.Context(), dir); dirty {
		t.Fatal("restoring the content should read clean again")
	}

	// An UNTRACKED file. git's plumbing would let us ignore these; provenance
	// must not — the agent can read it, and it is in no commit at all.
	if err := os.WriteFile(filepath.Join(dir, "scratch.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := Dirty(t.Context(), dir); err != nil || !dirty {
		t.Errorf("untracked file: Dirty = %v, %v; want true, nil", dirty, err)
	}
}

func TestMergeBase(t *testing.T) {
	dir := testRepo(t)
	mb, err := MergeBase(t.Context(), dir, "main", "side")
	if err != nil {
		t.Fatal(err)
	}
	first, err := FirstCommit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if mb != first {
		t.Errorf("MergeBase(t.Context(), main, side) = %s, want first commit %s", mb, first)
	}
	if sideTip, _ := ResolveRef(t.Context(), dir, "side"); mb != sideTip {
		t.Errorf("merge-base %s != side tip %s", mb, sideTip)
	}
}

// A malicious per-project spec can feed Diff a string param shaped like a git
// flag; without --end-of-options, `git log --output=<path> …` writes an
// arbitrary file. The guard must make git refuse it and write nothing, while a
// legitimate range still resolves.
func TestDiffRejectsFlagInjection(t *testing.T) {
	dir := testRepo(t)
	sentinel := filepath.Join(t.TempDir(), "PWNED")
	if _, err := Diff(t.Context(), dir, "--output="+sentinel, "HEAD", 80_000); err == nil {
		t.Error("Diff accepted a --output= injection; want an error")
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatalf("injection wrote a file at %s — the --end-of-options guard failed", sentinel)
	}
	if _, err := Diff(t.Context(), dir, "HEAD~1", "HEAD", 80_000); err != nil {
		t.Fatalf("legitimate range failed after adding the guard: %v", err)
	}
}

// Every ref-taking helper must reject a dash-leading value uniformly (guardRef),
// so a flag can't be smuggled through a ref anywhere — not just in Diff.
func TestRefHelpersRejectDashLeading(t *testing.T) {
	dir := testRepo(t)
	if _, err := ResolveRef(t.Context(), dir, "--output=x"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("ResolveRef accepted a dash-leading ref (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if _, err := MergeBase(t.Context(), dir, "--upload-pack=x", "main"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("MergeBase accepted a dash-leading ref (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if err := Checkout(t.Context(), dir, "-x"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("Checkout accepted a dash-leading ref (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	// Every OTHER ref-taking helper guards independently (each has its own
	// guardRef call), so each needs its own case — one dropped call would be
	// invisible to the three above. A dash-leading sha reaching `git show`,
	// `ls-tree` or `rev-list` argv is the flag-injection door invariant 02 closes.
	if _, _, err := FileLinesAt(t.Context(), dir, "--output=x", "a.go"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("FileLinesAt accepted a dash-leading sha (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if _, _, _, err := FileAt(t.Context(), dir, "--output=x", "a.go", 0); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("FileAt accepted a dash-leading sha (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if _, err := ListFilesAt(t.Context(), dir, "--output=x"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("ListFilesAt accepted a dash-leading sha (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if _, err := BehindCount(t.Context(), dir, "--output=x"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("BehindCount accepted a dash-leading ref (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	if _, err := AheadCount(t.Context(), dir, "--output=x"); err == nil || !strings.Contains(err.Error(), "invalid ref") {
		t.Error("AheadCount accepted a dash-leading ref (or git, not guardRef, refused it — with --end-of-options everywhere the guard is otherwise invisible)")
	}
	// The refusal is the typed ErrBadRef, not a git failure: a caller sorting
	// errors into "answered" and "did not answer" (ProjectStaleness) reads it
	// as a verdict about THIS ref and keeps asking about the others.
	if _, err := BehindCountTo(t.Context(), dir, "--output=x", "HEAD"); !errors.Is(err, ErrBadRef) {
		t.Errorf("BehindCountTo(dash-leading) = %v, want errors.Is ErrBadRef", err)
	}
	if _, err := ResolveRef(t.Context(), dir, "--output=x"); !errors.Is(err, ErrBadRef) || IsGitRefusal(err) {
		t.Errorf("ResolveRef(dash-leading) = %v, want ErrBadRef and not a git refusal (git never ran)", err)
	}
	// Sanity: legitimate refs still resolve.
	if _, err := ResolveRef(t.Context(), dir, "main"); err != nil {
		t.Fatalf("ResolveRef(t.Context(), main) failed: %v", err)
	}
}

// HeadSHAQuick must agree with HeadSHA, and carry the short poll deadline so the
// head watcher can't be stalled for the full gitTimeout by one wedged repo.
func TestHeadSHAQuick(t *testing.T) {
	dir := testRepo(t)
	want, err := HeadSHA(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := HeadSHAQuick(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("HeadSHAQuick = %q, want %q", got, want)
	}
	if headPollTimeout >= gitTimeout {
		t.Errorf("headPollTimeout (%s) must be well under gitTimeout (%s)", headPollTimeout, gitTimeout)
	}
	// The explicit-deadline path must report the deadline it was given, not
	// interpolate the package default into the message.
	_, err = gitOutTimeout(t.Context(), dir, time.Nanosecond, "log", "-n", "1")
	if err == nil || !strings.Contains(err.Error(), "1ns") {
		t.Errorf("timeout error should name the deadline used, got: %v", err)
	}
}

// numstat is tab-separated; a path containing spaces must stay one churn key
// (a whitespace split would credit "docs dir/user guide.md" to "guide.md").
func TestChurnKeepsSpaceyPathsWhole(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.MkdirAll(filepath.Join(dir, "docs dir"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs dir", "user guide.md"), []byte("hi\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")

	out, err := Churn(t.Context(), dir, 6)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "docs dir/user guide.md") {
		t.Errorf("churn lost the spacey path:\n%s", out)
	}
}

// A truncated diff body must end on a complete line (cutClean), never mid-hunk.
func TestDiffTruncatesCleanly(t *testing.T) {
	dir := testRepo(t)
	full, err := Diff(t.Context(), dir, "HEAD~1", "HEAD", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	small, err := Diff(t.Context(), dir, "HEAD~1", "HEAD", 40) // window holds ≥1 newline of this diff
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(small, "[diff truncated") {
		t.Fatalf("no truncation note:\n%s", small)
	}
	body := func(s string) string {
		_, b, ok := strings.Cut(s, "\n\ndiff:\n")
		if !ok {
			t.Fatalf("no diff section in %q", s)
		}
		return b
	}
	fullBody := body(full)
	smallBody, _, _ := strings.Cut(body(small), "\n\n[diff truncated")
	if !strings.HasPrefix(fullBody, smallBody) || fullBody[len(smallBody)] != '\n' {
		t.Errorf("truncated body does not end on a line boundary of the full diff:\n%q", smallBody)
	}

	// A non-positive budget must fall back to DefaultDiffBytes, not sail through as
	// "no cap": the body read is maxBytes+1, so 0 would mean a CapWriter of ONE
	// byte while CutClean's own no-cap branch flags nothing — a one-byte diff
	// presented as the whole range. Every caller passes a real number today, which
	// is exactly why such a slip would go unnoticed.
	for _, budget := range []int{0, -1} {
		got, err := Diff(t.Context(), dir, "HEAD~1", "HEAD", budget)
		if err != nil {
			t.Fatalf("maxBytes=%d: %v", budget, err)
		}
		if body(got) != fullBody {
			t.Errorf("maxBytes=%d: want the DefaultDiffBytes fallback (identical to an uncapped read), got %d bytes of body",
				budget, len(body(got)))
		}
		if strings.Contains(got, "[diff truncated") {
			t.Errorf("maxBytes=%d: fell back to the default but still reported truncation", budget)
		}
	}
}

// capLines bounds the commit-log and diffstat sections of the diff feed so a
// huge range (e.g. first-commit..HEAD on a fresh project) can't balloon the
// prompt. Under the cap it's a no-op; over it, the first `max` lines are kept
// plus one truncation note carrying the dropped count.
func TestCapLines(t *testing.T) {
	in := "a\nb\nc\n"
	if got := capLines(in, 1000, "commits"); got != in {
		t.Errorf("under cap should be unchanged, got %q", got)
	}
	if got := capLines("", 1000, "files"); got != "" {
		t.Errorf("empty should stay empty, got %q", got)
	}
	big := strings.TrimRight(strings.Repeat("x\n", 2500), "\n") // 2500 lines, no trailing newline
	got := capLines(big, 1000, "commits")
	lines := strings.Split(got, "\n")
	if len(lines) != 1001 { // 1000 kept + 1 note line
		t.Fatalf("want 1001 lines (1000 kept + note), got %d", len(lines))
	}
	if !strings.Contains(lines[1000], "+1500 more commits") {
		t.Errorf("truncation note wrong: %q", lines[1000])
	}
}

func TestHeadLinesReportsWhatItDropped(t *testing.T) {
	in := "a\nb\nc"
	if got := headLines(in, 10, "authors"); got != in {
		t.Errorf("under cap should be unchanged, got %q", got)
	}
	got := headLines("a\nb\nc\nd\ne", 2, "authors")
	if !strings.Contains(got, "+3 more authors") {
		t.Errorf("truncation must be stated in-band, got %q", got)
	}
	if !strings.HasPrefix(got, "a\nb\n") {
		t.Errorf("kept lines should come first, got %q", got)
	}
}

// The authorship feed is the one whose work is unbounded by its own shape: it
// spawns a `git shortlog` per top-level directory, sequentially. This pins both
// halves of the bound — the directory cap, and the fact that the cap announces
// itself rather than presenting a partial breakdown as complete.
func TestAuthorshipFeed(t *testing.T) {
	dir := testRepo(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	// A handful of directories: under the cap, every one is broken down and no
	// truncation note appears.
	for _, d := range []string{"alpha", "beta", "gamma"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, d, "f.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-qm", "dirs")

	out, err := Authorship(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "commits per author (whole repo):") {
		t.Errorf("missing overall section:\n%s", out)
	}
	for _, d := range []string{"alpha/:", "beta/:", "gamma/:"} {
		if !strings.Contains(out, d) {
			t.Errorf("missing per-directory section %q:\n%s", d, out)
		}
	}
	if strings.Contains(out, "not broken down") {
		t.Errorf("no cap should apply to 3 directories:\n%s", out)
	}

	// Past the cap: the breakdown stops at maxAuthorshipDirs and says how many
	// directories it left out, so the consumer can't read it as exhaustive.
	for i := 0; i < maxAuthorshipDirs+5; i++ {
		d := filepath.Join(dir, fmt.Sprintf("d%02d", i))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f.txt"), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-qm", "many dirs")

	out, err = Authorship(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "/:\n"); n > maxAuthorshipDirs {
		t.Errorf("broke down %d directories, cap is %d", n, maxAuthorshipDirs)
	}
	if !strings.Contains(out, "not broken down") {
		t.Errorf("cap must be stated in-band:\n%s", out)
	}
}

// Every git read is bounded BEFORE the output lands in memory. This is the one
// invariant that cannot be checked by inspecting a return value: `git diff
// <root>..HEAD` measures 5.8MB on zod and 3.4MB on ripgrep, so a cap applied to
// the result rather than to the read is not a cap at all. The fixture is a real
// file just over maxGitOutput, following the same convention as
// TestReadPublishedFileBoundsTheRead — one fixture, every policy asserted off it.
func TestGitReadsAreBoundedAtIngest(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	const line = "filler line\n" // 12 bytes
	big := strings.Repeat(line, (maxGitOutput+1024)/len(line))
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "big")
	head, err := HeadSHA(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}

	// The mechanism: stdout past the limit is dropped, not buffered — the retained
	// head is exactly the limit and the shortfall is reported. The child must also
	// exit CLEANLY: CapWriter swallows the overflow, where a reader that simply
	// stopped reading would kill git with EPIPE and surface as an exec error.
	out, dropped, err := gitOutLimit(t.Context(), dir, gitTimeout, 100, "show", head+":big.txt")
	if err != nil {
		t.Fatalf("a bounded read must not fail the child: %v", err)
	}
	if len(out) > 100 {
		t.Errorf("retained %d bytes, limit was 100", len(out))
	}
	if want := len(big) - 100; dropped != want {
		t.Errorf("dropped = %d, want %d", dropped, want)
	}

	// The policy for callers that cannot tolerate a partial answer: refuse, don't
	// shorten. A silently cut `ls-tree` would let ResolveUnique call an ambiguous
	// path unique and point the source viewer at the wrong file.
	if _, err := gitOut(t.Context(), dir, "show", head+":big.txt"); err == nil {
		t.Error("gitOut must refuse output past the ceiling rather than return a partial result")
	} else if !strings.Contains(err.Error(), "ceiling") {
		t.Errorf("error should name the ceiling, got %v", err)
	}

	// FileLinesAt counts lines, so a short read would UNDERCOUNT and mark a good
	// citation "out of range" — telling the reader a correct report is wrong.
	if _, _, err := FileLinesAt(t.Context(), dir, head, "big.txt"); err == nil {
		t.Error("FileLinesAt must refuse rather than report a partial line count")
	}

	// FileAt is the viewer path: it has a display cap, so it degrades to a
	// truncated view rather than an error, and says so.
	body, exists, truncated, err := FileAt(t.Context(), dir, head, "big.txt", 1000)
	if err != nil || !exists {
		t.Fatalf("FileAt = (exists %v, err %v), want a truncated view", exists, err)
	}
	if !truncated {
		t.Error("an oversized file must report truncated")
	}
	if len(body) > 1000 {
		t.Errorf("body is %d bytes, over the 1000 cap", len(body))
	}
}

// A feed that had its READ cut must say so in-band, exactly as capLines/headLines
// do for a line cut: the consuming prompt is told to pass truncation on to the
// reader, and it can only do that for truncation it can see.
func TestCapFeedLabelsAByteCut(t *testing.T) {
	if got := capFeed("a\nb\n", 0, 10, "commits"); got != "a\nb\n" {
		t.Errorf("nothing dropped must pass through unchanged, got %q", got)
	}
	got := capFeed("a\nb\n", 4096, 10, "commits")
	if !strings.Contains(got, "read ceiling") || !strings.Contains(got, "4096 bytes dropped") {
		t.Errorf("a byte cut must be stated in-band, got %q", got)
	}
	// Both cuts can apply at once and both must remain visible.
	both := capFeed(strings.Repeat("x\n", 50), 4096, 10, "commits")
	if !strings.Contains(both, "+40 more commits") || !strings.Contains(both, "read ceiling") {
		t.Errorf("line cap and byte cut must both be reported, got %q", both)
	}
}

// Working-tree mode (`to` = WorktreeRef) is the uncommitted-changes digest. It
// must (a) not pretend to be a commit range, (b) list UNTRACKED files, which
// `git diff` never shows and which are exactly the new files a review needs,
// and (c) stay bounded like the range path.
func TestDiffWorktree(t *testing.T) {
	dir := testRepo(t)

	// Clean tree: no diff, and the untracked list says so explicitly rather
	// than being absent (an absent section reads as "not checked").
	clean, err := Diff(t.Context(), dir, "HEAD", WorktreeRef, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(clean, "UNCOMMITTED WORKING TREE") {
		t.Errorf("no working-tree header:\n%s", clean)
	}
	if !strings.Contains(clean, "no commits in this range") {
		t.Errorf("must say there are no commits, so an empty commit log isn't read as an empty change:\n%s", clean)
	}
	if !strings.Contains(clean, "untracked files") || !strings.Contains(clean, "(none)") {
		t.Errorf("clean tree should report an empty untracked list:\n%s", clean)
	}

	// Modify a tracked file and add an untracked one.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "brand-new.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Diff(t.Context(), dir, "HEAD", WorktreeRef, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "three") {
		t.Errorf("tracked modification missing from the diff:\n%s", got)
	}
	if !strings.Contains(got, "brand-new.go") {
		t.Error("an untracked file must be listed — git diff omits it, and it is the change most likely to matter")
	}
	// It is LISTED, not inlined: a new file can be megabytes and the agent has Read.
	if strings.Contains(got, "package x") {
		t.Error("untracked file CONTENTS were inlined; only paths should be")
	}

	// Bounded the same way as a commit range.
	small, err := Diff(t.Context(), dir, "HEAD", WorktreeRef, 40)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(small, "[diff truncated") {
		t.Errorf("no truncation note in working-tree mode:\n%s", small)
	}
	// A non-positive cap must fall back to the default, never to a 1-byte diff
	// labelled complete — the unset-cap trap, on this path too.
	if unset, err := Diff(t.Context(), dir, "HEAD", WorktreeRef, 0); err != nil {
		t.Fatal(err)
	} else if strings.Contains(unset, "[diff truncated") {
		t.Error("maxBytes=0 was treated as a 1-byte cap instead of the default")
	}
}

// Cancellation must REACH git, and must be reported as cancellation.
//
// The first half is why these helpers take a context at all. Under
// context.Background() a run's feed phase is reachable by neither Cancel nor
// max_run_minutes: canceling a run leaves its git children running while the run
// holds its concurrency slot, and Authorship spends one shortlog per top-level
// directory (up to maxAuthorshipDirs), so a single run can hold that slot far
// longer than the wall-clock ceiling it is supposedly under. CancelAll's 3s join
// at shutdown has the same exposure.
//
// The second half matters just as much, and is the subtler of the two. A killed
// child exits non-zero, and FileLinesAt/FileAt read a non-zero exit as "this path
// is not present at this commit" — the honest answer for a real absence. So if
// the context check did not come FIRST, canceling during citation verification
// would report perfectly good citations as `missing`: telling the reader a report
// is wrong when it is right, which is worse than not checking at all (there is a
// whole `unverified` status precisely so "we didn't look" is never dressed up as
// a verdict). Hence: context checks before the ExitError branch, asserted here.
func TestGitHonorsCallerCancellation(t *testing.T) {
	dir := testRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already canceled: no timing window, so this cannot flake

	// One per shape of caller: the plain wrapper, the two feed readers that spend
	// the most subprocesses, and the byte-capped diff.
	if _, err := HeadSHA(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("HeadSHA: want context.Canceled, got %v", err)
	}
	if _, err := Churn(ctx, dir, 6); !errors.Is(err, context.Canceled) {
		t.Errorf("Churn: want context.Canceled, got %v", err)
	}
	if _, err := Authorship(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("Authorship: want context.Canceled, got %v", err)
	}
	if _, err := Diff(ctx, dir, "HEAD~1", "HEAD", DefaultDiffBytes); !errors.Is(err, context.Canceled) {
		t.Errorf("Diff: want context.Canceled, got %v", err)
	}
	if _, err := Dirty(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("Dirty: want context.Canceled, got %v", err)
	}

	// a.txt EXISTS at HEAD, so `exists` here can only come from a correct reading
	// of the cancellation — never from the path itself.
	if n, exists, err := FileLinesAt(ctx, dir, "HEAD", "a.txt"); !errors.Is(err, context.Canceled) || exists {
		t.Errorf("FileLinesAt on a canceled ctx must report cancellation, not absence: n=%d exists=%v err=%v", n, exists, err)
	}
	if _, exists, _, err := FileAt(ctx, dir, "HEAD", "a.txt", 4096); !errors.Is(err, context.Canceled) || exists {
		t.Errorf("FileAt on a canceled ctx must report cancellation, not absence: exists=%v err=%v", exists, err)
	}
}

// An empty ref must be refused, not read by git as HEAD: `rev-list --count
// ..HEAD` answers 0, which BehindCount would have reported as "at HEAD".
func TestRefHelpersRejectEmptyRefs(t *testing.T) {
	ctx := t.Context()
	dir := testRepo(t)
	if _, err := BehindCount(ctx, dir, ""); err == nil {
		t.Error("BehindCount(\"\") must be refused, not counted as at HEAD")
	}
	if _, err := BehindCount(ctx, dir, "   "); err == nil {
		t.Error("BehindCount(whitespace) must be refused")
	}
	if _, err := CountRange(ctx, dir, "", "HEAD"); err == nil {
		t.Error("CountRange with an empty from must be refused")
	}
	if _, err := ResolveRef(ctx, dir, ""); err == nil {
		t.Error("ResolveRef(\"\") must be refused")
	}
	if _, _, err := FileLinesAt(ctx, dir, "", "a.go"); err == nil {
		t.Error("FileLinesAt with an empty sha must be refused")
	}
	// The same roster as TestRefHelpersRejectDashLeading: every ref-taking
	// helper guards independently, so each needs its own case for THIS branch
	// of guardRef too — an empty ref reaching argv reads as HEAD (a range end)
	// or as no argument at all, a wrong answer rather than an error.
	if _, err := CountRange(ctx, dir, "HEAD", ""); err == nil {
		t.Error("CountRange with an empty to must be refused")
	}
	if _, err := BehindCountTo(ctx, dir, "HEAD", ""); err == nil {
		t.Error("BehindCountTo with an empty to must be refused, not read as ..HEAD")
	}
	if _, err := BehindCountTo(ctx, dir, "", "HEAD"); err == nil {
		t.Error("BehindCountTo with an empty since must be refused")
	}
	if _, err := AheadCount(ctx, dir, ""); err == nil {
		t.Error("AheadCount(\"\") must be refused, not read as HEAD..HEAD")
	}
	if _, err := MergeBase(ctx, dir, "", "main"); err == nil {
		t.Error("MergeBase with an empty ref must be refused")
	}
	if _, err := MergeBase(ctx, dir, "main", " "); err == nil {
		t.Error("MergeBase with a whitespace ref must be refused")
	}
	if err := Checkout(ctx, dir, ""); err == nil {
		t.Error("Checkout(\"\") must be refused")
	}
	if _, _, _, err := FileAt(ctx, dir, "", "a.go", 4096); err == nil {
		t.Error("FileAt with an empty sha must be refused")
	}
	if _, err := ListFilesAt(ctx, dir, ""); err == nil {
		t.Error("ListFilesAt(\"\") must be refused")
	}
	if _, err := Diff(ctx, dir, "", "HEAD", 80_000); err == nil {
		t.Error("Diff with an empty from must be refused")
	}
	if _, err := Diff(ctx, dir, "HEAD", "", 80_000); err == nil {
		t.Error("Diff with an empty to must be refused")
	}
	// The empty branch of guardRef carries the same typed refusal as the
	// dash-leading one: ErrBadRef, and never a git refusal (git never ran).
	if _, err := BehindCount(ctx, dir, ""); !errors.Is(err, ErrBadRef) || IsGitRefusal(err) {
		t.Errorf("BehindCount(\"\") = %v, want ErrBadRef and not a git refusal", err)
	}
	if _, err := BehindCountTo(ctx, dir, " ", "HEAD"); !errors.Is(err, ErrBadRef) {
		t.Errorf("BehindCountTo(whitespace) = %v, want errors.Is ErrBadRef", err)
	}
	// Sanity: the guard did not break a real ref.
	if n, err := BehindCount(ctx, dir, "HEAD"); err != nil || n != 0 {
		t.Fatalf("BehindCount(HEAD) = %d, %v; want 0, nil", n, err)
	}
}

// TestMain isolates every git fixture from the developer's global config (see
// app_test.go's TestMain for why).
func TestMain(m *testing.M) {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

// git C-quotes any path outside ASCII by default ("docs/r\303\251sum\303\251.md"),
// and every listing here is compared as a string: a citation to docs/résumé.md
// was marked broken, the file picker offered the escaped form, and the churn
// table showed octal. gitCmd sets core.quotePath=false once for every command.
func TestGitListsNonASCIIPathsVerbatim(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.MkdirAll(filepath.Join(dir, "docs"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs", "résumé.md"), []byte("# CV\nline two\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "café.txt"), []byte("x\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "unicode names")
	sha, _ := HeadSHA(t.Context(), dir)

	files, err := ListFilesAt(t.Context(), dir, sha)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ResolveUnique(files, "résumé.md"); !ok || got != "docs/résumé.md" {
		t.Errorf("ListFilesAt = %v; ResolveUnique(résumé.md) = %q %v, want docs/résumé.md", files, got, ok)
	}
	wt, err := ListFiles(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(wt, "café.txt") {
		t.Errorf("ListFiles = %v, want the real name café.txt", wt)
	}
	if n, ok, err := FileLinesAt(t.Context(), dir, sha, "docs/résumé.md"); err != nil || !ok || n != 2 {
		t.Errorf("FileLinesAt(docs/résumé.md) = %d %v %v, want 2 lines", n, ok, err)
	}
	churn, err := Churn(t.Context(), dir, 6)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(churn, "docs/résumé.md") || strings.Contains(churn, `\303`) {
		t.Errorf("churn table must show the real path, got:\n%s", churn)
	}
	os.WriteFile(filepath.Join(dir, "naïve.txt"), []byte("z"), 0o644)
	feed, err := Diff(t.Context(), dir, sha, WorktreeRef, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feed, "naïve.txt") || strings.Contains(feed, `\303`) {
		t.Errorf("untracked list must show the real path, got:\n%s", feed)
	}
}

// Every invocation gitCmd builds takes only the locks its operation needs
// (--no-optional-locks, a global option before the subcommand): a background
// `git status` from this app must never contend with the user's own `git
// commit` for .git/index.lock. Pinned on the argv AND on the effect — a tracked
// file whose stat data went stale is exactly what makes a plain status rewrite
// the index opportunistically, so the index bytes must survive Dirty unchanged.
func TestGitCmdNeverTakesOptionalLocks(t *testing.T) {
	cmd := gitCmd(t.Context(), t.TempDir(), "status", "--porcelain")
	if !slices.Contains(cmd.Args, "--no-optional-locks") {
		t.Fatalf("argv %v lacks --no-optional-locks", cmd.Args)
	}
	if i := slices.Index(cmd.Args, "--no-optional-locks"); i > slices.Index(cmd.Args, "status") {
		t.Fatalf("argv %v: --no-optional-locks must precede the subcommand (it is a global option)", cmd.Args)
	}

	dir := testRepo(t)
	stale := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), stale, stale); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if dirty, err := Dirty(t.Context(), dir); err != nil || dirty {
		t.Fatalf("Dirty = %v, %v; want a clean tree", dirty, err)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("Dirty rewrote .git/index — status took the optional index lock")
	}
	if _, err := os.Lstat(index + ".lock"); err == nil {
		t.Error("an index.lock is left behind")
	}
}
