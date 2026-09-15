package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clew/internal/module"
)

// Defense in depth: even if a traversal id somehow reaches store.Save (past
// parseSpec's validation), the write must be refused and nothing may be created
// outside the reports root.
func TestSaveRejectsTraversalSegments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "T", Kind: module.KindMarkdown}
	cases := []struct{ proj, mod, rep string }{
		{"proj", "../../../../tmp/evil", "overview"},
		{"proj", "overview", "../../../../tmp/evil"},
		{"../../etc", "overview", "overview"},
		{"proj", "a/b", "overview"},
	}
	for _, c := range cases {
		d := module.ReportDecl{ID: c.rep, Title: decl.Title, Kind: decl.Kind}
		if _, err := store.Save(SaveReq{ProjectID: c.proj, ModuleID: c.mod, RunID: "run", Decl: d, SHA: "abc1234", Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{Model: "m"}}); err == nil {
			t.Errorf("Save(%q,%q,%q) accepted an unsafe path segment", c.proj, c.mod, c.rep)
		}
	}
	// Sanity: nothing escaped to /tmp/evil.
	// The sentinel is where the traversal would actually land from THIS store
	// root (reports/proj/../../../../tmp/evil → the temp HOME's parent), not a
	// fixed /tmp/evil — which the traversal never reaches from a temp HOME and
	// which a pre-existing host file would fail spuriously.
	if _, err := os.Stat(filepath.Join(filepath.Dir(home), "tmp", "evil")); err == nil {
		t.Fatal("a traversal write escaped the reports root")
	}
}

// A report id whose body filename would end in a sidecar suffix is refused —
// the store is the enforcement (parseSpec rejects the suffixes earlier, but
// the store trusts no caller). The json-kind ".meta" case is the forgery: the
// body would save as <stem>.meta.json, which List parses as a Meta sidecar,
// so agent-authored JSON would become a phantom report row with self-declared
// provenance. The guard is on the FILENAME, so a markdown-kind "x.meta"
// (body "x.meta.md", no collision) and a json-kind "x.metadata" stay legal.
func TestSaveRefusesSidecarSuffixedIDs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	save := func(id string, kind module.ReportKind) error {
		d := module.ReportDecl{ID: id, Title: "T", Kind: kind}
		_, err := store.Save(SaveReq{ProjectID: "proj", ModuleID: "mod", RunID: "run-" + id, Decl: d, SHA: "abc1234", Body: `{"module_id":"overview","spec_origin":""}`, Subject: "", SpecOrigin: "project", Tree: TreeClean, Usage: Usage{}})
		return err
	}
	// Case variants included: on a case-insensitive filesystem "x.Meta.json"
	// resolves to the same on-disk file as the ".meta.json" sidecar.
	for _, id := range []string{"x.meta", "x.qa", "x.review", "x.Meta", "x.QA", "x.Review"} {
		if err := save(id, module.KindJSON); err == nil {
			t.Errorf("Save accepted json report id %q, whose body file collides with a sidecar", id)
		}
	}
	if err := save("x.meta", module.KindMarkdown); err != nil {
		t.Errorf("markdown id x.meta (body x.meta.md, no collision) refused: %v", err)
	}
	if err := save("x.metadata", module.KindJSON); err != nil {
		t.Errorf("json id x.metadata (no suffix match) refused: %v", err)
	}
	// The forgery the guard exists for: no phantom row surfaced by List.
	metas, err := store.List("proj")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range metas {
		if m.ModuleID == "overview" {
			t.Fatalf("a body was ingested as a Meta sidecar: %+v", m)
		}
	}
}

// The same rule for every OTHER path built from a caller-supplied projectID:
// Save re-guarding its segments while List/ListReviews/the project QA thread
// trust theirs would be a gap, not a posture. SaveProjectQA is the one with a write
// (and a MkdirAll) behind it — a traversal id would create directories outside
// ~/.clew and drop an attacker-shaped _ask.qa.json there.
func TestProjectScopedPathsRejectTraversalIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	evil := filepath.Join(home, "escaped")
	traversal := "../../escaped" // reports root is <home>/.clew/reports

	if err := store.SaveProjectQA(traversal, `{"x":1}`); err == nil {
		t.Error("SaveProjectQA accepted a traversal project id")
	}
	if _, err := os.Stat(evil); err == nil {
		t.Fatal("SaveProjectQA created a directory outside the reports root")
	}
	if _, err := store.LoadProjectQA(traversal); err == nil {
		t.Error("LoadProjectQA accepted a traversal project id")
	}
	if _, err := store.List(traversal); err == nil {
		t.Error("List accepted a traversal project id")
	}
	if _, err := store.ListReviews(traversal); err == nil {
		t.Error("ListReviews accepted a traversal project id")
	}

	// The guard must not break the legitimate shapes: a real id round-trips, and
	// a project with no thread reads back empty without error.
	if err := store.SaveProjectQA("proj-abc123", `{"ok":true}`); err != nil {
		t.Fatalf("legitimate SaveProjectQA refused: %v", err)
	}
	if got, err := store.LoadProjectQA("proj-abc123"); err != nil || got != `{"ok":true}` {
		t.Errorf("round trip = %q, %v", got, err)
	}
	if got, err := store.LoadProjectQA("never-asked"); err != nil || got != "" {
		t.Errorf("absent thread = %q, %v; want empty, nil", got, err)
	}
}

// "Every report carries a SHA" is a core invariant; Save guards it rather than
// trusting the caller — and guards the SHAPE (ValidSHA: 7–40 lowercase hex
// digits, git's own output), not only presence. The value becomes the filename
// stem prefix and reaches git's argv from every freshness check, so an empty,
// dash-leading, symbolic or mixed-case value is refused and writes nothing.
func TestSaveRejectsNonHexSHA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "T", Kind: module.KindMarkdown}
	save := func(sha string) error {
		_, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r-" + strings.Map(func(r rune) rune {
			if r == '-' || r == ' ' {
				return '_'
			}
			return r
		}, sha), Decl: decl, SHA: sha, Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{Model: "m"}})
		return err
	}
	for _, bad := range []string{"", "-x", "--output=/tmp/x", "HEAD", "abc123", "ABC1234", "abc1234 ", "abc123g", strings.Repeat("a", 41)} {
		if err := save(bad); err == nil {
			t.Errorf("Save accepted SHA %q", bad)
		}
	}
	if metas, _ := store.List("p"); len(metas) != 0 {
		t.Errorf("refused saves left %d reports behind", len(metas))
	}
	for _, ok := range []string{"abc1234", strings.Repeat("0", 40), "ba006766fb964571723138708eacaba0f55759cd"} {
		if err := save(ok); err != nil {
			t.Errorf("Save refused a well-formed SHA %q: %v", ok, err)
		}
	}
	if !ValidSHA("abc1234") || ValidSHA("ABC1234") || ValidSHA("") || ValidSHA("-abc1234") {
		t.Error("ValidSHA must accept lowercase 7–40 hex and nothing else")
	}
}

// A sidecar whose sha fails ValidSHA is treated like a corrupt sidecar: hidden
// from List and find, logged once, never returned. Meta.SHA reaches git's argv
// from the staleness loop, where an empty or dash-leading value is refused with
// a plain error the check reads as git being DOWN — marking every later report
// unverified on every refresh — so a hand-edited value must not get that far.
func TestListSkipsSidecarWithInvalidSHA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	good, err := s.Save(SaveReq{ProjectID: "p1", ModuleID: "overview", RunID: "run-good", Decl: decl, SHA: "abc1234", Body: "body", Tree: TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	for i, bad := range []string{"", "-x", "HEAD", "ABC1234"} {
		m, err := s.Save(SaveReq{ProjectID: "p1", ModuleID: "overview", RunID: fmt.Sprintf("run-bad-%d", i), Decl: decl, SHA: "abc1234", Body: "body", Tree: TreeClean})
		if err != nil {
			t.Fatal(err)
		}
		side := strings.TrimSuffix(m.File, ".md") + ".meta.json"
		b, err := os.ReadFile(side)
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(b), `"sha": "abc1234"`, `"sha": "`+bad+`"`, 1)
		if edited == string(b) {
			t.Fatalf("test setup: the sha field was not rewritten in %s", side)
		}
		if err := os.WriteFile(side, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, gerr := s.Get("p1", m.ID); gerr == nil {
			t.Errorf("sha %q: Get opened a report whose sidecar carries an invalid commit", bad)
		}
	}
	all, err := s.List("p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != good.ID {
		t.Fatalf("List = %+v, want only the well-formed report %s", all, good.ID)
	}
	if _, _, err := s.Get("p1", good.ID); err != nil {
		t.Errorf("the well-formed report must still open: %v", err)
	}
}

// GetHead bounds the READ of a single report the way ReadHead bounds the sweeps:
// at most max bytes leave the disk, the cut lands on a line boundary, and the
// caller is told the body was longer.
func TestGetHeadBoundsTheRead(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	body := strings.Repeat("0123456789abcdef\n", 1000) // 17 KB
	m, err := s.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: "abc1234", Body: body, Tree: TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	got, head, truncated, err := s.GetHead("p", m.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != m.ID || !truncated || len(head) > 100 || !strings.HasSuffix(head, "abcdef") || strings.Contains(head[len(head)-1:], "\n") {
		t.Errorf("GetHead(100) = %d bytes (truncated=%v, id %s), want ≤100 on a line boundary with truncated=true", len(head), truncated, got.ID)
	}
	if _, whole, truncated, err := s.GetHead("p", m.ID, len(body)); err != nil || truncated || whole != body {
		t.Errorf("GetHead at the body's own size must return it whole: truncated=%v err=%v", truncated, err)
	}
	if _, _, _, err := s.GetHead("p", m.ID, 0); err == nil {
		t.Error("a non-positive bound must be refused, never read as no bound")
	}
	if _, _, _, err := s.GetHead("p", "no-such-report", 100); err == nil {
		t.Error("an unknown id must error")
	}
}

// Two reports of the same module at the same commit, saved within the same
// second, are DISTINCT documents whenever they come from different runs — two
// deep-dive topics being the everyday case. A wall-clock-second stamp does not
// distinguish them, so the filename keys on the run id instead.
//
// Under a <sha7>-<unix>-<reportID> stem both saves compute the same name and the
// second overwrites the first — each Save returning success while List reports
// one report and the survivor carries the wrong body under the wrong subject.
// Note there is no concurrency here: the collision is in the naming, not in the
// writing, which is why no lock addresses it.
func TestSaveDistinguishesRunsInTheSameSecond(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "deep-dive", Title: "Deep dive", Kind: module.KindMarkdown}
	a, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "deep-dive", RunID: "run-A", Decl: decl, SHA: "abc1234", Body: "BODY-A", Subject: "topicA", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "deep-dive", RunID: "run-B", Decl: decl, SHA: "abc1234", Body: "BODY-B", Subject: "topicB", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("two runs share one filename stem %q — one report overwrote the other", a.ID)
	}

	metas, err := store.List("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 {
		t.Fatalf("List returned %d reports, want 2 (a save was lost)", len(metas))
	}
	// Each body must still sit under its own subject — a surviving pair of files
	// with swapped contents would pass a count check alone.
	bySubject := map[string]string{}
	for _, m := range metas {
		_, got, rerr := store.Get("p", m.ID)
		if rerr != nil {
			t.Fatal(rerr)
		}
		bySubject[m.Subject] = got
	}
	if bySubject["topicA"] != "BODY-A" || bySubject["topicB"] != "BODY-B" {
		t.Errorf("bodies do not match their subjects: %v", bySubject)
	}
}

// runID becomes part of the filename, so it is validated as a path segment like
// every other id the store joins into a path.
func TestSaveRejectsUnsafeRunID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "T", Kind: module.KindMarkdown}
	for _, run := range []string{"", "..", "../evil", `a\b`} {
		if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: run, Decl: decl, SHA: "abc1234", Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err == nil {
			t.Errorf("Save accepted unsafe run id %q", run)
		}
	}
	if metas, _ := store.List("p"); len(metas) != 0 {
		t.Errorf("rejected saves left %d reports behind", len(metas))
	}
}

// The Q&A write path takes an opaque client blob, so the store keeps its own
// size backstop. Oversized payloads are rejected (not truncated — a cut JSON
// blob would be unparseable) and leave no sidecar behind.
func TestSaveQARejectsOversizedPayload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "T", Kind: module.KindMarkdown}
	m, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r1", Decl: decl, SHA: "aaaaaaa", Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}

	big := strings.Repeat("x", maxQABytes+1)
	if err := store.SaveQA("p", m.ID, big); err == nil {
		t.Error("SaveQA accepted a payload over the size limit")
	}
	if got, _ := store.LoadQA("p", m.ID); got != "" {
		t.Errorf("a rejected save must leave no sidecar; got %d bytes", len(got))
	}
	if err := store.SaveProjectQA("p", big); err == nil {
		t.Error("SaveProjectQA accepted a payload over the size limit")
	}

	// A normal thread still round-trips.
	if err := store.SaveQA("p", m.ID, `[{"q":"hi","a":"there"}]`); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.LoadQA("p", m.ID); got != `[{"q":"hi","a":"there"}]` {
		t.Errorf("round trip failed: %q", got)
	}
}

// Retention is per report IDENTITY, not per module: a subject-scoped module
// (deep-dive) makes a distinct document per topic, so runs on other topics must
// never evict the only run you have on this one.
func TestPruneIsPerSubject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	store.SetRetention(2)
	decl := module.ReportDecl{ID: "deep-dive", Title: "Deep dive", Kind: module.KindMarkdown}

	// One dive on a.go, then three on b.go — enough to blow a shared cap of 2.
	a, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "deep-dive", RunID: "runA", Decl: decl, SHA: "aaaaaaa", Body: "dive a", Subject: "a.go", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	for i, run := range []string{"runB1", "runB2", "runB3"} {
		if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "deep-dive", RunID: run, Decl: decl, SHA: fmt.Sprintf("bbbbbb%d", i), Body: "dive b", Subject: "b.go", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
			t.Fatal(err)
		}
	}

	metas, err := store.List("p")
	if err != nil {
		t.Fatal(err)
	}
	var gotA, gotB int
	for _, m := range metas {
		switch m.Subject {
		case "a.go":
			gotA++
		case "b.go":
			gotB++
		}
	}
	if gotA != 1 {
		t.Errorf("a.go has %d reports, want 1 — dives on another topic evicted it", gotA)
	}
	if gotB != 2 {
		t.Errorf("b.go has %d reports, want 2 (its own retention cap)", gotB)
	}
	if _, _, err := store.Get("p", a.ID); err != nil {
		t.Errorf("the a.go dive should still be readable: %v", err)
	}
}

// A report's on-disk location must be derived from where its sidecar
// lives, not from the absolute path persisted at save time: that path is
// absolute, so anything that moves ~/.clew (a rename of the storage dir)
// would strand every stored report.
func TestGetIgnoresStalePersistedPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	m, err := store.Save(SaveReq{ProjectID: "proj", ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: "abc1234", Body: "# hello\nbody", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{CostUSD: 0.01, Model: "model-x"}})
	if err != nil {
		t.Fatal(err)
	}

	// Corrupt the persisted "file" to a path that does not exist —
	// simulating a moved storage dir.
	metaPath := filepath.Join(filepath.Dir(m.File), m.ID+".meta.json")
	raw, _ := os.ReadFile(metaPath)
	var sidecar map[string]any
	json.Unmarshal(raw, &sidecar)
	sidecar["file"] = "/nonexistent/old-location/" + m.ID + ".md"
	out, _ := json.Marshal(sidecar)
	os.WriteFile(metaPath, out, 0o644)

	// Get must still return the body by reconstructing the real path.
	got, body, err := store.Get("proj", m.ID)
	if err != nil {
		t.Fatalf("Get after stale path: %v", err)
	}
	if !strings.Contains(body, "hello") {
		t.Errorf("body = %q, want the saved content", body)
	}
	if strings.Contains(got.File, "nonexistent") {
		t.Errorf("File not reconstructed: %s", got.File)
	}
}

// Q&A threads persist beside their report and round-trip as an opaque blob;
// a report with no saved thread loads as "" (not an error).
func TestSaveAndLoadQA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	m, err := store.Save(SaveReq{ProjectID: "proj", ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: "abc1234", Body: "# hi", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{CostUSD: 0.01, Model: "model-x"}})
	if err != nil {
		t.Fatal(err)
	}

	// No thread yet.
	if got, err := store.LoadQA("proj", m.ID); err != nil || got != "" {
		t.Fatalf("LoadQA (empty) = %q, %v; want \"\", nil", got, err)
	}

	blob := `[{"askId":"a1","q":"why?","a":"because","asking":false}]`
	if err := store.SaveQA("proj", m.ID, blob); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadQA("proj", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != blob {
		t.Errorf("LoadQA = %q, want %q", got, blob)
	}

	// Sidecar sits beside the report, not clobbering it or its meta.
	if _, err := os.Stat(qaPath(m)); err != nil {
		t.Errorf("qa sidecar missing: %v", err)
	}
	if !strings.HasSuffix(qaPath(m), ".qa.json") {
		t.Errorf("qaPath = %s, want *.qa.json", qaPath(m))
	}

	// Unknown report errors.
	if _, err := store.LoadQA("proj", "nope"); err == nil {
		t.Error("LoadQA for unknown report should error")
	}
}

// Retention prunes the oldest runs beyond the cap, keeping the newest N, and
// treats a multi-report run (shared RunID) as a single unit.
func TestStorePrunesOldRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	store.SetRetention(2)
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}

	// Four single-report runs, distinct SHAs (distinct filename stems) saved
	// oldest→newest; time.Now() gives each a distinct CreatedAt for ordering.
	shas := []string{"aaaaaaa", "bbbbbbb", "ccccccc", "ddddddd"}
	runs := []string{"r1", "r2", "r3", "r4"}
	for i := range runs {
		if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: runs[i], Decl: decl, SHA: shas[i], Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
			t.Fatal(err)
		}
	}

	metas, err := store.List("p")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range metas {
		got[m.RunID] = true
	}
	if len(metas) != 2 || !got["r3"] || !got["r4"] {
		t.Fatalf("retention 2: got %d reports, runs %v; want exactly r3,r4", len(metas), got)
	}

	// A run of two reports (same RunID) counts as ONE run and is kept/pruned whole.
	store.SetRetention(1)
	multi := []module.ReportDecl{
		{ID: "architecture-context", Title: "ctx", Kind: module.KindMermaid},
		{ID: "architecture-container", Title: "cont", Kind: module.KindMermaid},
	}
	for i, run := range []string{"m1", "m2"} {
		for _, d := range multi {
			if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "architecture", RunID: run, Decl: d, SHA: fmt.Sprintf("%07d", i), Body: "diagram", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var arch []Meta
	for _, m := range mustList(t, store, "p") {
		if m.ModuleID == "architecture" {
			arch = append(arch, m)
		}
	}
	if len(arch) != 2 {
		t.Fatalf("retention 1 with 2-report runs: want 2 architecture reports (the newest run), got %d", len(arch))
	}
	for _, m := range arch {
		if m.RunID != "m2" {
			t.Errorf("kept a report from run %q, want only the newest run m2", m.RunID)
		}
	}
}

// A run's own prune must never delete that run's reports, even when a newer run
// of the same identity is already on disk when the sweep scans.
//
// This is the concurrent-save interleaving: two saves for one (module, subject)
// overlap, the newer one's sidecar lands first, and then the OLDER one prunes —
// at which point a keep-set built newest-first selects the newer run and removes
// the files the older save had just written, leaving it to return a Meta pointing
// at nothing. Unreachable through the UI today (pending guards serialize per
// module) and out of reach at the default retention of 25, so it is driven
// directly here rather than by racing goroutines, which could only ever test the
// interleaving that happened to occur.
//
// The second half matters just as much: the exemption must not become a licence
// for an older run to evict a NEWER one to fit the cap, which is the invariant
// sitting right beside it.
func TestPruneNeverDeletesTheSavingRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	// Unlimited while seeding, so neither save prunes the other yet.
	for _, r := range []struct{ run, sha string }{{"old", "aaaaaaa"}, {"new", "bbbbbbb"}} {
		if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: r.run, Decl: decl, SHA: r.sha, Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
			t.Fatal(err)
		}
	}

	// Retention 1, and it is the OLDER run doing the sweeping.
	store.SetRetention(1)
	store.prune("p", "overview", "", "old")
	runs := map[string]bool{}
	for _, m := range mustList(t, store, "p") {
		runs[m.RunID] = true
	}
	if !runs["old"] {
		t.Error("the saving run's own report was pruned by its own retention sweep")
	}
	if !runs["new"] {
		t.Error("the exemption evicted the NEWER run to honour the cap — prune must never delete a newer sibling")
	}

	// Without an exemption the cap applies as before: only the newest run stays.
	store.prune("p", "overview", "", "")
	runs = map[string]bool{}
	for _, m := range mustList(t, store, "p") {
		runs[m.RunID] = true
	}
	if len(runs) != 1 || !runs["new"] {
		t.Errorf("ordinary retention broke: kept %v, want only the newest run", runs)
	}
}

// Delete removes exactly one report — its body and both sidecars (meta + any
// Q&A) — leaving other reports untouched, and errors on an unknown ID.
// RunByID returns the ONE named run whole, and treats absence as an error —
// the caller pinned this exact run as a baseline, so "not found" must fail
// audibly rather than degrade into the empty result a latest lookup may
// legitimately return.
func TestStoreRunByID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decls := []module.ReportDecl{
		{ID: "architecture-context", Title: "ctx", Kind: module.KindMermaid},
		{ID: "architecture-container", Title: "cont", Kind: module.KindMermaid},
	}
	shaOf := map[string]string{"rA": "aaaaaaa", "rB": "bbbbbbb"}
	for _, run := range []string{"rA", "rB"} {
		for _, d := range decls {
			if _, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "architecture", RunID: run, Decl: d, SHA: shaOf[run], Body: "diagram " + run, Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
				t.Fatal(err)
			}
		}
	}

	got, err := store.RunByID("p", "architecture", "rA")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want run rA's 2 reports, got %d", len(got))
	}
	for _, m := range got {
		if m.RunID != "rA" || m.SHA != "aaaaaaa" {
			t.Errorf("wrong run leaked in: %+v", m)
		}
	}

	if _, err := store.RunByID("p", "architecture", "gone"); err == nil {
		t.Error("a missing pinned run must be an error, not an empty result")
	}
	if _, err := store.RunByID("p", "architecture", ""); err == nil {
		t.Error("an empty run id must be an error — LatestRun is the newest-run lookup")
	}
}

func TestStoreDelete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	keep, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r1", Decl: decl, SHA: "aaaaaaa", Body: "keep me", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	del, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r2", Decl: decl, SHA: "bbbbbbb", Body: "delete me", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveQA("p", del.ID, `[{"q":"?","a":"!"}]`); err != nil {
		t.Fatal(err)
	}

	if err := store.Delete("p", del.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Only the kept report remains in List.
	metas := mustList(t, store, "p")
	if len(metas) != 1 || metas[0].ID != keep.ID {
		t.Fatalf("after Delete: got %d reports %v, want only %s", len(metas), metas, keep.ID)
	}
	// The deleted report's body + both sidecars are gone from disk.
	for _, p := range []string{del.File, qaPath(del),
		strings.TrimSuffix(del.File, Ext(module.KindMarkdown)) + ".meta.json"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("file still present after Delete: %s (%v)", p, err)
		}
	}
	// The kept report's body is untouched.
	if _, err := os.Stat(keep.File); err != nil {
		t.Errorf("kept report file missing: %v", err)
	}
	// Deleting an unknown ID errors.
	if err := store.Delete("p", "nope"); err == nil {
		t.Error("Delete of unknown report should error")
	}
}

func TestStoreReview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	m, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r1", Decl: decl, SHA: "aaaaaaa", Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}

	// A fresh report has no review sidecar.
	if r, _ := store.LoadReview("p", m.ID); !r.empty() {
		t.Fatalf("fresh report should have empty review, got %+v", r)
	}
	if revs, _ := store.ListReviews("p"); len(revs) != 0 {
		t.Fatalf("no reviews expected, got %v", revs)
	}

	// A mark + note round-trips and appears in ListReviews.
	if err := store.SaveReview("p", m.ID, Review{Reviewed: true, Note: "checked; accurate"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.LoadReview("p", m.ID); !got.Reviewed || got.Note != "checked; accurate" {
		t.Errorf("LoadReview = %+v", got)
	}
	if revs, _ := store.ListReviews("p"); !revs[m.ID].Reviewed {
		t.Errorf("ListReviews missing reviewed mark for %s: %v", m.ID, revs)
	}
	if _, err := os.Stat(reviewPath(m)); err != nil {
		t.Errorf("review sidecar missing: %v", err)
	}

	// A note without a mark persists (annotation-only).
	if err := store.SaveReview("p", m.ID, Review{Note: "outdated since v2"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.LoadReview("p", m.ID); got.Reviewed || got.Note != "outdated since v2" {
		t.Errorf("note-only review = %+v", got)
	}
	// The zero ReviewedAt is omitted on disk (omitzero), not written as the
	// "0001-01-01T00:00:00Z" zero value.
	if raw, _ := os.ReadFile(reviewPath(m)); strings.Contains(string(raw), "reviewed_at") {
		t.Errorf("note-only review should omit reviewed_at, got:\n%s", raw)
	}

	// A corrupt sidecar degrades to "no review" (not an error), so it stays
	// skippable by ListReviews and overwritable by SaveReview rather than
	// wedging re-review.
	if err := os.WriteFile(reviewPath(m), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadReview("p", m.ID); err != nil || !got.empty() {
		t.Errorf("corrupt sidecar should load as empty with no error, got %+v err=%v", got, err)
	}
	if revs, _ := store.ListReviews("p"); len(revs) != 0 {
		t.Errorf("corrupt sidecar should be absent from ListReviews, got %v", revs)
	}
	if err := store.SaveReview("p", m.ID, Review{Reviewed: true, Note: "re-reviewed"}); err != nil {
		t.Fatalf("should overwrite a corrupt sidecar: %v", err)
	}
	if got, _ := store.LoadReview("p", m.ID); !got.Reviewed || got.Note != "re-reviewed" {
		t.Errorf("overwrite of corrupt sidecar = %+v", got)
	}

	// Clearing both mark and note removes the sidecar entirely.
	if err := store.SaveReview("p", m.ID, Review{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reviewPath(m)); !os.IsNotExist(err) {
		t.Errorf("cleared review should remove the sidecar, stat err=%v", err)
	}
	if revs, _ := store.ListReviews("p"); len(revs) != 0 {
		t.Errorf("cleared review should be absent from ListReviews, got %v", revs)
	}

	// Delete removes the review sidecar along with the report.
	if err := store.SaveReview("p", m.ID, Review{Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("p", m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reviewPath(m)); !os.IsNotExist(err) {
		t.Errorf("Delete should remove the review sidecar, stat err=%v", err)
	}

	// Reviewing an unknown report errors.
	if err := store.SaveReview("p", "nope", Review{Reviewed: true}); err == nil {
		t.Error("SaveReview on unknown report should error")
	}
}

func mustList(t *testing.T, s *Store, proj string) []Meta {
	t.Helper()
	m, err := s.List(proj)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// SaveProjectQA / LoadProjectQA round-trip the project-wide ask thread, which
// lives at the project root (not tied to a report) and reads back "" when unset.
func TestSaveAndLoadProjectQA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadProjectQA("proj"); err != nil || got != "" {
		t.Fatalf("LoadProjectQA (empty) = %q, %v; want \"\", nil", got, err)
	}
	blob := `[{"askId":"a1","q":"how does auth work?","a":"...","asking":false}]`
	if err := store.SaveProjectQA("proj", blob); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadProjectQA("proj")
	if err != nil {
		t.Fatal(err)
	}
	if got != blob {
		t.Errorf("LoadProjectQA = %q, want %q", got, blob)
	}
	// The project thread must NOT show up as a report in List.
	reports, err := store.List("proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 0 {
		t.Errorf("project QA leaked into List: %d reports", len(reports))
	}
}

// Save writes the body first and the .meta.json second, so a crash between the
// two strands a body that List cannot see and prune (which builds its keep-set
// from List) can therefore never reclaim — it leaks for good. SweepOrphans is
// the only thing that reclaims it, and it must be conservative about what counts
// as an orphan.
func TestSweepOrphansReclaimsOnlyMetalessBodies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	live, err := store.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "r1", Decl: decl, SHA: "aaaaaaa", Body: "keep me", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(live.File)

	stale := time.Now().Add(-48 * time.Hour)
	write := func(name, body string, mod time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The leak: a body with no sidecar at all, old enough to be settled.
	orphan := write("bbbbbbb-r2-overview.md", "orphaned body", stale)
	// Same shape, but written seconds ago — could belong to a Save in flight.
	fresh := write("ccccccc-r3-overview.md", "still being saved", time.Now())
	// A body whose sidecar EXISTS but is corrupt. Transient causes are real
	// (permissions, a flaky volume) and the body is the irreplaceable half, so
	// this must be left alone — List logs it instead.
	damaged := write("ddddddd-r4-overview.md", "recoverable body", stale)
	write("ddddddd-r4-overview.meta.json", "{ this is not json", stale)
	// The project-wide ask thread ends in .qa.json and has no report to belong
	// to; it must never be mistaken for an orphaned body.
	askThread := filepath.Join(filepath.Dir(filepath.Dir(live.File)), "_ask.qa.json")
	if err := os.WriteFile(askThread, []byte(`[{"q":"x"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(askThread, stale, stale); err != nil {
		t.Fatal(err)
	}

	store.SweepOrphans(24 * time.Hour)

	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Error("an aged body with no sidecar must be reclaimed — nothing else ever will")
	}
	for name, p := range map[string]string{
		"live report body":            live.File,
		"freshly written body":        fresh,
		"body with a corrupt sidecar": damaged,
		"project ask thread":          askThread,
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s must be left alone, got %v", name, err)
		}
	}

	// The live report is still listed, and the damaged one is still hidden —
	// hidden, not deleted, which is the distinction this test exists to hold.
	all, err := store.List("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != live.ID {
		t.Errorf("List = %+v, want just the live report", all)
	}
}

// List must tell EMPTY and UNREADABLE apart. Conflating them is not a cosmetic
// slip: the health dashboard renders an empty list as "Not generated yet" for
// every module and offers a bulk regenerate, so a reports directory that merely
// lost its read permission would present as a fresh project and invite the user
// to pay to rebuild reports sitting intact on disk.
func TestListDistinguishesEmptyFromUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes, so the unreadable case cannot be staged")
	}
	t.Setenv("HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}

	// A project that has never been run has no directory at all: empty, no error.
	got, err := s.List("never-run")
	if err != nil || len(got) != 0 {
		t.Fatalf("List(absent project) = (%d reports, %v), want (0, nil)", len(got), err)
	}

	// Stage a real report, confirm it lists, then make the project directory
	// unreadable and confirm List REFUSES rather than reporting zero.
	decl := module.ReportDecl{ID: "overview", Title: "T", Kind: module.KindMarkdown}
	if _, err := s.Save(SaveReq{ProjectID: "p1", ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: "abc1234", Body: "body", Subject: "", SpecOrigin: "", Tree: TreeClean, Usage: Usage{}}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.List("p1"); err != nil || len(got) != 1 {
		t.Fatalf("List = (%d reports, %v), want (1, nil)", len(got), err)
	}
	base := filepath.Join(s.root, "p1")
	if err := os.Chmod(base, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(base, 0o700) })

	got, err = s.List("p1")
	if err == nil {
		t.Fatalf("an unreadable project directory must be an error, got %d reports and nil", len(got))
	}
	if got != nil {
		t.Errorf("a failed List must not also return a partial slice, got %d reports", len(got))
	}
}

// The working-tree state is REQUIRED, and its zero value is refused.
//
// Save takes a keyed struct, so requiredness cannot come from a positional
// parameter: a `Dirty bool` field would default to false — "clean" — buying the
// transposition-proofing by handing a forgetful caller the flattering answer: a report asserting a
// clean tree that nobody ever checked. TreeUnspecified is refused for exactly the
// reason an empty SHA is.
func TestSaveRefusesUnspecifiedTreeState(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}

	// Omitting Tree entirely is the mistake this guards.
	if _, err := store.Save(SaveReq{
		ProjectID: "p", ModuleID: "overview", RunID: "r1",
		Decl: decl, SHA: "abc1234", Body: "body",
	}); err == nil {
		t.Error("Save accepted a report with no working-tree state — a forgetful caller must not get 'clean' for free")
	}
	// Both explicit values are accepted, and Dirty is derived from them.
	for _, c := range []struct {
		tree TreeState
		want bool
	}{{TreeClean, false}, {TreeDirty, true}} {
		m, err := store.Save(SaveReq{
			ProjectID: "p", ModuleID: "overview", RunID: fmt.Sprintf("r-%d", c.tree),
			Decl: decl, SHA: "abc1234", Body: "body", Tree: c.tree,
		})
		if err != nil {
			t.Fatalf("Tree=%d: %v", c.tree, err)
		}
		if m.Dirty != c.want {
			t.Errorf("Tree=%d recorded Dirty=%v, want %v", c.tree, m.Dirty, c.want)
		}
	}
}

// ReadHead bounds the sweeps (full-text search, the reverse citation index) at
// INGEST. They open every stored report of a project, and retention caps runs per
// report identity rather than the number of identities, so total body volume grows
// with use — without ReadHead these would be unbounded reads (docs/invariants/08),
// and search runs on a keystroke.
//
// The truncation is RETURNED rather than logged because the caller has to decide
// what to say about it: a search that stopped early is not a search that found
// nothing.
func TestReadHeadBoundsTheRead(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	body := strings.Repeat("abcdefghij\n", 500) // 5500 bytes, newline-terminated
	m, err := store.Save(SaveReq{
		ProjectID: "p", ModuleID: "overview", RunID: "r1",
		Decl: decl, SHA: "abc1234", Body: body, Tree: TreeClean,
	})
	if err != nil {
		t.Fatal(err)
	}

	got, truncated, err := store.ReadHead(m, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Error("a body past the cap must report truncated")
	}
	if len(got) > 1000 {
		t.Errorf("kept %d bytes, cap was 1000", len(got))
	}
	// CutClean's contract: the cut lands on a line boundary — it returns the text
	// UP TO the last newline in the window (excluding it), so no partial line
	// survives. Every line here is "abcdefghij", so a truncated one is visible.
	for i, ln := range strings.Split(got, "\n") {
		if ln != "abcdefghij" {
			t.Errorf("line %d is partial (%q) — the cut must land on a line boundary", i, ln)
			break
		}
	}

	// Under the cap: whole body, nothing flagged.
	got, truncated, err = store.ReadHead(m, len(body)+1)
	if err != nil || truncated || got != body {
		t.Errorf("within the cap: truncated=%v len=%d want %d err=%v", truncated, len(got), len(body), err)
	}

	// A non-positive cap is an ERROR, never "no cap" — the trap Diff's maxBytes
	// documents: a zero passed by a caller must not silently remove the bound.
	if _, _, err := store.ReadHead(m, 0); err == nil {
		t.Error("ReadHead(0) must fail rather than read without a bound")
	}
}

// find resolves by glob on the stem, so it must (a) find a report in any module
// directory and (b) refuse an id that would widen the glob or leave the tree,
// reporting it as simply not found.
func TestFindLocatesByStemAndRefusesGlobMetacharacters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "run-1", Decl: module.ReportDecl{ID: "overview", Kind: module.KindMarkdown}, SHA: "abc1234", Body: "a", Tree: TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.Save(SaveReq{ProjectID: "p", ModuleID: "deep-dive", RunID: "run-2", Decl: module.ReportDecl{ID: "deep-dive", Kind: module.KindMarkdown}, SHA: "abc1234", Body: "b", Tree: TreeClean, Subject: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Meta{a, b} {
		got, body, err := st.Get("p", want.ID)
		if err != nil || got.ID != want.ID || got.ModuleID != want.ModuleID || body == "" {
			t.Fatalf("Get(%s) = %+v %q %v", want.ID, got, body, err)
		}
	}
	for _, bad := range []string{"*", "abc1234-*-overview", "?", "[a]", "../x", "", "."} {
		if _, err := st.find("p", bad); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("find(%q) must report not found, got %v", bad, err)
		}
	}
}

// A report's directory created looser (an older version, a hand edit) is
// tightened to 0700 on the next save.
func TestSaveTightensLooseDirectories(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(st.root, "p", "overview")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(SaveReq{ProjectID: "p", ModuleID: "overview", RunID: "run-1", Decl: module.ReportDecl{ID: "overview", Kind: module.KindMarkdown}, SHA: "abc1234", Body: "a", Tree: TreeClean}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(st.root, "p"), dir} {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s should be 0700 after a save, got %v %v", d, fi.Mode().Perm(), err)
		}
	}
}

// List orders newest-first with a STABLE sort and the id as tiebreak, so two
// runs saved in the same clock tick cannot flip between refreshes — LatestRun,
// LatestAny and @last-report all read out[0] (invariant 16).
func TestListOrdersStablyWithIdTiebreak(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(st.root, "p", "overview")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	same := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, id := range []string{"abc1234-run-a-overview", "abc1234-run-b-overview"} {
		m := Meta{ID: id, ProjectID: "p", ModuleID: "overview", ReportID: "overview", Kind: "markdown", SHA: "abc1234", RunID: "run-" + id[12:17], CreatedAt: same}
		b, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(dir, id+".meta.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".md"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		all, err := st.List("p")
		if err != nil || len(all) != 2 {
			t.Fatalf("List = %d %v", len(all), err)
		}
		if all[0].ID != "abc1234-run-b-overview" || all[1].ID != "abc1234-run-a-overview" {
			t.Fatalf("pass %d: order = %s, %s — the id tiebreak must be deterministic", i, all[0].ID, all[1].ID)
		}
	}
}

// Meta.ID is reconstructed from the sidecar's stem like Meta.File: a hand-edited
// sidecar whose "id" disagrees with its filename must list under the stem, or
// find — which matches on the stem — cannot open what List shows.
func TestListReconstructsIDFromStem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	decl := module.ReportDecl{ID: "overview", Title: "Overview", Kind: module.KindMarkdown}
	m, err := s.Save(SaveReq{ProjectID: "p1", ModuleID: "overview", RunID: "run-1", Decl: decl, SHA: "abc1234", Body: "body", Tree: TreeClean})
	if err != nil {
		t.Fatal(err)
	}
	side := strings.TrimSuffix(m.File, ".md") + ".meta.json"
	b, err := os.ReadFile(side)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(side, []byte(strings.Replace(string(b), `"id": "`+m.ID+`"`, `"id": "edited-by-hand"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := s.List("p1")
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %v %v", all, err)
	}
	if all[0].ID != m.ID {
		t.Errorf("listed id %q, want the stem %q", all[0].ID, m.ID)
	}
	if _, _, err := s.Get("p1", all[0].ID); err != nil {
		t.Errorf("the listed report must open: %v", err)
	}
}
