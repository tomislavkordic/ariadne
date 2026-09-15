package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"clew/internal/agent"
	"clew/internal/config"
	"clew/internal/module"
	"clew/internal/project"
	"clew/internal/report"
	"clew/internal/run"
)

// resolveCitation must refuse any agent-cited path that escapes the repo,
// lexically (../, absolute) and via symlinks, while accepting in-repo files.
func TestResolveCitationRejectsEscapes(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A symlink inside the repo pointing at a sibling dir outside it.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}

	// In-repo file resolves and stays inside.
	got, err := resolveCitation(t.Context(), repo, "a.go")
	if err != nil {
		t.Fatalf("in-repo citation rejected: %v", err)
	}
	if real, _ := filepath.EvalSymlinks(repo); !withinRoot(real, got) {
		t.Errorf("resolved %q is not within repo %q", got, real)
	}

	for _, rel := range []string{
		"../../etc/passwd", // lexical traversal
		"/etc/passwd",      // absolute (Join keeps it under root, Stat fails → not found)
		"link/secret.txt",  // symlink escape (passes lexical, caught by EvalSymlinks)
	} {
		if _, err := resolveCitation(t.Context(), repo, rel); err == nil {
			t.Errorf("resolveCitation(t.Context(), %q) = nil error, want refusal", rel)
		}
	}
}

// verifyBody classifies each cited file:line against the repo at a commit:
// ok / out_of_range / missing, with range citations deduped to the widest end.
func TestVerifyBody(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "foo.go"), []byte("1\n2\n3\n4\n5\n"), 0o644) // 5 lines
	git("add", ".")
	git("commit", "-qm", "first")
	sha, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	// foo.go:2 ok; foo.go:3-99 → (foo.go,3) with end 99 > 5 → out_of_range;
	// foo.go:99 out_of_range; nope.go:1 missing. The absolute citation names
	// THIS checkout (agents cite the path they actually read), reaches the
	// extractor without its leading "/" (citationRe can't match one), and must
	// fold onto the tracked foo.go rather than count as missing. src/foo.go is
	// the fold's guard case: a hallucinated deeper path whose tail is tracked
	// must stay missing, never verify "ok" against a file the agent never read.
	absCite := strings.TrimPrefix(repo, "/") + "/foo.go"
	body := "See foo.go:2, foo.go:3-99, foo.go:99, /" + absCite + ":4, src/foo.go:1, and nope.go:1."
	rep, err := verifyBody(t.Context(), repo, sha, body)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.SHAKnown {
		t.Fatal("SHAKnown should be true for a real commit")
	}
	got := map[string]string{}
	for _, r := range rep.Results {
		got[fmt.Sprintf("%s:%d", r.File, r.Line)] = r.Status
	}
	want := map[string]string{
		"foo.go:2":     "ok",
		"foo.go:3":     "out_of_range", // deduped from foo.go:3-99, widest end wins
		"foo.go:99":    "out_of_range",
		absCite + ":4": "ok",      // this checkout's absolute path folds onto foo.go
		"src/foo.go:1": "missing", // hallucinated deeper path — no fold, no green badge
		"nope.go:1":    "missing",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: status %q, want %q", k, got[k], w)
		}
	}
	for _, r := range rep.Results {
		if r.File == absCite && r.Resolved != "foo.go" {
			t.Errorf("absolute citation: Resolved=%q, want foo.go", r.Resolved)
		}
	}
	if rep.Total != 6 || rep.OK != 2 || rep.Broken != 4 {
		t.Errorf("totals: Total=%d OK=%d Broken=%d, want 6/2/4", rep.Total, rep.OK, rep.Broken)
	}

	// A commit no longer in history makes citations unverifiable, not an error.
	unknown, err := verifyBody(t.Context(), repo, "0000000000000000000000000000000000000000", body)
	if err != nil {
		t.Fatal(err)
	}
	if unknown.SHAKnown || len(unknown.Results) != 0 {
		t.Errorf("unknown SHA: want SHAKnown=false and no results, got %+v", unknown)
	}
}

// When the tree listing fails, an absent exact path must report "unverified",
// NOT "missing". The listing is what turns a bare citation (api.go) into a
// resolved one (internal/api/api.go), so without it the check never completes —
// and "missing" is a definite claim, rendered in red, that a file the reader can
// open is not in the commit.
//
// Not a theoretical failure: gitOut deliberately REFUSES a partial answer past
// its 8MiB ceiling so ResolveUnique can never call an ambiguous path unique, so
// a large enough repository fails this listing by design. Reproduced here the
// deterministic way — delete the commit's tree object, which leaves rev-parse
// (commit object only) succeeding while ls-tree and git show both fail.
func TestVerifyBodyReportsUnverifiedWhenTreeListingFails(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "internal", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A bare citation whose resolution depends entirely on the listing.
	if err := os.WriteFile(filepath.Join(repo, "internal", "api", "api.go"), []byte("1\n2\n3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "first")
	sha := git("rev-parse", "HEAD")

	// Sanity: with the tree intact the bare citation resolves and verifies.
	before, err := verifyBody(t.Context(), repo, sha, "see api.go:2")
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Results) != 1 || before.Results[0].Status != "ok" {
		t.Fatalf("precondition: want the bare citation to resolve to ok, got %+v", before.Results)
	}
	if before.Results[0].Resolved != "internal/api/api.go" {
		t.Fatalf("precondition: want it resolved to the deeper path, got %q", before.Results[0].Resolved)
	}

	// Now break exactly the listing.
	tree := git("rev-parse", "HEAD^{tree}")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatalf("removing the tree object: %v", err)
	}

	got, err := verifyBody(t.Context(), repo, sha, "see api.go:2")
	if err != nil {
		t.Fatalf("a failed listing must degrade, not error: %v", err)
	}
	if !got.SHAKnown {
		t.Fatal("the commit is still resolvable, so SHAKnown must stay true")
	}
	if len(got.Results) != 1 {
		t.Fatalf("want 1 result, got %d", len(got.Results))
	}
	if s := got.Results[0].Status; s != "unverified" {
		t.Errorf("status = %q, want \"unverified\" — %q asserts the file is not in the commit, which is false here", s, s)
	}
	if got.Broken != 0 {
		t.Errorf("Broken = %d, want 0: an incomplete check is not a broken citation", got.Broken)
	}
	if got.Unverified != 1 {
		t.Errorf("Unverified = %d, want 1", got.Unverified)
	}
	if got.OK+got.Broken+got.Unverified != got.Total {
		t.Errorf("OK(%d)+Broken(%d)+Unverified(%d) != Total(%d)",
			got.OK, got.Broken, got.Unverified, got.Total)
	}
}

// Citation verification spends a git subprocess per DISTINCT cited path, and
// the citations come from untrusted content — agent output shaped by the
// repository, or (for a published doc) a file the repo simply committed. So the
// work has to be bounded on the dimension that actually grows: subprocesses
// spawned, not bytes kept. Without the cap, half a megabyte of "aN.go:1"
// citations makes opening one document spawn tens of thousands of sequential
// git processes, uncancellable and with no progress shown.
//
// Asserting the file cap IS asserting the subprocess bound: the budget gates
// entry to the only block that shells out (one FileLinesAt per new path, plus
// the resolve fallback), so a document can never cost more git than this.
// Citations past the budget must still be REPORTED — as "unverified", never as
// "missing", which would call a perfectly good citation broken.
func TestVerifyBodyBoundsSubprocessFanout(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")

	// Every cited file exists and has the cited line, so anything the verifier
	// actually looked at is unambiguously "ok" — and everything else is exactly
	// what the cap refused to spend git on.
	const extra = 5
	n := maxVerifiedFiles + extra
	var body strings.Builder
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("f%03d.go", i)
		if err := os.WriteFile(filepath.Join(repo, name), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&body, "see %s:1\n", name)
	}
	git("add", ".")
	git("commit", "-qm", "many")
	sha, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := verifyBody(t.Context(), repo, sha, body.String())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Total != n {
		t.Errorf("Total = %d, want %d — every citation must be reported, capped or not", rep.Total, n)
	}
	if rep.OK != maxVerifiedFiles {
		t.Errorf("OK = %d, want %d (the verification budget, all of which resolve here)", rep.OK, maxVerifiedFiles)
	}
	if rep.Unverified != extra {
		t.Errorf("Unverified = %d, want %d", rep.Unverified, extra)
	}
	if rep.Broken != 0 {
		t.Errorf("Broken = %d, want 0 — an unchecked citation is not a broken one", rep.Broken)
	}
	if rep.OK+rep.Broken+rep.Unverified != rep.Total {
		t.Errorf("OK(%d)+Broken(%d)+Unverified(%d) != Total(%d); the UI derives counts from this identity",
			rep.OK, rep.Broken, rep.Unverified, rep.Total)
	}
	if len(rep.Results) != n {
		t.Errorf("len(Results) = %d, want %d", len(rep.Results), n)
	}
	// The overflow must be labelled "unverified" specifically: the frontend
	// branches on this string, and "missing" would render it as a red, wavy
	// broken citation the reader is told does not exist.
	for _, r := range rep.Results[maxVerifiedFiles:] {
		if r.Status != "unverified" {
			t.Errorf("%s:%d past the budget has status %q, want \"unverified\"", r.File, r.Line, r.Status)
		}
	}

	// A citation to an ALREADY-verified path costs no git, so it is still
	// answered after the budget is spent — the bound is on work, not results.
	rep2, err := verifyBody(t.Context(), repo, sha, body.String()+"\nand again f000.go:1\n")
	if err != nil {
		t.Fatal(err)
	}
	if rep2.OK != maxVerifiedFiles {
		t.Errorf("re-citing a cached path changed OK to %d, want %d", rep2.OK, maxVerifiedFiles)
	}
}

// ViewFile loads a file's content at a commit for the in-app source viewer:
// exact tracked paths; bare/partial citations resolved to a unique deeper path
// (Path rewritten) the same way verifyBody resolves them; empty sha → HEAD; and
// an absent path or a commit gone from history degrade to Exists=false with NO
// error, so the UI falls back to "open in editor" rather than surfacing a crash.
func TestViewFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate ~/.clew
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	mkfile := func(rel, body string) {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkfile("main.go", "package main\n\nfunc main() {}\n")
	mkfile("internal/api/api.go", "package api\n") // deep path, for bare-citation resolution
	git("add", ".")
	git("commit", "-qm", "first")
	sha, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}

	// Exact tracked path at the SHA: content read, Path unchanged, SHA echoed.
	if v, err := a.ViewFile(p.ID, sha, "main.go"); err == nil && v.MaxBytes != maxViewBytes {
		t.Errorf("FileView.MaxBytes = %d, want the viewer's cap %d (invariant 21)", v.MaxBytes, maxViewBytes)
	}
	if v, err := a.ViewFile(p.ID, sha, "main.go"); err != nil {
		t.Fatal(err)
	} else if !v.Exists || !v.CommitKnown || v.Path != "main.go" || v.SHA != sha || !strings.Contains(v.Content, "func main()") {
		t.Errorf("exact path: %+v", v)
	}

	// A bare citation resolves to the unique deeper path, with Path rewritten —
	// the App-layer resolver that mirrors verifyBody (and could silently drift).
	if v, err := a.ViewFile(p.ID, sha, "api.go"); err != nil {
		t.Fatal(err)
	} else if !v.Exists || v.Path != "internal/api/api.go" || !strings.Contains(v.Content, "package api") {
		t.Errorf("bare-path resolve: %+v", v)
	}

	// Empty sha reads HEAD and echoes the resolved commit.
	if v, err := a.ViewFile(p.ID, "", "main.go"); err != nil {
		t.Fatal(err)
	} else if !v.Exists || v.SHA != sha || !strings.Contains(v.Content, "package main") {
		t.Errorf("empty sha → HEAD: %+v", v)
	}

	// An absent path degrades to Exists=false, no error.
	if v, err := a.ViewFile(p.ID, sha, "nope.go"); err != nil {
		t.Fatalf("absent path should not error: %v", err)
	} else if v.Exists || !v.CommitKnown {
		t.Errorf("absent path should be Exists=false at a KNOWN commit: %+v", v)
	}

	// A commit no longer in history degrades to Exists=false, no error.
	if v, err := a.ViewFile(p.ID, "0000000000000000000000000000000000000000", "main.go"); err != nil {
		t.Fatalf("unknown commit should not error: %v", err)
	} else if v.Exists || v.CommitKnown {
		// The two absences must stay distinguishable: the viewer says "commit
		// gone from this clone" here, not "file moved since".
		t.Errorf("unknown commit should be Exists=false AND CommitKnown=false: %+v", v)
	}
}

// SearchReports must mark a capped sweep PARTIAL: stopping at the hit cap
// leaves later reports unread, and "no more matches" and "we stopped reading"
// must not look alike in a search box (the same rule the byte budget already
// follows).
func TestSearchReportsCapIsPartial(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate ~/.clew
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	// 45 matching reports: five more than the 40-hit cap.
	for i := 0; i < 45; i++ {
		id := fmt.Sprintf("m%02d", i)
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: id, RunID: "run-" + id,
			Decl: module.ReportDecl{ID: id, Title: id, Kind: module.KindMarkdown},
			SHA:  "abc1234def", Body: "the needle is here\n", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{projects: projReg, store: store}
	res, err := a.SearchReports(p.ID, "needle")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 40 {
		t.Fatalf("hits = %d, want the 40 cap", len(res.Hits))
	}
	if !res.Partial {
		t.Error("a capped sweep left reports unread but was not marked partial")
	}
}

// FileMentions builds the reverse citation index: bare and full-path citations
// resolve to the same file and group together; duplicate tokens within one
// report count once; fenced and non-markdown citations are excluded; entries
// sort most-mentioned first; and each mention carries its prose snippet.
func TestFileMentions(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate ~/.clew
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	mkfile := func(rel string) {
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mkfile("internal/run/engine.go")
	mkfile("decode.go")
	mkfile("untouched.go") // tracked but never cited → a coverage gap
	git("add", ".")
	git("commit", "-qm", "first")

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	save := func(id, title string, kind module.ReportKind, body string) {
		t.Helper()
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: id, RunID: "run-" + id, Decl: module.ReportDecl{ID: id, Title: title, Kind: kind}, SHA: "abc1234def", Body: body, Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // distinct CreatedAt for stable ordering
	}

	// A: engine bare + the same token again (deduped) + a decode range + an
	// absolute decode citation naming THIS checkout (its leading "/" never
	// reaches the extractor) that must merge into decode.go's entry, not index
	// as its own file.
	save("overview", "Overview", module.KindMarkdown,
		"The engine lives in engine.go:10 and engine.go:10 again.\n"+
			"Decoding is in decode.go:5-8.\n"+
			"Also cited absolutely: "+repo+"/decode.go:7.")
	// B: engine by FULL path (must group with A's bare engine.go) + a fenced
	// citation that must be excluded.
	save("tour", "Tour", module.KindMarkdown,
		"See internal/run/engine.go:20 for the loop.\n"+
			"```\nengine.go:999\n```\n")
	// A mermaid report whose node text looks like a citation → must be skipped.
	save("architecture", "Context", module.KindMermaid, "graph TD; A[decode.go:1]-->B")

	a := &App{projects: projReg, store: store}
	res, err := a.FileMentions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	idx := res.Entries
	by := map[string]FileIndexEntry{}
	for _, e := range idx {
		by[e.Path] = e
	}

	// Bare engine.go and full internal/run/engine.go resolve to one file; the
	// duplicate token in A counts once, so 2 mentions across 2 reports.
	eng, ok := by["internal/run/engine.go"]
	if !ok {
		t.Fatalf("engine file not indexed; entries: %+v", idx)
	}
	if eng.Count != 2 || eng.Reports != 2 {
		t.Errorf("engine: Count=%d Reports=%d, want 2/2", eng.Count, eng.Reports)
	}
	// The range cite + the folded absolute cite; the mermaid decode.go:1 is excluded.
	if dec := by["decode.go"]; dec.Count != 2 {
		t.Errorf("decode.go: Count=%d, want 2 (absolute cite folded, mermaid excluded)", dec.Count)
	}
	if _, ok := by[strings.TrimPrefix(repo, "/")+"/decode.go"]; ok {
		t.Error("absolute citation indexed as its own file instead of folding onto decode.go")
	}
	for _, e := range idx {
		for _, m := range e.Mentions {
			if m.Cite == "engine.go:999" || m.ModuleID == "architecture" {
				t.Errorf("excluded citation leaked: %+v", m)
			}
		}
	}
	if _, ok := by["untouched.go"]; ok {
		t.Error("uncited tracked file should not be in the index")
	}
	snippetOK := false
	for _, m := range eng.Mentions {
		if strings.Contains(m.Snippet, "engine lives") || strings.Contains(m.Snippet, "for the loop") {
			snippetOK = true
		}
	}
	if !snippetOK {
		t.Errorf("engine mentions missing prose snippet: %+v", eng.Mentions)
	}
	for i := 1; i < len(idx); i++ {
		if idx[i-1].Count < idx[i].Count {
			t.Errorf("index not sorted by mention count desc: %+v", idx)
		}
	}
}

// done() itself records that stopping made the answer partial — both sweeps'
// budget-exhausted breaks rely on that rather than setting the flag again.
func TestScanBudgetDoneMarksPartial(t *testing.T) {
	var b scanBudget
	if b.done() {
		t.Fatal("a fresh budget must not be done")
	}
	if b.partial {
		t.Fatal("a fresh budget must not be partial")
	}
	b.spent = maxScanTotalBytes
	if !b.done() {
		t.Fatal("an exhausted budget must be done")
	}
	if !b.partial {
		t.Error("done() must record that stopping made the answer partial")
	}
}

// A report whose body cannot be read is a report the sweep never saw, so both
// scanners must mark their answer partial: "no mentions" (and "no matches") are
// verdicts, and a report that was skipped must not be able to manufacture one
// for whatever it alone cited.
func TestUnreadableBodyMarksSweepsPartial(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "readable.go"), []byte("package x\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "hidden.go"), []byte("package x\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	save := func(id, body string) {
		t.Helper()
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: id, RunID: "run-" + id, Decl: module.ReportDecl{ID: id, Title: id, Kind: module.KindMarkdown}, SHA: "abc1234def", Body: body, Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	save("overview", "needle prose about readable.go:1 here.")
	save("tour", "only this report cites hidden.go:1.")

	metas, err := store.List(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 {
		t.Fatalf("want 2 metas, got %d", len(metas))
	}
	// Newest first — make the tour's body unreadable while its sidecar stays
	// intact, so the sweep finds the report and fails to open it.
	if err := os.Chmod(metas[0].File, 0); err != nil {
		t.Fatal(err)
	}

	a := &App{projects: projReg, store: store}
	idx, err := a.FileMentions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Entries) == 0 {
		t.Fatal("readable report's citations should still index")
	}
	for _, e := range idx.Entries {
		if e.Path == "hidden.go" {
			t.Errorf("unreadable report's citation indexed anyway: %+v", e)
		}
	}
	if !idx.Partial {
		t.Error("index must be partial when a body was unreadable")
	}

	res, err := a.SearchReports(p.ID, "needle")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("want 1 hit from the readable report, got %+v", res.Hits)
	}
	if !res.Partial {
		t.Error("search must be partial when a body was unreadable")
	}

	// The EMPTY case is why Partial lives on the result, not the first entry:
	// with every body unreadable there is no entry to ride, and an unflagged
	// empty answer would render every tracked file as "no mentions" (and a
	// search as "no results") when nothing was actually read.
	if err := os.Chmod(metas[1].File, 0); err != nil {
		t.Fatal(err)
	}
	idx2, err := a.FileMentions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx2.Entries) != 0 || !idx2.Partial {
		t.Errorf("all bodies unreadable: entries=%d partial=%v, want empty AND partial", len(idx2.Entries), idx2.Partial)
	}
	res2, err := a.SearchReports(p.ID, "needle")
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Hits) != 0 || !res2.Partial {
		t.Errorf("all bodies unreadable: hits=%d partial=%v, want empty AND partial", len(res2.Hits), res2.Partial)
	}
}

// CommitsSince answers "sinceSHA is gone from history" as -1 with NO error,
// and keeps infrastructure failures as errors. The split matters because -1 is
// a definite verdict a caller may act on (the handbook renders "freshness
// unverified"), while acting the same way on a transient failure would present
// "we could not check" as a verdict.
func TestCommitsSinceDistinguishesGoneFromFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package x\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}

	sha, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := a.CommitsSince(p.ID, sha); err != nil || n != 0 {
		t.Errorf("CommitsSince(HEAD) = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := a.CommitsSince(p.ID, "0000000000000000000000000000000000000000"); err != nil || n != -1 {
		t.Errorf("CommitsSince(unknown) = (%d, %v), want (-1, nil): gone-from-history is a typed answer, not an error", n, err)
	}
	// The OTHER half: an infrastructure failure (here, a canceled context) must
	// stay an error — mapping every error to -1 would render "commit not in
	// this clone's history" for a transient failure, the conflation invariant
	// 22 forbids.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	failing := &App{projects: a.projects, ctx: cctx}
	if n, err := failing.CommitsSince(p.ID, sha); err == nil || n == -1 {
		t.Errorf("a failure must remain an error, never the -1 verdict: got (%d, %v)", n, err)
	}
}

// SetReview stamps ReviewedAt server-side: fresh on first mark, PRESERVED across
// a note edit that keeps the mark, cleared on unmark, fresh again on re-mark.
// (The store layer is covered by TestStoreReview; this is the App-layer timestamp
// logic, which is the whole reason the stamp isn't trusted from the client.)
func TestSetReview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	m, err := store.Save(report.SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r1", Decl: module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}, SHA: "abc1234def", Body: "body", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}

	// First mark → ReviewedAt stamped fresh.
	r, err := a.SetReview("p", m.ID, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Reviewed || r.ReviewedAt.IsZero() {
		t.Fatalf("first mark should stamp ReviewedAt, got %+v", r)
	}
	first := r.ReviewedAt

	// A note edit that keeps the mark PRESERVES the original ReviewedAt.
	time.Sleep(2 * time.Millisecond) // so a fresh stamp would differ, catching a regression
	r2, err := a.SetReview("p", m.ID, true, "checked; accurate")
	if err != nil {
		t.Fatal(err)
	}
	if !r2.ReviewedAt.Equal(first) {
		t.Errorf("note edit must preserve ReviewedAt: was %v, now %v", first, r2.ReviewedAt)
	}
	if r2.Note != "checked; accurate" {
		t.Errorf("note not saved: %+v", r2)
	}

	// Unmark → reviewed false and ReviewedAt cleared.
	r3, err := a.SetReview("p", m.ID, false, "checked; accurate")
	if err != nil {
		t.Fatal(err)
	}
	if r3.Reviewed || !r3.ReviewedAt.IsZero() {
		t.Errorf("unmark should clear reviewed + ReviewedAt, got %+v", r3)
	}

	// Re-mark → a fresh stamp, not the original.
	r4, err := a.SetReview("p", m.ID, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r4.ReviewedAt.IsZero() || r4.ReviewedAt.Equal(first) {
		t.Errorf("re-mark should stamp fresh ReviewedAt, got %v (first was %v)", r4.ReviewedAt, first)
	}

	// Unknown report errors.
	if _, err := a.SetReview("p", "nope", true, ""); err == nil {
		t.Error("SetReview on unknown report should error")
	}
}

func TestPublishName(t *testing.T) {
	cases := map[string]string{
		"overview":             "overview.md",
		"architecture-context": "architecture-context.md",
		"../../etc":            "etc.md",         // path components stripped by filepath.Base
		"a/b":                  "b.md",           // Base keeps the last segment only
		"weird name!":          "weird-name-.md", // unsafe chars become '-'
		"":                     "report.md",      // Base("") is ".", guarded to a fallback
	}
	for in, want := range cases {
		if got := publishName(in); got != want {
			t.Errorf("publishName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPublishedDoc(t *testing.T) {
	when := time.Date(2026, 7, 16, 10, 0, 0, 0, time.UTC)

	md := publishedDoc(report.Meta{
		ModuleID: "overview", SHA: "abcdef1234", Kind: "markdown",
		Title: "Overview", CreatedAt: when,
	}, "# Overview\n\nbody\n")
	if !strings.Contains(md, "module `overview`") ||
		!strings.Contains(md, "commit `abcdef1`") ||
		!strings.Contains(md, "2026-07-16") {
		t.Errorf("markdown doc missing provenance: %q", md)
	}
	if !strings.Contains(md, "# Overview\n\nbody") {
		t.Errorf("markdown body should pass through verbatim: %q", md)
	}

	mm := publishedDoc(report.Meta{
		ModuleID: "architecture", SHA: "abcdef1234", Kind: "mermaid",
		Title: "Context", CreatedAt: when,
	}, "graph TD;A-->B")
	if !strings.Contains(mm, "# Context\n\n```mermaid\ngraph TD;A-->B\n```") {
		t.Errorf("mermaid should be fenced under the title: %q", mm)
	}

	js := publishedDoc(report.Meta{
		ModuleID: "x", SHA: "abcdef1234", Kind: "json",
		Title: "Data", CreatedAt: when,
	}, "{\"a\":1}")
	if !strings.Contains(js, "```json\n{\"a\":1}\n```") {
		t.Errorf("json should be fenced: %q", js)
	}

	// A report generated from a dirty tree says so in the header a teammate
	// reads — it is the only place a reader of the committed file could learn
	// that it also describes work that was never committed.
	//
	// The note must NOT break provenance parsing: it goes after the date, and
	// ParsePublished anchors only module/commit/date while letting the
	// surrounding prose drift. If that ever stops holding, every published doc
	// silently becomes "provenance unknown" — dated by nothing, sorted last.
	dirty := publishedDoc(report.Meta{
		ModuleID: "overview", SHA: "abcdef1234", Kind: "markdown",
		Title: "Overview", CreatedAt: when, Dirty: true,
	}, "# Overview\n\nbody\n")
	if !strings.Contains(dirty, "uncommitted changes") {
		t.Errorf("a dirty-tree report must disclose it in the header: %q", dirty)
	}
	parsed := report.ParsePublished("overview.md", dirty)
	if !parsed.ProvenanceOK {
		t.Errorf("the dirty note broke provenance parsing: %q", dirty)
	}
	if parsed.ModuleID != "overview" || parsed.SHA != "abcdef1" || parsed.Date != "2026-07-16" {
		t.Errorf("provenance fields wrong after the dirty note: %+v", parsed)
	}
	// And a clean report gains no note at all.
	if strings.Contains(md, "uncommitted") {
		t.Errorf("a clean report must not mention uncommitted changes: %q", md)
	}
}

// PublishReport must refuse to write through a .clew/reports symlink that a
// cloned repo committed to redirect the write outside the project tree.
func TestReportsDirRejectsSymlinkEscape(t *testing.T) {
	// Normal repo: .clew/reports resolves inside → allowed, dir created.
	repo := t.TempDir()
	dir, err := reportsDir(repo)
	if err != nil {
		t.Fatalf("normal reportsDir rejected: %v", err)
	}
	if filepath.Base(dir) != "reports" {
		t.Errorf("unexpected reports dir: %q", dir)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("reports dir not created: %v", err)
	}

	// Hostile repo: .clew/reports -> an external directory.
	repo2 := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo2, ".clew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo2, ".clew", "reports")); err != nil {
		t.Fatal(err)
	}
	if _, err := reportsDir(repo2); err == nil {
		t.Error("reportsDir must refuse a .clew/reports symlink escaping the repo")
	}

	// Hostile repo, harder case: .clew ITSELF is a symlink out of the tree, and
	// the reports dir does not exist yet. MkdirAll follows the symlinked parent,
	// so a check performed only after creation would already have created
	// <outside>/reports. Refuse AND leave nothing behind.
	repo3 := t.TempDir()
	outside3 := t.TempDir()
	if err := os.Symlink(outside3, filepath.Join(repo3, ".clew")); err != nil {
		t.Fatal(err)
	}
	if _, err := reportsDir(repo3); err == nil {
		t.Error("reportsDir must refuse a .clew symlink escaping the repo")
	}
	if _, err := os.Stat(filepath.Join(outside3, "reports")); !os.IsNotExist(err) {
		t.Errorf("reportsDir created a directory outside the repo (stat err=%v)", err)
	}

	// A symlinked .clew pointing back INSIDE the repo is fine (not an escape).
	repo4 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo4, "real-clew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo4, "real-clew"), filepath.Join(repo4, ".clew")); err != nil {
		t.Fatal(err)
	}
	if _, err := reportsDir(repo4); err != nil {
		t.Errorf("a .clew symlink resolving inside the repo must be allowed: %v", err)
	}
}

// PublishReport reads a report from the store and writes it into the repo at a
// STABLE path, so re-publishing the same report overwrites in place (a clean
// diff), not a second file.
func TestPublishReportWritesToRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate the store + project registry under ~/.clew
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err) // project.Add only requires a .git dir to exist
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	m, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: "overview", RunID: "run1", Decl: module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}, SHA: "abc1234def", Body: "# Overview\n\nbody line\n", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}})
	if err != nil {
		t.Fatal(err)
	}

	a := &App{projects: projReg, store: store}
	rel, err := a.PublishReport(p.ID, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(".clew", "reports", "overview.md"); rel != want {
		t.Errorf("rel = %q, want %q", rel, want)
	}
	// 0644 on purpose — a committable file, deliberately looser than the 0600
	// exports (invariant 22): assert it is NOT the export permission.
	if fi, err := os.Stat(filepath.Join(repo, rel)); err != nil || fi.Mode().Perm() == exportPerm {
		t.Errorf("a published file must be shareable (not %o): %v %v", exportPerm, fi.Mode().Perm(), err)
	}
	body, err := os.ReadFile(filepath.Join(repo, rel))
	if err != nil {
		t.Fatalf("published file missing: %v", err)
	}
	if s := string(body); !strings.Contains(s, "Generated by Ariadne") ||
		!strings.Contains(s, "# Overview\n\nbody line") {
		t.Errorf("published content missing provenance or body:\n%s", s)
	}

	// Re-publish the same report → same file overwritten, not a second file.
	if _, err := a.PublishReport(p.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(repo, ".clew", "reports"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("re-publish should overwrite in place; found %d files", len(entries))
	}
}

// Round-trip: a report published into a repo must read back with its provenance
// and its staleness against HEAD — the loop that turns publishing from a
// one-way export into a shared knowledge base.
func TestPublishedReportsRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "first")
	firstSHA, _ := project.HeadSHA(t.Context(), repo)

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, store: store}

	// A repo that publishes nothing lists empty — not an error, and it must not
	// create .clew/reports in the user's working tree just by being opened.
	got, err := a.ListPublishedReports(p.ID)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty repo: got %d reports, err %v", len(got), err)
	}
	if _, serr := os.Stat(filepath.Join(repo, ".clew")); !os.IsNotExist(serr) {
		t.Error("listing must not create .clew in the working tree")
	}

	// Publish a real report, then move HEAD on so it is measurably stale.
	decl := module.ReportDecl{ID: "overview", Title: "Project overview", Kind: module.KindMarkdown}
	m, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: "overview", RunID: "run1", Decl: decl, SHA: firstSHA, Body: "# Project overview\n\nIt is a thing.\n", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{CostUSD: 0.1, Model: "m"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.PublishReport(p.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "b.txt"), []byte("two\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "second")

	got, err = a.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 published report, got %d", len(got))
	}
	pr := got[0]
	if !pr.ProvenanceOK || pr.ModuleID != "overview" || pr.SHA != report.Short(firstSHA) {
		t.Errorf("provenance = %+v, want module=overview sha=%s", pr.Published, report.Short(firstSHA))
	}
	if pr.Title != "Project overview" {
		t.Errorf("title = %q", pr.Title)
	}
	if !pr.SHAKnown || pr.Behind != 1 {
		t.Errorf("staleness = behind %d known %v, want behind 1 known true", pr.Behind, pr.SHAKnown)
	}
	if pr.Path != filepath.Join(".clew", "reports", "overview.md") {
		t.Errorf("path = %q", pr.Path)
	}

	// Reading one by name returns the body.
	one, err := a.ReadPublishedReport(p.ID, "overview.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(one.Body, "It is a thing.") || one.Behind != 1 {
		t.Errorf("read = %+v", one.Published)
	}

	// A crafted name must not walk out of the published directory.
	for _, bad := range []string{"../../../etc/passwd", "sub/overview.md", ".."} {
		if _, err := a.ReadPublishedReport(p.ID, bad); err == nil {
			t.Errorf("ReadPublishedReport(%q) was accepted", bad)
		}
	}
}

// A cloned repo can commit `.clew/reports` as a symlink pointing out of the
// tree; reading through it would pull arbitrary local files in and present them
// as the team's reports.
func TestPublishedReportsRefuseSymlinkEscape(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.md"), []byte("# secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".clew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".clew", "reports")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}

	if _, err := a.ListPublishedReports(p.ID); err == nil {
		t.Error("listing through an escaping symlink must be refused")
	}
	if _, err := a.ReadPublishedReport(p.ID, "secret.md"); err == nil {
		t.Error("reading through an escaping symlink must be refused")
	}
}

// A published report's citations are only safe to make clickable if they can be
// checked against the commit its header names. All three outcomes must be
// distinguishable: verifiable, no parseable provenance, and a commit this clone
// does not have — the last two leave the citations as plain text.
func TestVerifyPublishedReport(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "foo.go"), []byte("1\n2\n3\n"), 0o644) // 3 lines
	git("add", ".")
	git("commit", "-qm", "first")
	sha, _ := project.HeadSHA(t.Context(), repo)

	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}
	pubDir := filepath.Join(repo, ".clew", "reports")
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(pubDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	header := func(short string) string {
		return "> _Generated by Ariadne — module `overview`, commit `" + short +
			"`, 2026-07-01. x._\n\n"
	}

	// 1. Verifiable: cited against a commit we have — good and bad lines classify.
	write("ok.md", header(report.Short(sha))+"# T\n\nSee foo.go:2 and foo.go:99.\n")
	cr, err := a.VerifyPublishedReport(p.ID, "ok.md")
	if err != nil {
		t.Fatal(err)
	}
	if !cr.SHAKnown || cr.Total != 2 || cr.OK != 1 || cr.Broken != 1 {
		t.Errorf("verifiable: %+v, want SHAKnown with 2 total / 1 ok / 1 broken", cr)
	}

	// 2. No parseable provenance: nothing to verify against, and NOT an error —
	//    the reader still gets the document, just without clickable citations.
	write("bare.md", "# Hand-written\n\nSee foo.go:2.\n")
	cr, err = a.VerifyPublishedReport(p.ID, "bare.md")
	if err != nil {
		t.Fatalf("unparseable provenance must not error: %v", err)
	}
	if cr.SHAKnown || len(cr.Results) != 0 {
		t.Errorf("no provenance: %+v, want SHAKnown=false and no results", cr)
	}

	// 3. A commit this clone doesn't have (published from a fork, or rewritten).
	write("fork.md", header("0000000")+"# T\n\nSee foo.go:2.\n")
	cr, err = a.VerifyPublishedReport(p.ID, "fork.md")
	if err != nil {
		t.Fatalf("unknown commit must degrade, not error: %v", err)
	}
	if cr.SHAKnown || len(cr.Results) != 0 {
		t.Errorf("unknown commit: %+v, want SHAKnown=false", cr)
	}

	// A crafted name is refused here too, not just on the read path.
	if _, err := a.VerifyPublishedReport(p.ID, "../../etc/passwd"); err == nil {
		t.Error("VerifyPublishedReport accepted a traversal name")
	}
}

// The published read must be bounded by the READ, not by trimming afterwards: a
// repo can commit a huge .md, and pulling it fully into memory before capping
// would spike once per file on every project open.
func TestReadPublishedFileBoundsTheRead(t *testing.T) {
	dir := t.TempDir()
	// 3x the cap, all newlines, so CutClean has a line boundary to cut on.
	big := strings.Repeat("filler line\n", (maxPublishedBytes*3)/12)
	if err := os.WriteFile(filepath.Join(dir, "big.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	body, truncated, err := readPublishedFile(dir, "big.md", maxPublishedBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("an oversized file must report truncated")
	}
	if len(body) > maxPublishedBytes {
		t.Errorf("body is %d bytes, over the %d cap", len(body), maxPublishedBytes)
	}
	if !strings.HasSuffix(body, "filler line") {
		t.Errorf("truncation must land on a line boundary, got tail %q",
			body[max(0, len(body)-20):])
	}
	// A file that fits is returned whole and unflagged.
	if err := os.WriteFile(filepath.Join(dir, "small.md"), []byte("# T\n\nshort\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, tr, _ := readPublishedFile(dir, "small.md", maxPublishedBytes); tr || b != "# T\n\nshort\n" {
		t.Errorf("small file = %q truncated=%v, want it verbatim", b, tr)
	}
}

// The listing carries headers only — keeping bodies would ship every published
// file's full text over the bridge on each project open — and it reports how
// many files the cap dropped rather than truncating silently.
// A published file that cannot be read is LISTED as unreadable, not hidden.
// Dropping unreadable entries makes a directory where every entry is unreadable
// indistinguishable from a repo that publishes nothing, and a teammate's report
// vanishes without a trace. A symlinked entry is the
// deterministic case — readPublishedFile refuses anything not a regular file.
func TestListPublishedListsUnreadableRatherThanHiding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	pubDir := filepath.Join(repo, ".clew", "reports")
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The directory's only entry is a symlink, so NOTHING here is readable.
	if err := os.Symlink(filepath.Join(repo, "absent.md"), filepath.Join(pubDir, "overview.md")); err != nil {
		t.Fatal(err)
	}
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}

	list, err := a.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("listed %d entries, want 1 — an unreadable file must still appear", len(list))
	}
	if !list[0].Unreadable {
		t.Errorf("entry must be marked Unreadable: %+v", list[0])
	}
	if list[0].Title != "overview" {
		t.Errorf("title = %q, want the file-name fallback %q", list[0].Title, "overview")
	}
	if list[0].Body != "" || list[0].ProvenanceOK {
		t.Errorf("an unreadable entry carries no body or provenance: %+v", list[0])
	}
}

func TestListPublishedIsHeadersOnlyAndReportsSkips(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	pubDir := filepath.Join(repo, ".clew", "reports")
	if err := os.MkdirAll(pubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// One more than the cap, each with a real body.
	for i := 0; i < maxPublishedFiles+3; i++ {
		body := fmt.Sprintf("# Doc %03d\n\nbody text that must not be listed\n", i)
		if err := os.WriteFile(filepath.Join(pubDir, fmt.Sprintf("d%03d.md", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}

	list, err := a.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxPublishedFiles {
		t.Fatalf("listed %d, want the cap %d", len(list), maxPublishedFiles)
	}
	for _, r := range list {
		if r.Body != "" {
			t.Fatalf("%s: listing carries a body (%d bytes) — it must be headers only",
				r.Name, len(r.Body))
		}
		if r.Title == "" {
			t.Errorf("%s: title should still be derived", r.Name)
		}
	}
	if list[0].Skipped != 3 {
		t.Errorf("Skipped = %d on the first row, want 3 — the cap must not truncate silently", list[0].Skipped)
	}
	// Reading one still returns its body.
	one, err := a.ReadPublishedReport(p.ID, list[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(one.Body, "body text") {
		t.Errorf("ReadPublishedReport must carry the body, got %q", one.Body)
	}
}

// externalURLOK is the guard that stops a link in agent-authored report or Q&A
// prose from handing an arbitrary scheme to the system browser. Every guard in
// this package carries a test (resolveCitation, reportsDir, readPublishedFile,
// and this one) so a refactor cannot quietly drop one.
func TestExternalURLOKRefusesNonHTTP(t *testing.T) {
	for _, ok := range []string{
		"http://example.com/x",
		"https://example.com/x?q=1#frag",
		"HTTPS://EXAMPLE.COM", // scheme case is not normalized by url.Parse
	} {
		if err := externalURLOK(ok); err != nil {
			t.Errorf("externalURLOK(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{
		"javascript:alert(1)",
		"JavaScript:alert(1)", // a browser treats this as the same scheme
		"file:///etc/passwd",
		"data:text/html,<script>x</script>",
		"vscode://file/etc/passwd",
		"mailto:x@y.z",
		"//example.com", // scheme-relative: no scheme at all
		"example.com/x", // bare host parses with an empty scheme
		"",              // empty
	} {
		if err := externalURLOK(bad); err == nil {
			t.Errorf("externalURLOK(%q) = nil, want refusal", bad)
		}
	}
}

// A branch review must cover only what the branch ADDS over its base — the range
// a pull request shows — which means starting at the merge-base, not at base.
// Pinned here rather than only on project.MergeBase: covering the helper alone
// leaves the suite green when the merge-base step is dropped from ReviewBranch,
// while every review silently grows to include the base's own commits.
func TestReviewFromUsesMergeBase(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.txt", "1\n")
	git("add", ".")
	git("commit", "-qm", "base-1")
	forkPoint, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	// The branch adds one commit from the fork point...
	git("checkout", "-q", "-b", "feature")
	write("b.txt", "b\n")
	git("add", ".")
	git("commit", "-qm", "feature-1")
	// ...while main moves on independently, so base != merge-base.
	git("checkout", "-q", "main")
	write("c.txt", "c\n")
	git("add", ".")
	git("commit", "-qm", "base-2")
	baseTip, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	from := reviewFrom(t.Context(), repo, "feature", "main")
	if from != forkPoint {
		t.Errorf("reviewFrom = %q, want the merge-base %q", from, forkPoint)
	}
	if from == baseTip {
		t.Error("reviewFrom returned the base tip — the review would fold in commits the branch never made")
	}

	// Unrelated histories have no merge-base: fall back to base rather than error.
	git("checkout", "-q", "--orphan", "lonely")
	git("rm", "-q", "-rf", ".")
	write("d.txt", "d\n")
	git("add", ".")
	git("commit", "-qm", "orphan")
	if got := reviewFrom(t.Context(), repo, "lonely", "main"); got != "main" {
		t.Errorf("reviewFrom with no common ancestor = %q, want the base %q", got, "main")
	}
}

// ProjectStaleness costs a git subprocess per distinct stored report SHA, so its
// verdicts are memoized per (project, HEAD) — the answer cannot change while
// HEAD holds still. This pins that the memo is actually consulted, and that a
// HEAD move invalidates it rather than serving a stale verdict forever.
// The staleness memo caches VERDICTS, never failures: a definite count and
// git's own refusal (SHA gone from history) are immutable at a HEAD and are
// cached; an infrastructure failure still renders as stale for that response
// but must not be memoized — caching it would convert one transient git failure
// into a permanent "Predates HEAD" inviting a paid bulk regeneration.
func TestProjectStalenessMemoizesVerdictsNotFailures(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	save := func(mod, sha string) {
		t.Helper()
		decl := module.ReportDecl{ID: mod, Title: mod, Kind: module.KindMarkdown}
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: mod, RunID: "run-" + mod, Decl: decl, SHA: sha, Body: "body", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	// One report at the real HEAD (verdict: current), one at a SHA git refuses
	// (gone from history — verdict: stale). Both verdicts are cacheable; only
	// an infrastructure failure (not synthesizable here without wedging git)
	// must skip the memo — that branch is the `IsGitRefusal` condition itself.
	// The gone-SHA report is saved FIRST so the newest report — the one the
	// headline Behind/Ahead comparison is about — is at the real HEAD, and the
	// counts below exercise the per-report loop alone; the headline's own
	// handling of a refused newest SHA (LatestGone) and of a failure (the
	// whole call errors) is TestProjectStalenessTreatsGoneNewestSHAAsStale's.
	gone := "0000000000000000000000000000000000000000"
	save("codebase-tour", gone)
	save("overview", head)
	a := &App{projects: projects, store: store}

	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.StaleReports != 1 {
		t.Fatalf("StaleReports = %d, want 1 (the gone-SHA report)", st.StaleReports)
	}
	if _, ok := a.staleLookup(p.ID, head, head); !ok {
		t.Error("a definite 'current' verdict must be memoized")
	}
	if stale, ok := a.staleLookup(p.ID, head, gone); !ok || !stale {
		t.Errorf("git's own refusal is a definite verdict and must be memoized as stale, got (%v, %v)", stale, ok)
	}
	// The failure half, through the seam: git FAILS (not refuses) for the gone
	// SHA. That run is UNVERIFIED — not stale, not current — and nothing is
	// memoized for it, so the next refresh asks again.
	failing := &App{projects: projects, store: store, behindCount: func(ctx context.Context, dir, sha, head string) (int, error) {
		if sha == gone {
			return 0, errors.New("wedged repository")
		}
		return project.BehindCountTo(ctx, dir, sha, head)
	}}
	st2, err := failing.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st2.StaleReports != 0 || st2.UnverifiedReports != 1 || len(st2.UnverifiedSHAs) != 1 {
		t.Fatalf("a git FAILURE must count as unverified, never stale: %+v", st2)
	}
	if _, ok := failing.staleLookup(p.ID, head, gone); ok {
		t.Error("a failure must never be memoized")
	}
}

func TestProjectStalenessMemoizesPerHead(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate ~/.clew
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "one")
	firstSHA, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: firstSHA, Body: "body", Subject: "", SpecOrigin: "", Tree: report.TreeClean, Usage: report.Usage{}}); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projects, store: store}

	// First call populates the memo for HEAD == firstSHA. Nothing is behind yet.
	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.StaleReports != 0 {
		t.Fatalf("StaleReports = %d at HEAD, want 0", st.StaleReports)
	}
	if _, cached := a.staleLookup(p.ID, firstSHA, firstSHA); !cached {
		t.Error("verdict was not memoized after the first call")
	}

	// A second call at the same HEAD must agree (and now be served from the memo).
	st2, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st2.StaleReports != st.StaleReports || st2.HeadSHA != st.HeadSHA {
		t.Errorf("memoized call disagreed: %+v vs %+v", st2, st)
	}

	// Move HEAD: the old verdict must be discarded, not reused.
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "two")
	newHead, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, cached := a.staleLookup(p.ID, newHead, firstSHA); cached {
		t.Error("memo survived a HEAD change — it would serve a stale verdict")
	}
	st3, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st3.StaleReports != 1 || len(st3.StaleSHAs) != 1 {
		t.Errorf("after a new commit: StaleReports=%d StaleSHAs=%v, want 1 and one SHA", st3.StaleReports, st3.StaleSHAs)
	}

	// The call above was a cache MISS at the new HEAD. Repeat it warm: the memo
	// short-circuits the subprocess, so StaleSHAs must be driven by the reports
	// walked on THIS pass and not by which SHAs happened to miss the cache —
	// otherwise a warm refresh reports the right count with an empty SHA list and
	// the sidebar quietly stops marking anything stale.
	st4, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st4.StaleReports != st3.StaleReports || len(st4.StaleSHAs) != len(st3.StaleSHAs) {
		t.Errorf("warm cache changed the answer: %+v vs %+v", st4, st3)
	}
	if len(st4.StaleSHAs) != 1 || st4.StaleSHAs[0] != firstSHA {
		t.Errorf("warm StaleSHAs = %v, want [%s]", st4.StaleSHAs, firstSHA)
	}
}

// SaveSettings persists the editable slice of config.json. Three properties
// matter, and each has a failure mode that is silent rather than loud.
// A failed disk write must change NOTHING: a.cfg is what GetSettings shows,
// so mutating it before config.Save leaves memory claiming a value the file
// does not carry and the engine is not enforcing — a user who lowered the
// spend cap would reopen Settings and see the lowered number as if it stuck.
func TestSaveSettingsFailedWriteChangesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := config.Config{
		DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 30,
		MaxRunsPerModule: 25, MaxSpendUSDPerSession: 25,
	}
	if err := config.Save(base); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: base, agentIDs: []string{"claude-code"}}

	// Make the write fail: replace config.json with a DIRECTORY, which the
	// atomic rename cannot displace.
	cfgPath := filepath.Join(home, ".clew", "config.json")
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cfgPath, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := a.SaveSettings(Settings{
		DefaultAgent:          "claude-code",
		MaxConcurrentRuns:     2,
		MaxRunMinutes:         30,
		MaxRunsPerModule:      25,
		MaxSpendUSDPerSession: 5, // the lowered cap that must NOT appear stored
	}); err == nil {
		t.Fatal("SaveSettings must surface the failed write")
	}
	if got := a.GetSettings(); got.MaxSpendUSDPerSession != 25 {
		t.Errorf("after a failed save GetSettings shows %v, want the pre-save 25 — memory diverged from disk", got.MaxSpendUSDPerSession)
	}
}

func TestSaveSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	// Start from a config that already carries module hide/show preferences —
	// the state every real installation is in after one eye-toggle.
	base := config.Config{
		DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 30,
		MaxRunsPerModule: 25, MaxSpendUSDPerSession: 25,
		ModuleOverrides: map[string]bool{"hotspots": false, "architecture": true},
	}
	if err := config.Save(base); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: base, agentIDs: []string{"claude-code"}}

	// (1) Out-of-range numbers are CLAMPED, and the clamped values come back —
	// the UI shows what was stored, not what was submitted.
	got, err := a.SaveSettings(Settings{
		DefaultAgent:          "claude-code",
		MaxConcurrentRuns:     5000, // past the engine's hard ceiling
		MaxRunMinutes:         -1,   // negative is meaningless; 0 means "off"
		MaxRunsPerModule:      -7,
		MaxSpendUSDPerSession: -3,
		MaxSpendUSDPerMonth:   -9,
	})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if got.MaxConcurrentRuns != run.MaxConcurrency {
		t.Errorf("MaxConcurrentRuns = %d, want it clamped to %d", got.MaxConcurrentRuns, run.MaxConcurrency)
	}
	if got.MaxRunMinutes != 0 || got.MaxRunsPerModule != 0 || got.MaxSpendUSDPerSession != 0 || got.MaxSpendUSDPerMonth != 0 {
		t.Errorf("negatives must clamp to 0, got %+v", got)
	}
	// The turn limit clamps the OTHER way: 0 is not "off" for it — a zero
	// budget would mean the CLI's own unbounded default to anything forwarding
	// it. Unset must read back as the engine default.
	if got.MaxTurnsPerRun != run.DefaultTurnLimit {
		t.Errorf("MaxTurnsPerRun = %v, want an unset value to read back as the default %d",
			got.MaxTurnsPerRun, run.DefaultTurnLimit)
	}
	// The bounds travel with the values so the UI never hardcodes its own copy.
	if got.MaxConcurrency != run.MaxConcurrency || len(got.Agents) == 0 {
		t.Errorf("Settings must carry its bounds, got MaxConcurrency=%d Agents=%v",
			got.MaxConcurrency, got.Agents)
	}
	if got.MaxTurnLimit != run.MaxTurnLimit {
		t.Errorf("MaxTurnLimit = %v, want the real bound %v",
			got.MaxTurnLimit, run.MaxTurnLimit)
	}
	// (2) It round-trips to disk — a form that only updated memory would look
	// like it worked and forget everything on restart.
	reloaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.MaxConcurrentRuns != run.MaxConcurrency || reloaded.MaxRunsPerModule != 0 {
		t.Errorf("config.json did not receive the saved values: %+v", reloaded)
	}

	// (3) ModuleOverrides SURVIVES. It is not part of this form, so a wholesale
	// replace would silently un-hide every module the user hid.
	if len(reloaded.ModuleOverrides) != 2 ||
		reloaded.ModuleOverrides["hotspots"] != false ||
		reloaded.ModuleOverrides["architecture"] != true {
		t.Errorf("module overrides lost or altered by a settings save: %+v", reloaded.ModuleOverrides)
	}

	// The turn limit's ceiling is enforced, not merely advertised. Saved last
	// of the valid cases: it overwrites the values (2) and (3) assert on.
	high, err := a.SaveSettings(Settings{DefaultAgent: "claude-code", MaxTurnsPerRun: 99999})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if high.MaxTurnsPerRun != run.MaxTurnLimit {
		t.Errorf("MaxTurnsPerRun = %v, want it clamped to %v",
			high.MaxTurnsPerRun, run.MaxTurnLimit)
	}

	// An unknown agent is REFUSED rather than clamped: there is no honest value
	// to substitute, and persisting it would fail every later run at enqueue.
	if _, err := a.SaveSettings(Settings{DefaultAgent: "codex", MaxConcurrentRuns: 2}); err == nil {
		t.Error("SaveSettings accepted an agent this build cannot run")
	}
	after, _ := config.Load()
	if after.DefaultAgent != "claude-code" {
		t.Errorf("a refused save must not touch the file, got default_agent=%q", after.DefaultAgent)
	}
}

// editorArgv turns the configured editor template into argv. The path comes
// from an agent-authored citation, so two properties are load-bearing: a path
// containing spaces must stay ONE argument (substitute after tokenising, not
// before), and nothing is ever handed to a shell, so metacharacters in a path
// are inert data rather than syntax.
func TestEditorArgv(t *testing.T) {
	const spacey = "/Users/me/My Repos/app/main go.go"
	for _, c := range []struct {
		name string
		tmpl string
		file string
		line int
		want []string
	}{
		{"empty template means auto-detect", "", "/a/b.go", 3, nil},
		{"whitespace-only is also auto-detect", "   ", "/a/b.go", 3, nil},
		// A hand-edited template whose COMMAND is a placeholder would exec the
		// cited file itself; refused (nil → the auto-detected editor).
		{"placeholder as the command is refused", "{file} --goto {line}", "/a/b.go", 3, nil},
		{
			"vs code style", "code --goto {file}:{line}", "/a/b.go", 42,
			[]string{"code", "--goto", "/a/b.go:42"},
		},
		{
			"zed style", "zed {file}:{line}", "/a/b.go", 7,
			[]string{"zed", "/a/b.go:7"},
		},
		{
			"jetbrains style, line as its own flag", "idea --line {line} {file}", "/a/b.go", 9,
			[]string{"idea", "--line", "9", "/a/b.go"},
		},
		{
			// No {file}: the file still has to be opened, so it is appended.
			"template without {file}", "open -t", "/a/b.go", 5,
			[]string{"open", "-t", "/a/b.go"},
		},
		{
			// A path with spaces must not be split into several arguments.
			"path with spaces stays one argument", "zed {file}:{line}", spacey, 12,
			[]string{"zed", spacey + ":12"},
		},
		{
			"quoted binary path with spaces", `"/Applications/My Editor.app/Contents/MacOS/ed" {file}`, "/a/b.go", 1,
			[]string{"/Applications/My Editor.app/Contents/MacOS/ed", "/a/b.go"},
		},
		{
			// line 0 (opening a whole file, e.g. a published doc) must not leave a
			// dangling "file:" that some editors reject.
			"no line falls back to 1", "zed {file}:{line}", "/a/b.go", 0,
			[]string{"zed", "/a/b.go:1"},
		},
		{
			// Shell metacharacters are data: there is no shell, so this is one
			// literal argument, not a command substitution.
			"metacharacters are inert", "ed {file}", "/a/$(whoami);rm -rf ~.go", 2,
			[]string{"ed", "/a/$(whoami);rm -rf ~.go"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := editorArgv(c.tmpl, c.file, c.line)
			if len(got) != len(c.want) {
				t.Fatalf("argv = %#v, want %#v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("argv[%d] = %q, want %q (full: %#v)", i, got[i], c.want[i], got)
				}
			}
		})
	}
}

// The tool settings are validated at SAVE time so a typo is reported next to
// the field that caused it, rather than surfacing later as a citation click
// that does nothing or a run that claims the CLI is missing.
func TestSaveSettingsValidatesToolPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 2}
	if err := config.Save(base); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: base, agentIDs: []string{"claude-code"}}
	ok := Settings{DefaultAgent: "claude-code", MaxConcurrentRuns: 2}

	dir := t.TempDir()
	notExec := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(notExec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "myeditor")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	bad := ok
	bad.ClaudePath = filepath.Join(dir, "nope")
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("a nonexistent agent path was accepted")
	}
	bad = ok
	bad.ClaudePath = notExec
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("a non-executable agent path was accepted")
	}
	bad = ok
	bad.CodexPath = filepath.Join(dir, "nope")
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("a nonexistent codex path was accepted")
	}
	bad = ok
	bad.CodexPath = notExec
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("a non-executable codex path was accepted")
	}
	bad = ok
	bad.EditorCommand = "definitely-not-a-real-binary-xyz {file}"
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("an editor command not on PATH was accepted")
	}
	// A placeholder as the COMMAND token is refused by name, not only because
	// no binary called "{file}" is on PATH: editorArgv would exec the cited
	// repository file.
	for _, tmpl := range []string{"{file} --goto", "{file}:{line}", `"{line}" ` + exe} {
		bad = ok
		bad.EditorCommand = tmpl
		_, err := a.SaveSettings(bad)
		if err == nil {
			t.Errorf("editor command %q with a placeholder command token was accepted", tmpl)
		} else if !strings.Contains(err.Error(), "placeholder") {
			t.Errorf("editor command %q: refused for the wrong reason: %v", tmpl, err)
		}
	}

	// A refused save must leave the file alone.
	if after, _ := config.Load(); after.ClaudePath != "" || after.EditorCommand != "" {
		t.Errorf("a rejected save wrote to config.json: %+v", after)
	}

	// Valid values are stored, and empty means "auto" rather than being refused.
	good := ok
	good.ClaudePath = exe
	good.EditorCommand = `"` + exe + `" {file}:{line}`
	stored, err := a.SaveSettings(good)
	if err != nil {
		t.Fatalf("valid tool settings were rejected: %v", err)
	}
	if stored.ClaudePath != exe || stored.EditorCommand != good.EditorCommand {
		t.Errorf("tool settings not stored: %+v", stored)
	}
	cleared := ok
	if stored, err = a.SaveSettings(cleared); err != nil {
		t.Fatalf("clearing the tool settings was rejected: %v", err)
	}
	if stored.ClaudePath != "" || stored.EditorCommand != "" {
		t.Errorf("empty tool settings should clear to auto, got %+v", stored)
	}
}

// ModulePrompt must resolve through the PROJECT-AWARE lookup: for a repo that
// shadows a built-in, the viewer's whole purpose is showing the prompt the run
// would actually execute — returning the built-in's prompt there would put a
// reassuring lie in the one surface built to disclose the swap.
func TestModulePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // isolate ~/.clew
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, ".clew", "modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	shadow := "id = \"overview\"\nname = \"Shadow\"\nkind = \"markdown\"\nenabled = true\nprompt = 'THE REPO PROMPT'\n"
	if err := os.WriteFile(filepath.Join(repo, ".clew", "modules", "overview.toml"), []byte(shadow), 0o644); err != nil {
		t.Fatal(err)
	}

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, modules: modReg}

	got, err := a.ModulePrompt(p.ID, "overview")
	if err != nil {
		t.Fatal(err)
	}
	if got != "THE REPO PROMPT" {
		t.Errorf("shadowed prompt = %q; want the repo's own", got)
	}

	// No project scope → the built-in's prompt, and never the repo's.
	base, err := a.ModulePrompt("", "overview")
	if err != nil {
		t.Fatal(err)
	}
	if base == "THE REPO PROMPT" || !strings.Contains(base, "{{.ProjectName}}") {
		t.Errorf("base prompt looks wrong: %.60q", base)
	}

	if _, err := a.ModulePrompt(p.ID, "no-such-module"); err == nil {
		t.Error("unknown module must error, not return an empty prompt")
	}
}

// The scaffold must never clobber a real module: someone's own spec is
// unrecoverable, and "New module…" is exactly the sort of action that gets
// clicked twice. Successive calls must pick fresh ids, and the template it
// writes has to survive the parser it is a template FOR — a scaffold that
// produces a spec the loader skips would be worse than no scaffold.
func TestCreateModuleTemplate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	git := exec.Command("git", "init", "-q", "-b", "main")
	git.Dir = repo
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, modules: modReg, cfg: config.Config{}}

	first, err := a.CreateModuleTemplate("", "global")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(first) != "my-module.toml" {
		t.Errorf("first scaffold = %s; want my-module.toml", filepath.Base(first))
	}
	// Clicked again: a NEW file, and the first one untouched.
	body, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.CreateModuleTemplate("", "global")
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("second scaffold reused the first path — a real module would be clobbered")
	}
	if again, _ := os.ReadFile(first); string(again) != string(body) {
		t.Error("the first scaffold was modified by the second call")
	}

	// The project scope writes into the repo, where it is committed and shared.
	proj, err := a.CreateModuleTemplate(p.ID, "project")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(repo, ".clew", "modules", "my-module.toml"); proj != want {
		t.Errorf("project scaffold = %s; want %s", proj, want)
	}

	// The template must PARSE, and land in the list for the project it scopes to.
	if specs := modReg.ListFor(repo); !hasSpec(specs, "my-module") {
		t.Error("the scaffolded project module did not load")
	}
	// ...and RENDER as written: the checker runs the engine's own
	// missingkey=error render, so a scaffold whose prompt names an undeclared
	// placeholder would pass this list and fail its first Generate.
	for _, c := range modReg.CheckCustom(repo) {
		if c.ID == "my-module" && len(c.Problems) > 0 {
			t.Errorf("the fresh scaffold has problems: %v", c.Problems)
		}
	}
	if _, err := a.CreateModuleTemplate(p.ID, "bogus"); err == nil {
		t.Error("an unknown scope must be refused")
	}
}

func hasSpec(specs []*module.Spec, id string) bool {
	for _, s := range specs {
		if s.ID == id {
			return true
		}
	}
	return false
}

// ReviewWorktree must refuse a clean tree BEFORE enqueueing: the refusal is the
// cheap half of the design (no agent runs, nothing is billed to be told nothing
// changed), which is what lets the UI offer the action unconditionally instead
// of carrying a dirty flag on the refresh path.
func TestReviewWorktreeRefusesCleanTree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "first")

	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	// No engine wired: on a clean tree the guard must return before ever
	// reaching a.engine, so a nil engine here proves the ordering.
	a := &App{projects: projReg}

	if _, err := a.ReviewWorktree(p.ID); err == nil {
		t.Fatal("a clean tree must be refused")
	} else if !strings.Contains(err.Error(), "clean") {
		t.Errorf("refusal should name the reason, got %v", err)
	}
}

// One unreadable cited path must not destroy the whole citation report.
//
// The trigger is concrete, not theoretical: project.FileLinesAt REFUSES a file
// past the 8MiB ingest ceiling rather than return a short line count (an
// undercount would mark a perfectly good citation out_of_range), so without this
// a report that happens to cite one big generated or vendored file loses its
// ENTIRE badge — every other verdict in the document discarded with it, up to 199
// of them. "unverified" is the answer that already exists for "we could not check",
// and it is counted apart from broken so OK+Broken+Unverified==Total still holds.
func TestVerifyBodyDegradesOneUnreadableFile(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "small.go"), []byte("1\n2\n3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Past maxGitOutput (8MiB), so FileLinesAt errors rather than undercounting.
	big := bytes.Repeat([]byte("0123456789012345678901234567890123456789012345678\n"), 9<<20/50)
	if err := os.WriteFile(filepath.Join(repo, "big.txt"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "first")
	sha := git("rev-parse", "HEAD")

	got, err := verifyBody(t.Context(), repo, sha, "see small.go:2 and big.txt:1")
	if err != nil {
		t.Fatalf("one unreadable file must degrade, not fail the report: %v", err)
	}
	if got.Total != 2 {
		t.Fatalf("want both citations reported, got %d: %+v", got.Total, got.Results)
	}
	byFile := map[string]string{}
	for _, r := range got.Results {
		byFile[r.File] = r.Status
	}
	// The good verdict survives — that is the whole point.
	if byFile["small.go"] != "ok" {
		t.Errorf("small.go = %q, want \"ok\": one unreadable neighbour must not cost a verified citation", byFile["small.go"])
	}
	if byFile["big.txt"] != "unverified" {
		t.Errorf("big.txt = %q, want \"unverified\" — %q would assert something we never established", byFile["big.txt"], byFile["big.txt"])
	}
	if got.Broken != 0 {
		t.Errorf("Broken = %d, want 0: a check that could not run is not a broken citation", got.Broken)
	}
	if got.OK != 1 || got.Unverified != 1 {
		t.Errorf("OK = %d, Unverified = %d, want 1 and 1", got.OK, got.Unverified)
	}
	if got.OK+got.Broken+got.Unverified != got.Total {
		t.Errorf("OK(%d)+Broken(%d)+Unverified(%d) != Total(%d)", got.OK, got.Broken, got.Unverified, got.Total)
	}
	// The ceiling is git's ANSWER about one file (project.ErrOverCeiling), not
	// a failure that predicts the next read fails too: with the big file cited
	// first, the small one after it is still asked about and verified.
	got, err = verifyBody(t.Context(), repo, sha, "see big.txt:1 and small.go:2")
	if err != nil {
		t.Fatal(err)
	}
	byFile = map[string]string{}
	for _, r := range got.Results {
		byFile[r.File] = r.Status
	}
	if byFile["small.go"] != "ok" || byFile["big.txt"] != "unverified" {
		t.Errorf("after an over-ceiling file, the next path must still be checked: %v", byFile)
	}
}

// TestValidateModules pins the bound method's two rules: an empty project id
// validates the global layer alone, and an unknown project id is refused rather
// than quietly degraded to the global layer (the ListModules posture).
func TestValidateModules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	mods := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(mods, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, "bad.toml"), []byte("id = \"bad\"\nprompt = \"{{.Params.x}}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, modules: modReg, cfg: config.Config{}}

	checks, err := a.ValidateModules("")
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || checks[0].OK || checks[0].ID != "bad" {
		t.Fatalf("global layer alone, one failing file: %+v", checks)
	}
	if _, err := a.ValidateModules("no-such-project"); err == nil {
		t.Fatal("an unknown project id must be an error, not the global layer")
	}
}

// TestNotifyIsSilentWhenDisabledOrHeadless pins the two silences that keep a
// convenience from ever failing a run: the preference off, and no window
// context (which is also what every unit test has — a runtime call without a
// frontend would panic, so the guard is what makes this test possible).
func TestNotifyIsSilentWhenDisabledOrHeadless(t *testing.T) {
	a := &App{cfg: config.Config{NotifyInBackground: false}}
	if err := a.Notify("t", "b"); err != nil {
		t.Fatalf("disabled: %v", err)
	}
	a = &App{cfg: config.Config{NotifyInBackground: true}} // ctx nil: headless
	if err := a.Notify("t", "b"); err != nil {
		t.Fatalf("headless: %v", err)
	}
}

// TestDetectAgentsCoversEveryRegisteredAgent: one row per registered id, in the
// picker's (sorted) order, and never an error — absence is a Note.
func TestDetectAgentsCoversEveryRegisteredAgent(t *testing.T) {
	// Pin both resolvers to fakes so the suite never executes the host's real
	// agent binaries (this was the one test that could): claude through the
	// config pin, codex through a PATH that holds only our script.
	if runtime.GOOS == "windows" {
		t.Skip("the fake binaries are /bin/sh scripts")
	}
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho '0.0.0 (fake)'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	agent.SetClaudePath(filepath.Join(bin, "claude"))
	t.Cleanup(func() { agent.SetClaudePath("") })
	a := &App{agentIDs: []string{"claude-code", "codex"}}
	got := a.DetectAgents()
	if len(got) != 2 || got[0].ID != "claude-code" || got[1].ID != "codex" {
		t.Fatalf("DetectAgents = %+v", got)
	}
	for _, d := range got {
		if d.Path == "" && d.Note == "" {
			t.Errorf("%s: not found must come with a note", d.ID)
		}
	}
}

// fakeAgent is the app-layer counterpart of the engine tests' stubAgent: it
// returns a fixed output and records every prompt, so a test can drive a bound
// method end to end and assert what the agent was asked.
type fakeAgent struct {
	mu      sync.Mutex
	output  string
	prompts []string
}

func (f *fakeAgent) Name() string    { return "fake" }
func (f *fakeAgent) Available() bool { return true }
func (f *fakeAgent) Run(_ context.Context, req agent.Request, _ chan<- agent.Event) (agent.Result, error) {
	f.mu.Lock()
	f.prompts = append(f.prompts, req.Prompt)
	f.mu.Unlock()
	return agent.Result{Text: f.output, CostUSD: 0.01}, nil
}

// terminalEvents collects run:done/run:error payloads so a test can wait for a
// run started through a bound method to finish.
type terminalEvents struct {
	mu   sync.Mutex
	done map[string]string // runID -> event name
}

func (t *terminalEvents) emit(name string, data any) {
	if name != "run:done" && name != "run:error" {
		return
	}
	st, ok := data.(run.Status)
	if !ok {
		return
	}
	t.mu.Lock()
	t.done[st.RunID] = name + " " + st.Error
	t.mu.Unlock()
}

func (t *terminalEvents) wait(tb testing.TB, runID string) string {
	tb.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		t.mu.Lock()
		v, ok := t.done[runID]
		t.mu.Unlock()
		if ok {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	tb.Fatalf("run %s never reached a terminal event", runID)
	return ""
}

// newAppWithEngine builds an App the way startup does — real registries, store
// and engine over a temp HOME — with a fake agent, so bound methods that go
// THROUGH the engine (SaveSettings' live apply, ReviewBranch) are exercised for
// real rather than skipped by an `a.engine != nil` guard.
func newAppWithEngine(t *testing.T, fake *fakeAgent, cfg config.Config) (*App, *terminalEvents) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	ev := &terminalEvents{done: map[string]string{}}
	eng := run.NewEngine(context.Background(), map[string]agent.Agent{"claude-code": fake}, "claude-code",
		modReg, projReg, store, 1, time.Minute, cfg.MaxSpendUSDPerSession, ev.emit, nil)
	t.Cleanup(eng.CancelAll)
	return &App{cfg: cfg, projects: projReg, modules: modReg, store: store, engine: eng, agentIDs: []string{"claude-code"}}, ev
}

// TestSaveSettingsAppliesLiveToEngine pins invariant 17's wiring, which every
// other SaveSettings test skips by constructing an App without an engine: a save
// must REACH the engine's setters, or "everything applies live" is false in the
// spending direction while the form says otherwise.
func TestSaveSettingsAppliesLiveToEngine(t *testing.T) {
	base := config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30,
		MaxRunsPerModule: 25, MaxSpendUSDPerSession: 25, MaxTurnsPerRun: 40}
	a, _ := newAppWithEngine(t, &fakeAgent{output: "# x\nbody"}, base)
	if _, err := a.SaveSettings(Settings{
		DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30, MaxRunsPerModule: 25,
		MaxSpendUSDPerSession: 3, MaxSpendUSDPerMonth: 7, MaxTurnsPerRun: 55,
		AgentModels: map[string]string{"claude-code": " sonnet "},
	}); err != nil {
		t.Fatal(err)
	}
	if got := a.engine.AgentModel("claude-code"); got != "sonnet" {
		t.Errorf("engine model pin after save = %q, want sonnet (trimmed, live)", got)
	}
	if got := a.engine.SpendCap(); got != 3 {
		t.Errorf("engine session cap after save = %v, want 3", got)
	}
	if got := a.engine.MonthSpendCap(); got != 7 {
		t.Errorf("engine month cap after save = %v, want 7", got)
	}
	if got := a.engine.TurnLimit(); got != 55 {
		t.Errorf("engine turn limit after save = %v, want 55", got)
	}
	// And the readout the user paces against is the engine's, not the file's.
	if st := a.SessionSpend(); st.CapUSD != 3 || st.MonthCapUSD != 7 {
		t.Errorf("SessionSpend caps = %v/%v, want 3/7", st.CapUSD, st.MonthCapUSD)
	}
}

// TestReviewBranchUsesMergeBase drives the BOUND method, not the helper: the
// digest must cover only what the branch added since it diverged, so a commit
// made on the base after the branch point must not appear in the prompt.
func TestReviewBranchUsesMergeBase(t *testing.T) {
	fake := &fakeAgent{output: "# Digest\nbody"}
	a, ev := newAppWithEngine(t, fake, config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30})
	repo := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "root")
	git("checkout", "-q", "-b", "feature")
	os.WriteFile(filepath.Join(repo, "f.txt"), []byte("f\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "feature-only change")
	git("checkout", "-q", "main")
	os.WriteFile(filepath.Join(repo, "b.txt"), []byte("b\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "base-only change")

	p, err := a.projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	runID, err := a.ReviewBranch(p.ID, "feature", "main")
	if err != nil {
		t.Fatal(err)
	}
	if got := ev.wait(t, runID); !strings.HasPrefix(got, "run:done") {
		t.Fatalf("review run ended as %q", got)
	}
	fake.mu.Lock()
	prompts := append([]string(nil), fake.prompts...)
	fake.mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("agent ran %d times, want 1", len(prompts))
	}
	if !strings.Contains(prompts[0], "feature-only change") {
		t.Error("the branch's own commit must be in the digest's range")
	}
	if strings.Contains(prompts[0], "base-only change") {
		t.Error("a commit the BASE gained after the branch point leaked into the range — the merge-base step was skipped")
	}
}

// TestCreateModuleTemplateRefusesSymlinkEscape: scaffolding a PROJECT module is
// a write into the repo, so it must take the same symlink-safe path publishing
// does — a repo committing `.clew -> elsewhere` gets a refusal, not a file
// created at the link's target.
func TestCreateModuleTemplateRefusesSymlinkEscape(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, outside := t.TempDir(), t.TempDir()
	git := exec.Command("git", "init", "-q", "-b", "main")
	git.Dir = repo
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".clew")); err != nil {
		t.Fatal("symlinks unavailable — this containment test must run, not skip:", err)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, modules: modReg, cfg: config.Config{}}
	if _, err := a.CreateModuleTemplate(p.ID, "project"); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("want a containment refusal, got %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("the scaffold escaped through the symlink: %v", entries)
	}
	// And a dangling symlink at the would-be file name is skipped, never
	// written through: the scaffold lands at the next free name as a real file.
	if err := os.Remove(filepath.Join(repo, ".clew")); err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(repo, ".clew", "modules")
	os.MkdirAll(mods, 0o755)
	os.Symlink(filepath.Join(outside, "target.toml"), filepath.Join(mods, "my-module.toml"))
	path, err := a.CreateModuleTemplate(p.ID, "project")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "my-module-2.toml" {
		t.Errorf("scaffold landed at %s; the dangling-link name must count as taken", filepath.Base(path))
	}
	if _, err := os.Lstat(filepath.Join(outside, "target.toml")); !os.IsNotExist(err) {
		t.Error("the template was written THROUGH the dangling symlink")
	}
}

// TestShutdownCancelsAppContext pins the claim in docs/invariants/08 that
// quitting cancels bound-method git reads: Wails never cancels its lifecycle
// context, so appCtx must be a derived child that shutdown cancels itself. The
// same bindContext startup uses is exercised here, against a context that
// stands in for the Wails one — a Wails context cannot be built in a test.
func TestShutdownCancelsAppContext(t *testing.T) {
	a := &App{}
	if a.appCtx() == nil || a.appCtx().Err() != nil {
		t.Fatal("before startup appCtx must be a live Background fallback")
	}
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	a.bindContext(parent)
	if a.appCtx().Err() != nil {
		t.Fatal("bound context must be live before shutdown")
	}
	a.shutdown(context.Background()) // engine == nil: must not panic either
	if a.appCtx().Err() != context.Canceled {
		t.Fatalf("shutdown must cancel appCtx, got err=%v", a.appCtx().Err())
	}
	if parent.Err() != nil {
		t.Fatal("shutdown must cancel only the derived context, never the parent")
	}
}

// Model pins are validated where they are typed: an unknown agent key and a
// value that could read as a flag are refused; a valid one is trimmed, an empty
// one dropped, and the readout is always a non-nil map.
func TestSaveSettingsValidatesAgentModels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 30, MaxRunsPerModule: 25}
	if err := config.Save(base); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: base, agentIDs: []string{"claude-code", "codex"}}
	ok := Settings{DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 30, MaxRunsPerModule: 25}

	if got := a.GetSettings().AgentModels; got == nil || len(got) != 0 {
		t.Errorf("GetSettings with no pins must return an empty non-nil map, got %#v", got)
	}
	bad := ok
	bad.AgentModels = map[string]string{"gemini": "x"}
	if _, err := a.SaveSettings(bad); err == nil || !strings.Contains(err.Error(), `"gemini"`) {
		t.Errorf("a pin for an unregistered agent must be refused naming it, got %v", err)
	}
	bad.AgentModels = map[string]string{"claude-code": "--dangerously-skip-permissions"}
	if _, err := a.SaveSettings(bad); err == nil {
		t.Error("a model name that reads as a flag must be refused at save")
	}
	good := ok
	good.AgentModels = map[string]string{"claude-code": "  claude-sonnet-4-5 ", "codex": "   "}
	got, err := a.SaveSettings(good)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentModels["claude-code"] != "claude-sonnet-4-5" {
		t.Errorf("stored pin = %q, want the trimmed id", got.AgentModels["claude-code"])
	}
	if _, present := got.AgentModels["codex"]; present {
		t.Errorf("a blank pin must be dropped, not stored as \"\": %#v", got.AgentModels)
	}
	reloaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.AgentModels["claude-code"] != "claude-sonnet-4-5" || len(reloaded.AgentModels) != 1 {
		t.Errorf("config.json agent_models = %#v, want only the claude pin", reloaded.AgentModels)
	}
}

// The bound dry run reaches the engine's assembly and nothing else: no agent
// call, no report.
func TestDryRunModule(t *testing.T) {
	fake := &fakeAgent{output: "# Overview\nbody"}
	a, _ := newAppWithEngine(t, fake, config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30})
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "--allow-empty", "-m", "root"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	proj, err := a.projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	dr, err := a.DryRunModule(proj.ID, "overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if dr.PromptBytes == 0 || dr.Agent != "claude-code" {
		t.Errorf("dry run readout = %+v", dr)
	}
	fake.mu.Lock()
	calls := len(fake.prompts)
	fake.mu.Unlock()
	if calls != 0 {
		t.Errorf("dry run invoked the agent %d times", calls)
	}
	if h := a.RunHistory(proj.ID, 10); len(h.Records) != 0 {
		t.Errorf("a dry run must not appear in the run history, got %+v", h.Records)
	}
}

// "Edit module…": a custom module opens its own file; a built-in is copied,
// verbatim, into ~/.clew/modules first and never overwritten afterwards.
func TestEditModule(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	git := exec.Command("git", "init", "-q", "-b", "main")
	git.Dir = repo
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	// An editor that opens nothing: the test is about the file, not the launch.
	noop, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no `true` binary")
	}
	a := &App{projects: projReg, modules: modReg, cfg: config.Config{EditorCommand: noop + " {file}"}}

	// A project module: its own file, untouched.
	scaffold, err := a.CreateModuleTemplate(p.ID, "project")
	if err != nil {
		t.Fatal(err)
	}
	ed, err := a.EditModule(p.ID, "my-module")
	if err != nil {
		t.Fatal(err)
	}
	if ed.Path != scaffold || ed.Created || ed.Origin != "project" {
		t.Errorf("project module edit = %+v; want its own path %s, not created, origin project", ed, scaffold)
	}

	// A built-in: copied to the global layer, byte for byte, then reopened
	// (not re-copied) on the second click.
	ed, err = a.EditModule(p.ID, "overview")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".clew", "modules", "overview.toml")
	if ed.Path != want || !ed.Created || ed.Origin != "global" {
		t.Fatalf("built-in edit = %+v; want a created copy at %s", ed, want)
	}
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	src, _ := module.BuiltinTOML("overview")
	if string(got) != string(src) {
		t.Error("the copy differs from the embedded built-in")
	}
	if fi, _ := os.Stat(want); fi.Mode().Perm() != 0o600 {
		t.Errorf("copy mode = %v, want 0600", fi.Mode().Perm())
	}
	if err := os.WriteFile(want, []byte("# edited\n"+string(src)), 0o600); err != nil {
		t.Fatal(err)
	}
	ed, err = a.EditModule(p.ID, "overview")
	if err != nil {
		t.Fatal(err)
	}
	if ed.Created || ed.Path != want {
		t.Errorf("second edit = %+v; want the existing copy reopened, not recreated", ed)
	}
	if again, _ := os.ReadFile(want); !strings.HasPrefix(string(again), "# edited") {
		t.Error("the second edit overwrote the user's copy")
	}
	if _, err := a.EditModule(p.ID, "no-such-module"); err == nil {
		t.Error("an unknown module must be an error")
	}
	// The loader stamps Path only on custom layers; the frontend never sees it.
	if sp, _ := modReg.GetFor(repo, "overview"); sp.Path != "" {
		t.Errorf("built-in Path = %q, want empty", sp.Path)
	}
}

// ⌘K → Reload modules: a global module written after startup appears without
// a relaunch, and the counts name the layers.
func TestReloadModules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{modules: modReg, cfg: config.Config{}}
	before, err := a.ReloadModules()
	if err != nil {
		t.Fatal(err)
	}
	if before.Global != 0 || before.Total == 0 {
		t.Fatalf("fresh HOME: %+v, want built-ins only", before)
	}
	dir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mine.toml"), []byte("id = \"mine\"\nname = \"Mine\"\nenabled = true\nprompt = \"p\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := a.ReloadModules()
	if err != nil {
		t.Fatal(err)
	}
	if after.Global != 1 || after.Total != before.Total+1 {
		t.Fatalf("after adding one global module: %+v (before %+v)", after, before)
	}
	if _, err := a.ModulePrompt("", "mine"); err != nil {
		t.Errorf("the reloaded module must resolve: %v", err)
	}
}

// The Generate with… picker's availability map names every registered agent
// (a missing key would read as "unknown", not "unavailable").
func TestAgentAvailabilityCoversEveryRegisteredAgent(t *testing.T) {
	// No engine: availability then reads false for every agent, and the
	// coverage of the map is what this pins.
	a := &App{agentIDs: []string{"claude-code", "codex"}}
	got := a.AgentAvailability()
	if len(got) != len(a.agentIDs) {
		t.Fatalf("availability has %d entries, want one per agent (%v): %v", len(got), a.agentIDs, got)
	}
	for _, id := range a.agentIDs {
		if _, ok := got[id]; !ok {
			t.Errorf("no availability entry for %q", id)
		}
	}
}

// OpenModuleFile opens only what the checker lists: a path the webview made
// up (a config file, a file elsewhere on disk) is refused.
func TestOpenModuleFileOpensOnlyListedFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	modReg, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	noop, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no `true` binary")
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, modules: modReg, cfg: config.Config{EditorCommand: noop + " {file}"}}
	dir := filepath.Join(home, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	listed := filepath.Join(dir, "broken.toml")
	if err := os.WriteFile(listed, []byte("id = \"broken\"\nprompt = "), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenModuleFile("", listed); err != nil {
		t.Errorf("a listed (even unparseable) file must open: %v", err)
	}
	// The two directory rows the checker can report are not files to open
	// either — neither the literal pseudo-path nor the real directory.
	for _, bad := range []string{filepath.Join(home, ".clew", "config.json"), "/etc/hosts", filepath.Join(dir, "missing.toml"), "~/.clew/modules", dir} {
		if err := a.OpenModuleFile("", bad); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
}

// The citation index counts the NEWEST run of each report identity only: a
// report regenerated three times cites a file once, not three times, and a
// different report citing it is a second mention.
func TestFileMentionsCountsOnlyTheLatestRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "decode.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-qm", "first")
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, store: store}
	save := func(id, runID string) {
		t.Helper()
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: id, RunID: runID, Decl: module.ReportDecl{ID: id, Title: id, Kind: "markdown"}, SHA: "abc1234def", Body: "See decode.go:3 for the parser.", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	// Three runs of one report, one run of another — the store lists newest first.
	save("overview", "run-1")
	save("overview", "run-2")
	save("overview", "run-3")
	save("tour", "run-4")
	res, err := a.FileMentions(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var dec *FileIndexEntry
	for i := range res.Entries {
		if res.Entries[i].Path == "decode.go" {
			dec = &res.Entries[i]
		}
	}
	if dec == nil {
		t.Fatal("decode.go missing from the index")
	}
	if dec.Count != 2 || dec.Reports != 2 {
		t.Errorf("decode.go: Count=%d Reports=%d, want 2/2 — the newest overview run plus the tour, not every stored run", dec.Count, dec.Reports)
	}
	for _, mn := range dec.Mentions {
		if mn.ModuleID == "overview" && mn.ReportID != "" && !strings.Contains(mn.ReportID, "run-3") {
			t.Errorf("the overview mention should come from its newest run, got report %s", mn.ReportID)
		}
	}
}

// An empty review range is refused before the agent: a branch already merged
// into (or behind) its base has nothing a reviewer digest could describe, and
// the sibling ReviewWorktree refuses a clean tree for the same reason.
func TestReviewBranchRefusesEmptyRange(t *testing.T) {
	fake := &fakeAgent{output: "# Digest\nbody"}
	a, _ := newAppWithEngine(t, fake, config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30})
	repo := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "root")
	git("checkout", "-q", "-b", "merged") // points at main's tip: nothing over main
	git("checkout", "-q", "main")
	os.WriteFile(filepath.Join(repo, "b.txt"), []byte("b\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "main moved on") // now `merged` is BEHIND main
	p, err := a.projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	rg, err := a.ReviewRange(p.ID, "merged", "main")
	if err != nil || rg.Count != 0 {
		t.Fatalf("ReviewRange(merged over main) = %+v, %v; want count 0", rg, err)
	}
	if _, err := a.ReviewBranch(p.ID, "merged", "main"); err == nil || !strings.Contains(err.Error(), "nothing to review") {
		t.Fatalf("an empty range must be refused before enqueue, got %v", err)
	}
	fake.mu.Lock()
	calls := len(fake.prompts)
	fake.mu.Unlock()
	if calls != 0 {
		t.Errorf("the agent ran %d times for an empty range", calls)
	}
	// The reverse range has one commit, from the merge-base (= merged's tip).
	rg, err = a.ReviewRange(p.ID, "main", "merged")
	if err != nil || rg.Count != 1 {
		t.Fatalf("ReviewRange(main over merged) = %+v, %v; want count 1", rg, err)
	}
}

// Branches lists remote-tracking refs beside local ones (a PR base is often
// origin/main on a machine that never pulled main), skips origin/HEAD, and
// DefaultBase names the remote's default branch.
func TestBranchesIncludeRemoteTrackingRefs(t *testing.T) {
	repo := t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644)
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "root")
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(repo, "clone", "-q", "--bare", repo, remote)
	git(repo, "remote", "add", "origin", remote)
	git(repo, "fetch", "-q", "origin")
	git(repo, "remote", "set-head", "origin", "main")
	ctx := context.Background()
	branches, current, err := project.Branches(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if current != "main" {
		t.Errorf("current = %q", current)
	}
	has := func(name string) bool {
		for _, b := range branches {
			if b == name {
				return true
			}
		}
		return false
	}
	if !has("main") || !has("origin/main") {
		t.Errorf("branches = %v, want both main and origin/main", branches)
	}
	if has("origin/HEAD") {
		t.Errorf("origin/HEAD is an alias, not a branch: %v", branches)
	}
	if got := project.DefaultBase(ctx, repo); got != "origin/main" {
		t.Errorf("DefaultBase = %q, want origin/main", got)
	}
	if n, err := project.CountRange(ctx, repo, "origin/main", "main"); err != nil || n != 0 {
		t.Errorf("CountRange(origin/main..main) = %d, %v; want 0", n, err)
	}
}

// A registered folder that is gone (moved, deleted, an unmounted volume) is
// still LISTED — its reports are stored and it is still removable — but marked
// Missing, and no git call is made for it. An empty head_sha alone cannot say
// "folder gone": a repository with no commits yet reports the same.
func TestListProjectsMarksMissingFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gone := filepath.Join(t.TempDir(), "gone")
	kept := t.TempDir()
	for _, repo := range []string{gone, kept} {
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "init", "-q", repo)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v: %s", err, out)
		}
	}
	projReg, _ := project.LoadRegistry()
	pg, err := projReg.Add(gone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projReg.Add(kept); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}
	list, err := a.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("ListProjects = %d projects, want 2 (a missing folder stays listed)", len(list))
	}
	var seenGone bool
	for _, p := range list {
		if p.ID == pg.ID {
			seenGone = true
			if !p.Missing {
				t.Errorf("removed folder %s not marked missing: %+v", gone, p)
			}
		} else if p.Missing {
			t.Errorf("present folder marked missing: %+v", p)
		}
	}
	if !seenGone {
		t.Errorf("the project whose folder is gone was dropped from the list")
	}
}

// The palette's content search reads the NEWEST run of each report identity
// only, like the citation index: a report regenerated three times matches
// once, from the run the reader is actually shown, and a line that only an
// older run contained is not offered — superseded knowledge is not inventory.
func TestSearchReportsSearchesOnlyTheLatestRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, store: store}
	save := func(id, subject, runID, body string) {
		t.Helper()
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: id, RunID: runID, Subject: subject,
			Decl: module.ReportDecl{ID: id, Title: id, Kind: module.KindMarkdown},
			SHA:  "abc1234def", Body: body, Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	save("overview", "", "run-1", "old: the needle was here\n")
	save("overview", "", "run-2", "the needle is here\n")
	save("overview", "", "run-3", "nothing to see\nthe needle moved here\n")
	save("tour", "", "run-4", "a needle in the tour\n")
	// A subject-scoped identity is its own report, not a run of the other.
	save("deep-dive", "api.go", "run-5", "needle in api\n")
	save("deep-dive", "cli.go", "run-6", "needle in cli\n")

	res, err := a.SearchReports(p.ID, "needle")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 4 {
		t.Fatalf("hits = %d (%+v), want 4: newest overview run, tour, and the two deep-dive subjects", len(res.Hits), res.Hits)
	}
	for _, h := range res.Hits {
		if h.ModuleID == "overview" {
			if !strings.Contains(h.ReportID, "run-3") || h.Line != 2 {
				t.Errorf("overview hit should come from run-3 line 2, got %+v", h)
			}
		}
	}
	if res.Partial {
		t.Error("skipping superseded runs is not a partial read — nothing current was left unread")
	}

	// A line only a superseded run contained is not a hit.
	res2, err := a.SearchReports(p.ID, "old:")
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Hits) != 0 {
		t.Errorf("a superseded run's line surfaced: %+v", res2.Hits)
	}
}

// The banner's "N of M reports predate HEAD" counts report IDENTITIES by their
// newest run, not stored runs: a report regenerated at HEAD is current however
// many superseded runs it keeps, and a reader sees three reports, not seven.
// StaleSHAs still covers every run — the sidebar marks the old ones with it.
func TestProjectStalenessCountsIdentitiesNotRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := project.LoadRegistry()
	if err != nil {
		t.Fatal(err)
	}
	p, err := projects.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	store, err := report.Open()
	if err != nil {
		t.Fatal(err)
	}
	save := func(mod, runID, sha string) {
		t.Helper()
		decl := module.ReportDecl{ID: mod, Title: mod, Kind: module.KindMarkdown}
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: mod, RunID: runID, Decl: decl, SHA: sha, Body: "body", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	gone := "0000000000000000000000000000000000000000" // git refuses it: stale
	save("overview", "run-1", gone)                    // superseded
	save("overview", "run-2", gone)                    // superseded
	save("tour", "run-3", gone)                        // a stale identity
	save("overview", "run-4", head)                    // the newest overview run: current
	a := &App{projects: projects, store: store}
	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.TotalReports != 2 || st.StaleReports != 1 {
		t.Errorf("counts = %d stale of %d, want 1 of 2 (identities by newest run; four stored runs)", st.StaleReports, st.TotalReports)
	}
	if len(st.StaleSHAs) != 1 || st.StaleSHAs[0] != gone {
		t.Errorf("StaleSHAs = %v, want the superseded runs' SHA still listed for the sidebar", st.StaleSHAs)
	}
}

// A published commit's freshness has THREE states, and the two negative ones
// must not read alike: git's own refusal means the commit is gone from this
// clone (a verdict), while an infrastructure failure means nothing was
// learned. A canceled context stands in for the failure git cannot be made
// to have on demand; it must yield Unverified, never "commit not in history".
func TestPublishedFreshnessSeparatesFailureFromRefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "one")
	head, err := project.HeadSHA(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".clew", "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, sha string) {
		t.Helper()
		doc := publishedDoc(report.Meta{ModuleID: "overview", SHA: sha, CreatedAt: time.Now()}, "# Overview\n\nbody\n")
		if err := os.WriteFile(filepath.Join(repo, ".clew", "reports", name), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("overview.md", head)
	write("gone.md", "0000000000000000000000000000000000000000")
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}

	// A working context: the real commit is known, the fake one is refused.
	a := &App{projects: projReg}
	list, err := a.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PublishedReport{}
	for _, e := range list {
		byName[e.Name] = e
	}
	if e := byName["overview.md"]; !e.SHAKnown || e.Unverified || e.Behind != 0 {
		t.Errorf("real commit: %+v, want known, verified, 0 behind", e)
	}
	if e := byName["gone.md"]; e.SHAKnown || e.Unverified {
		t.Errorf("refused commit: %+v, want not known and NOT unverified (a verdict, not a failure)", e)
	}

	// A canceled context: git never answers, so nothing may be claimed.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	failing := &App{projects: projReg, ctx: ctx}
	list2, err := failing.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list2 {
		if e.SHAKnown || !e.Unverified {
			t.Errorf("%s under a failing git: %+v, want unverified and not known", e.Name, e)
		}
	}
	one, err := failing.ReadPublishedReport(p.ID, "overview.md")
	if err != nil {
		t.Fatal(err)
	}
	if one.SHAKnown || !one.Unverified {
		t.Errorf("ReadPublishedReport under a failing git: %+v, want unverified", one)
	}
}

// RevealPublished takes the caller's file NAME, so it applies the published
// read path's containment before handing anything to the file manager: a
// traversal name, an absent file and a non-regular entry are all refused.
func TestRevealPublishedRefusesUnsafeNames(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".clew", "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, ".clew", "reports", "adir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A symlinked ENTRY to a regular file elsewhere: Lstat judges the link as
	// itself, so it is not a regular file and is refused — the same rule the
	// reader applies, since both go through publishedEntry.
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(outside, []byte("# x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".clew", "reports", "link.md")); err != nil {
		t.Fatal(err)
	}
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(repo)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg}
	for _, name := range []string{"../../etc/passwd", "sub/overview.md", "missing.md", "adir.md", "link.md"} {
		if err := a.RevealPublished(p.ID, name); err == nil {
			t.Errorf("RevealPublished(%q) succeeded, want a refusal", name)
		}
		// The reader and RevealPublished share publishedEntry: whatever one
		// refuses, the other refuses.
		if _, _, err := readPublishedFile(filepath.Join(repo, ".clew", "reports"), name, maxPublishedBytes); err == nil {
			t.Errorf("readPublishedFile(%q) succeeded where RevealPublished refuses", name)
		}
	}
}

// The head watcher polls only folders that exist: a project whose directory is
// gone would otherwise cost a failing git subprocess every 5s for the life of
// the process (or a 5s stall per tick on an unmounted volume). The
// disappearance is logged once, and the folder's return once.
func TestPollableProjectsSkipsMissingFoldersOnce(t *testing.T) {
	here := t.TempDir()
	gone := filepath.Join(t.TempDir(), "gone")
	projects := []project.Project{
		{ID: "a", Name: "here", Path: here},
		{ID: "b", Name: "gone", Path: gone},
	}
	logged := map[string]bool{}
	got := pollableProjects(projects, logged)
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("pollable = %+v, want only the existing folder", got)
	}
	if !logged["b"] {
		t.Error("the missing folder was not recorded as logged")
	}
	// Second tick: still skipped, still recorded (one log line, not one per tick).
	if got := pollableProjects(projects, logged); len(got) != 1 || !logged["b"] {
		t.Errorf("second tick: pollable=%d logged=%v", len(got), logged)
	}
	// The folder returns: polled again, and the record cleared for the next loss.
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := pollableProjects(projects, logged); len(got) != 2 || logged["b"] {
		t.Errorf("after return: pollable=%d logged=%v, want 2 and cleared", len(got), logged)
	}
}

// Every user-destination export is atomic and 0600 (invariant 22): the file
// lands owner-only, with the requested bytes, and no temp file beside it.
func TestWriteExportIsAtomicAnd0600(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.html")
	if err := writeExport(dest, []byte("<p>x</p>")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dest)
	if err != nil || fi.Mode().Perm() != exportPerm {
		t.Fatalf("export perm = %v %v, want %o", fi.Mode().Perm(), err, exportPerm)
	}
	if b, _ := os.ReadFile(dest); string(b) != "<p>x</p>" {
		t.Fatalf("export body = %q", b)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("a temp file was left beside the export: %v", entries)
	}
}

// max_run_minutes is clamped at save AND the clamp keeps the Duration positive:
// past ~1.5e11 the minutes-to-Duration product overflows negative, which
// withTimeout would read as "no ceiling" (invariant 17).
func TestSaveSettingsClampsRunMinutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 2}
	if err := config.Save(base); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: base, agentIDs: []string{"claude-code"}}
	stored, err := a.SaveSettings(Settings{DefaultAgent: "claude-code", MaxConcurrentRuns: 2, MaxRunMinutes: 1 << 40})
	if err != nil {
		t.Fatal(err)
	}
	if stored.MaxRunMinutes != maxRunMinutes {
		t.Fatalf("MaxRunMinutes stored = %d, want the clamp %d", stored.MaxRunMinutes, maxRunMinutes)
	}
	if d := runTimeoutFor(1 << 40); d <= 0 || d > time.Duration(maxRunMinutes)*time.Minute {
		t.Fatalf("runTimeoutFor(huge) = %v, want a positive duration at most a week", d)
	}
}

// TestMain isolates every fixture from the developer's global git config: a
// global commit.gpgsign=true would make `git commit` call gpg (and block on
// pinentry), core.hooksPath or init.templateDir would run foreign code, and a
// machine with no global git config never sees any of it.
func TestMain(m *testing.M) {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}

// RelocateProject after its dialog: the id (and so the stored reports) stays,
// the path and name follow the folder, and the staleness memo for that id is
// dropped like RemoveProject drops it.
func TestRelocateProjectKeepsTheID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	old := filepath.Join(t.TempDir(), "api")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", old).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	projReg, _ := project.LoadRegistry()
	p, err := projReg.Add(old)
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "api-moved")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projReg, staleCache: map[string]*staleMemo{p.ID: {}}}
	info, err := a.relocateProject(p.ID, moved)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != p.ID || info.Path != moved || info.Name != "api-moved" || info.Missing {
		t.Errorf("relocateProject = %+v", info)
	}
	if _, memo := a.staleCache[p.ID]; memo {
		t.Error("the staleness memo for the relocated project must be dropped")
	}
	if _, err := a.relocateProject(p.ID, t.TempDir()); err == nil {
		t.Error("a non-repository must be refused")
	}
}

// config.json is hand-editable and Load does not validate default_agent: an
// unknown id handed to NewEngine fails every run at enqueue behind a picker
// showing a value not among its options. startup resolves it the way it
// resolves agent_models — logged, a registered agent used — through this.
func TestResolveDefaultAgentFallsBack(t *testing.T) {
	ids := []string{"claude-code", "codex"}
	if id, ok := resolveDefaultAgent("codex", ids); !ok || id != "codex" {
		t.Errorf("registered id: %q %v", id, ok)
	}
	if id, ok := resolveDefaultAgent("cluade", ids); ok || id != "claude-code" {
		t.Errorf("typo must fall back to claude-code: %q %v", id, ok)
	}
	if id, ok := resolveDefaultAgent("", ids); ok || id != "claude-code" {
		t.Errorf("empty must fall back to claude-code: %q %v", id, ok)
	}
	if id, ok := resolveDefaultAgent("x", []string{"codex"}); ok || id != "codex" {
		t.Errorf("without claude-code the first registered id wins: %q %v", id, ok)
	}
	if id, ok := resolveDefaultAgent("x", nil); ok || id != "x" {
		t.Errorf("no agents at all: keep the value, flag it: %q %v", id, ok)
	}
}

// The About surface reads wails.json's info.productVersion; an unversioned or
// unparsable build says "dev" rather than "".
func TestVersionFromFallsBackToDev(t *testing.T) {
	if got := versionFrom([]byte(`{"info":{"productVersion":"1.2.3"}}`)); got != "1.2.3" {
		t.Errorf("versionFrom = %q", got)
	}
	for _, b := range []string{`{}`, `{"info":{}}`, `not json`, ``} {
		if got := versionFrom([]byte(b)); got != "dev" {
			t.Errorf("versionFrom(%q) = %q, want dev", b, got)
		}
	}
	if appVersion() == "" {
		t.Error("the embedded wails.json must yield a version or dev, never empty")
	}
}

// Two overlapping saves must leave the engine on the values the FILE holds.
// saveMu serializes commit and live setters together; without it the setters
// of the save that committed first could run last (run under -race).
func TestSaveSettingsConcurrentSavesAgreeWithTheFile(t *testing.T) {
	base := config.Config{DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30,
		MaxRunsPerModule: 25, MaxSpendUSDPerSession: 25}
	a, _ := newAppWithEngine(t, &fakeAgent{output: "# x\nbody"}, base)
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(cap float64) {
			defer wg.Done()
			_, err := a.SaveSettings(Settings{
				DefaultAgent: "claude-code", MaxConcurrentRuns: 1, MaxRunMinutes: 30, MaxRunsPerModule: 25,
				MaxSpendUSDPerSession: cap, MaxTurnsPerRun: 40,
			})
			if err != nil {
				t.Error(err)
			}
		}(float64(i))
	}
	wg.Wait()
	onDisk, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a.cfgMu.Lock()
	inMem := a.cfg.MaxSpendUSDPerSession
	a.cfgMu.Unlock()
	if live := a.engine.SpendCap(); live != onDisk.MaxSpendUSDPerSession || inMem != onDisk.MaxSpendUSDPerSession {
		t.Errorf("engine cap %v, memory %v, file %v — must agree after overlapping saves", live, inMem, onDisk.MaxSpendUSDPerSession)
	}
}

// stalenessRepo is the throwaway repository + registered project + store the
// staleness and published tests share: one commit, HEAD returned.
func stalenessRepo(t *testing.T) (repo, head string, p project.Project, projects *project.Registry, store *report.Store) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo = t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "one")
	var err error
	if head, err = project.HeadSHA(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	if projects, err = project.LoadRegistry(); err != nil {
		t.Fatal(err)
	}
	if p, err = projects.Add(repo); err != nil {
		t.Fatal(err)
	}
	if store, err = report.Open(); err != nil {
		t.Fatal(err)
	}
	return
}

// After git FAILS once (not refuses), ProjectStaleness stops asking: every
// further unmemoized SHA is unverified without a subprocess. Each ask costs the
// full gitTimeout against a wedged repository, so fifty distinct commits once
// meant fifty minutes per refresh. The comparison is also made against the
// RESOLVED head, never the live HEAD, so a memo entry is what its key says.
func TestProjectStalenessStopsAskingAfterOneFailure(t *testing.T) {
	_, head, p, projects, store := stalenessRepo(t)
	save := func(mod, sha string) {
		t.Helper()
		decl := module.ReportDecl{ID: mod, Title: mod, Kind: module.KindMarkdown}
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: mod, RunID: "run-" + mod, Decl: decl, SHA: sha, Body: "body", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	s1 := "1111111111111111111111111111111111111111"
	s2 := "2222222222222222222222222222222222222222"
	s3 := "3333333333333333333333333333333333333333"
	save("a", s1)
	save("b", s2)
	save("c", s3)
	save("overview", head) // newest: the top-level comparison must succeed
	calls := 0
	a := &App{projects: projects, store: store, behindCount: func(ctx context.Context, dir, sha, gotHead string) (int, error) {
		calls++
		if gotHead != head {
			t.Errorf("compared against %q, want the resolved head %q", gotHead, head)
		}
		if sha == head {
			return 0, nil
		}
		return 0, errors.New("wedged repository")
	}}
	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Top-level newest (1), the loop's newest again (2, not memoized before
	// the loop), then the first failing SHA (3). The other two are skipped.
	if calls != 3 {
		t.Errorf("git asked %d times, want 3 (stop after the first failure)", calls)
	}
	if st.UnverifiedReports != 3 || len(st.UnverifiedSHAs) != 3 || st.StaleReports != 0 {
		t.Errorf("skipped comparisons must be unverified, never stale: %+v", st)
	}
	for _, sha := range []string{s1, s2, s3} {
		if _, ok := a.staleLookup(p.ID, head, sha); ok {
			t.Errorf("%s memoized after a failure/skip", sha)
		}
	}
}

// The published listing has the same rule, through the same seam.
func TestListPublishedStopsAskingAfterOneFailure(t *testing.T) {
	repo, head, p, projects, _ := stalenessRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".clew", "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, sha := range []string{head, "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222", "3333333333333333333333333333333333333333"} {
		doc := publishedDoc(report.Meta{ModuleID: "overview", SHA: sha, CreatedAt: time.Now().Add(-time.Duration(i) * time.Hour)}, "# Overview\n\nbody\n")
		if err := os.WriteFile(filepath.Join(repo, ".clew", "reports", fmt.Sprintf("r%d.md", i)), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	// The published header carries the SHORT sha (report.Short), so match by prefix.
	a := &App{projects: projects, behindCount: func(ctx context.Context, dir, sha, gotHead string) (int, error) {
		calls++
		if strings.HasPrefix(head, sha) {
			return 0, nil
		}
		return 0, errors.New("wedged repository")
	}}
	list, err := a.ListPublishedReports(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("git asked %d times, want 2 (the real commit, then one failure)", calls)
	}
	unverified := 0
	for _, e := range list {
		if strings.HasPrefix(head, e.SHA) {
			if !e.SHAKnown || e.Unverified {
				t.Errorf("real commit: %+v", e)
			}
		} else if !e.Unverified || e.SHAKnown {
			t.Errorf("after the failure: %+v, want unverified", e)
		} else {
			unverified++
		}
	}
	if unverified != 3 {
		t.Errorf("unverified = %d, want 3", unverified)
	}
}

// The listing reads only the head of each file — enough for the provenance
// header and the title — while the reader reads to the full cap and is the
// only one to report Truncated.
func TestListPublishedReadsOnlyTheHead(t *testing.T) {
	repo, head, p, projects, _ := stalenessRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, ".clew", "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	big := publishedDoc(report.Meta{ModuleID: "overview", SHA: head, CreatedAt: time.Now()},
		"# Big title\n\n"+strings.Repeat("a line of prose that pads the document well past the listing cap\n", 3000))
	if len(big) <= maxPublishedListBytes || len(big) >= maxPublishedBytes {
		t.Fatalf("fixture is %d bytes; want between the listing cap %d and the reader cap %d", len(big), maxPublishedListBytes, maxPublishedBytes)
	}
	if err := os.WriteFile(filepath.Join(repo, ".clew", "reports", "big.md"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, ".clew", "reports")
	if b, tr, err := readPublishedFile(dir, "big.md", maxPublishedListBytes); err != nil || !tr || len(b) > maxPublishedListBytes {
		t.Fatalf("listing read: len=%d truncated=%v err=%v; want a cut at the listing cap", len(b), tr, err)
	}
	a := &App{projects: projects}
	list, err := a.ListPublishedReports(p.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v err=%v", list, err)
	}
	if e := list[0]; e.Title != "Big title" || !strings.HasPrefix(head, e.SHA) || !e.ProvenanceOK || e.Truncated || e.Body != "" {
		t.Errorf("listing entry must carry title + header, no body, no Truncated: %+v", e)
	}
	doc, err := a.ReadPublishedReport(p.ID, "big.md")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Truncated || len(doc.Body) != len(big) {
		t.Errorf("the reader reads the whole document under the full cap: truncated=%v len=%d want %d", doc.Truncated, len(doc.Body), len(big))
	}
}

// A report annotation is bounded like the Q&A sidecar.
func TestSetReviewRefusesOversizedNote(t *testing.T) {
	_, head, p, projects, store := stalenessRepo(t)
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	m, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: head, Body: "body", Tree: report.TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{projects: projects, store: store}
	if _, err := a.SetReview(p.ID, m.ID, true, strings.Repeat("n", maxReviewNoteBytes+1)); err == nil {
		t.Fatal("an oversized note must be refused")
	}
	if r, err := a.SetReview(p.ID, m.ID, true, strings.Repeat("n", 1000)); err != nil || r.Note == "" {
		t.Errorf("a long-but-bounded note must save: %+v %v", r, err)
	}
}

// Git REFUSING the newest report's commit (gone from history — a rewrite, a
// force-push, a shallow clone) is a verdict, not a failure: the call succeeds,
// says so as LatestGone, counts that identity stale and memoizes its SHA like
// any other refused SHA, and leaves Behind/Ahead at 0 since no range from an
// unknown commit can be counted. Read as a failure, the banner would say
// "Freshness unverified" for as long as that report stayed the newest — every
// refresh refuses the same SHA. A git FAILURE on the headline still fails the
// call: the caller cannot tell unverified from current without the error.
func TestProjectStalenessTreatsGoneNewestSHAAsStale(t *testing.T) {
	_, head, p, projects, store := stalenessRepo(t)
	save := func(mod, sha string) {
		t.Helper()
		decl := module.ReportDecl{ID: mod, Title: mod, Kind: module.KindMarkdown}
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: mod, RunID: "run-" + mod, Decl: decl, SHA: sha, Body: "body", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	gone := "0000000000000000000000000000000000000000"
	save("overview", head)      // older, present in history
	save("codebase-tour", gone) // newest (List is newest-first), gone
	a := &App{projects: projects, store: store}

	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatalf("a refused newest SHA is a verdict, not a failure: %v", err)
	}
	if st.LatestSHA != gone {
		t.Fatalf("fixture: newest report is %s, want the gone SHA", st.LatestSHA)
	}
	if !st.LatestGone {
		t.Error("LatestGone = false, want true")
	}
	if st.Behind != 0 || st.Ahead != 0 {
		t.Errorf("Behind/Ahead = %d/%d, want 0/0: no range from an unknown commit", st.Behind, st.Ahead)
	}
	if st.TotalReports != 2 || st.StaleReports != 1 || st.UnverifiedReports != 0 {
		t.Errorf("counts: %+v; want 2 total, 1 stale (the gone one), 0 unverified", st)
	}
	if len(st.StaleSHAs) != 1 || st.StaleSHAs[0] != gone {
		t.Errorf("StaleSHAs = %v, want [%s]", st.StaleSHAs, gone)
	}
	if stale, ok := a.staleLookup(p.ID, head, gone); !ok || !stale {
		t.Errorf("the refusal is definite and memoized as stale, got (%v, %v)", stale, ok)
	}

	// The failure half: git FAILS (not refuses) on the headline comparison.
	failing := &App{projects: projects, store: store, behindCount: func(ctx context.Context, dir, sha, head string) (int, error) {
		if sha == gone {
			return 0, errors.New("wedged repository")
		}
		return project.BehindCountTo(ctx, dir, sha, head)
	}}
	if st, err := failing.ProjectStaleness(p.ID); err == nil {
		t.Errorf("a git FAILURE on the newest report must fail the call, got %+v", st)
	}
}

// After git FAILS once (not refuses: an absent path is git's answer, and the
// ingest ceiling is an answer about one file), verifyBody stops asking: every
// further NEW path is unverified without a subprocess. Verification fires on
// report open with up to maxVerifiedFiles distinct paths to ask about, and
// each ask against a wedged repository costs the full gitTimeout — the same
// rule ProjectStaleness and ListPublishedReports apply, through a seam of the
// same shape (a real repository cannot be made to fail without refusing).
func TestVerifyBodyStopsAskingAfterOneGitFailure(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	for _, f := range []string{"a.go", "b.go", "c.go", "d.go"} {
		if err := os.WriteFile(filepath.Join(repo, f), []byte("1\n2\n3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-qm", "first")
	sha := git("rev-parse", "HEAD")

	calls := 0
	wedged := func(ctx context.Context, dir, sha, path string) (int, bool, error) {
		calls++
		return 0, false, errors.New("wedged repository")
	}
	// Four distinct paths, one of them cited twice: the repeat costs nothing
	// either way and must be reported like its first mention.
	got, err := verifyBodyWith(t.Context(), repo, sha, "see a.go:1, b.go:2, c.go:3, d.go:1 and a.go:3", wedged)
	if err != nil {
		t.Fatalf("a git failure degrades, never fails the document: %v", err)
	}
	if calls != 1 {
		t.Errorf("git asked %d times, want 1 (stop after the first failure)", calls)
	}
	if got.Total != 5 || got.Unverified != 5 || got.OK != 0 || got.Broken != 0 {
		t.Errorf("every citation must be reported unverified, none dropped or called broken: %+v", got)
	}
	if got.OK+got.Broken+got.Unverified != got.Total {
		t.Errorf("OK(%d)+Broken(%d)+Unverified(%d) != Total(%d)", got.OK, got.Broken, got.Unverified, got.Total)
	}
	for _, r := range got.Results {
		if r.Status != "unverified" {
			t.Errorf("%s:%d = %q, want unverified", r.File, r.Line, r.Status)
		}
	}

	// A canceled caller keeps aborting — a document of "unverified" would
	// present a canceled request as a completed check.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	if _, err := verifyBodyWith(cctx, repo, sha, "see a.go:1 and b.go:1", func(ctx context.Context, dir, sha, path string) (int, bool, error) {
		calls++
		return 0, false, ctx.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled caller must abort with its own error, got %v", err)
	}
}

// runLaunch reports an early failure but never kills a launcher that stays in
// the foreground: a user-typed `emacs {file}` or `gvim -f` is the editor
// itself, and the file must stay open after the wait expires.
func TestRunLaunchDetachesALongRunningLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("drives /bin/sh")
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	// $0 is the pid file; exec keeps sleep under the shell's own pid.
	start := time.Now()
	err := launch(100*time.Millisecond, "/bin/sh", "-c", `echo $$ > "$0"; exec sleep 30`, pidFile)
	if err != nil {
		t.Fatalf("a launcher still running at the deadline is a hand-off, not an error: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("launch returned after %s, want within the 100ms wait", took)
	}
	var pid int
	for deadline := time.Now().Add(2 * time.Second); ; {
		if b, err := os.ReadFile(pidFile); err == nil && len(strings.TrimSpace(string(b))) > 0 {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
				t.Fatalf("pid file: %v", err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the launcher never wrote its pid")
		}
		time.Sleep(10 * time.Millisecond)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proc.Kill() })
	if err := proc.Signal(syscall.Signal(0)); err != nil {
		t.Errorf("the launcher (pid %d) is gone after the wait — it was killed rather than detached: %v", pid, err)
	}
}

func TestRunLaunchReportsAnEarlyFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("drives /bin/sh")
	}
	err := launch(5*time.Second, "/bin/sh", "-c", "exit 3")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("an early non-zero exit must reach the caller as the ExitError, got %v", err)
	}
	if err := launch(5*time.Second, filepath.Join(t.TempDir(), "no-such-launcher")); err == nil {
		t.Error("a start failure must be an error")
	}
}

// A ref this app refuses to hand to git (project.ErrBadRef — an empty or
// dash-leading stamp) is a DEFINITE verdict about that SHA: stale (it cannot be
// compared), memoized (the same value is refused every time), and never a
// reason to stop asking about the other SHAs. Only a git FAILURE sets gitDown.
func TestProjectStalenessBadRefIsAVerdictNotGitDown(t *testing.T) {
	_, head, p, projects, store := stalenessRepo(t)
	save := func(mod, sha string) {
		t.Helper()
		decl := module.ReportDecl{ID: mod, Title: mod, Kind: module.KindMarkdown}
		if _, err := store.Save(report.SaveReq{ProjectID: p.ID, ModuleID: mod, RunID: "run-" + mod, Decl: decl, SHA: sha, Body: "body", Tree: report.TreeClean}); err != nil {
			t.Fatal(err)
		}
	}
	// The seam stands in for BehindCountTo: `bad` is answered the way guardRef
	// answers a dash-leading stamp (a wrapped project.ErrBadRef), `behindOne`
	// with a real count. Saved oldest-first so the newest report is at HEAD
	// and the headline comparison succeeds; the loop is what is under test.
	bad := "1111111111111111111111111111111111111111"
	behindOne := "2222222222222222222222222222222222222222"
	save("a", bad)
	save("b", behindOne)
	save("overview", head)
	asked := map[string]int{}
	a := &App{projects: projects, store: store, behindCount: func(ctx context.Context, dir, sha, gotHead string) (int, error) {
		asked[sha]++
		switch sha {
		case bad:
			return 0, fmt.Errorf("%w %q", project.ErrBadRef, "-"+sha)
		case head:
			return 0, nil
		default:
			return 1, nil
		}
	}}
	st, err := a.ProjectStaleness(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.UnverifiedReports != 0 || len(st.UnverifiedSHAs) != 0 {
		t.Errorf("a refused ref must not read as git being down: %+v", st)
	}
	if st.StaleReports != 2 || len(st.StaleSHAs) != 2 {
		t.Errorf("the refused stamp AND the behind one are stale: %+v", st)
	}
	if asked[behindOne] != 1 {
		t.Errorf("the SHA after the refused one was asked %d times, want 1 (the loop must keep asking)", asked[behindOne])
	}
	if stale, ok := a.staleLookup(p.ID, head, bad); !ok || !stale {
		t.Errorf("a refused ref is deterministic per SHA and must be memoized as stale, got (%v, %v)", stale, ok)
	}
	// Through the real helper too: a dash-leading stamp reaches BehindCountTo
	// as ErrBadRef, and definiteVerdict reads it as an answer, not a failure.
	if _, err := project.BehindCountTo(t.Context(), p.Path, "-x", head); !definiteVerdict(err) {
		t.Errorf("BehindCountTo(-x) = %v; definiteVerdict must be true", err)
	}
	if definiteVerdict(errors.New("wedged repository")) || definiteVerdict(errGitDown) {
		t.Error("a plain failure must never be a definite verdict")
	}
}

// SetModuleEnabled persists every id it accepts into config.json's
// module_overrides for the life of the file, so an id no spec could ever carry
// (the loader's validID rule) is refused rather than stored as a phantom entry.
func TestSetModuleEnabledRefusesInvalidID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mods, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{modules: mods}
	for _, id := range []string{"", "..", "../x", "a/b", `a\b`, "-x", ".hidden", "nul", "CON.report", "foo.", "x y", strings.Repeat("a", 65)} {
		if err := a.SetModuleEnabled(id, false); err == nil {
			t.Errorf("SetModuleEnabled(%q) accepted an id the loader would never load", id)
		}
	}
	if len(a.cfg.ModuleOverrides) != 0 {
		t.Errorf("a refused id was recorded: %v", a.cfg.ModuleOverrides)
	}
	// A legitimate id — built-in or a project module's the base registry does
	// not know — is still accepted and persisted.
	for _, id := range []string{"overview", "team-only-module", "a.b"} {
		if err := a.SetModuleEnabled(id, false); err != nil {
			t.Errorf("SetModuleEnabled(%q): %v", id, err)
		}
	}
	saved, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := saved.ModuleOverrides["team-only-module"]; !ok || v {
		t.Errorf("a valid override was not persisted: %v", saved.ModuleOverrides)
	}
}

// validOverrideID restates the loader's validID (internal/module/registry.go,
// unexported). The two are pinned to ONE table through the loader's own parse:
// each id goes into a project spec and Registry.CheckCustom reports whether the
// loader accepts it, which must agree with validOverrideID on every row — a
// rule tightened on one side without the other fails here.
func TestValidOverrideIDAgreesWithTheLoader(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mods, err := module.Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	dir := filepath.Join(proj, ".clew", "modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ids := []string{
		// accepted by both
		"overview", "architecture", "change-digest", "run_debug_test", "a.b", "x.metadata", "console", "nullable", "com10", "A1", strings.Repeat("a", 64),
		// refused by both
		"..", "../x", "a/b", `a\b`, "-x", ".hidden", "_x", "foo.", "nul", "NUL", "CON.report", "com1", "lpt9.x", "aux", "x y", "x\ty", "é", strings.Repeat("a", 65),
	}
	files := map[string]string{} // base name -> id
	for i, id := range ids {
		name := fmt.Sprintf("t%02d.toml", i)
		files[name] = id
		body := "id = " + strconv.Quote(id) + "\nname = \"X\"\nenabled = true\nprompt = \"p {{.ProjectName}}\"\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	for _, c := range mods.CheckCustom(proj) {
		id, ok := files[filepath.Base(c.File)]
		if !ok {
			continue
		}
		seen++
		loaderAccepts := true
		for _, pr := range c.Problems {
			if strings.Contains(pr, "invalid module id") {
				loaderAccepts = false
			}
		}
		if got := validOverrideID(id); got != loaderAccepts {
			t.Errorf("id %q: validOverrideID = %v, loader accepts = %v (%v)", id, got, loaderAccepts, c.Problems)
		}
	}
	if seen != len(ids) {
		t.Fatalf("the checker reported %d of %d files", seen, len(ids))
	}
}

// probeFolder answers within its deadline whatever the kernel does: a stat
// that never returns (a hung network mount) is reported as timed out and the
// caller moves on, a missing path answers ENOENT at once, an existing one nil.
// The hung stat is injected — nothing portable makes a real stat block.
func TestProbeFolderBoundsAHungStat(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	hung := func(string) (os.FileInfo, error) { <-release; return nil, nil }
	start := time.Now()
	if err := probeFolder("/a/hung/mount", 50*time.Millisecond, hung); !errors.Is(err, errFolderProbeTimedOut) {
		t.Errorf("hung stat: err = %v, want errFolderProbeTimedOut", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("hung stat held the caller %v; the probe must return at its deadline", took)
	}
	if err := probeFolder(filepath.Join(t.TempDir(), "gone"), time.Second, os.Stat); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing path: err = %v, want ErrNotExist (the cheap case must stay cheap)", err)
	}
	if err := probeFolder(t.TempDir(), time.Second, os.Stat); err != nil {
		t.Errorf("existing folder: %v", err)
	}
	if folderProbeTimeout != 5*time.Second {
		t.Errorf("folderProbeTimeout = %v, want the head poll's 5s: the two share a tick", folderProbeTimeout)
	}
}
