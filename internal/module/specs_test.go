package module

import (
	"strings"
	"testing"
)

// TestBuiltinSpecs parses every embedded module and renders its prompt with
// data built from that spec's OWN declared params/feeds. Under
// missingkey=error (render.go), this fails a spec whose prompt references a
// key it never declares — the typo/forgotten-feed class of bug — as well as
// TOML mistakes and missing category/weight.
func TestBuiltinSpecs(t *testing.T) {
	// Hermetic: Load() merges the GLOBAL overlay (~/.clew/modules) over the
	// built-ins, so without an isolated HOME this test counts whatever custom
	// modules the developer happens to have — and Go's test cache can mask the
	// drift until an unrelated change re-runs it.
	t.Setenv("HOME", t.TempDir())
	r, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	specs := r.List()
	// Exact: the README module table and CLAUDE.md both document 33 built-ins.
	// A drift (adding/dropping a spec without updating the docs) should fail here,
	// not silently make the count in three places wrong.
	if len(specs) != 33 {
		t.Fatalf("expected exactly 33 built-in specs, got %d — update the README table + CLAUDE.md if this is intentional", len(specs))
	}
	feedKey := strings.NewReplacer(":", "_", "-", "_")
	for _, s := range specs {
		data := PromptData{
			ProjectName: "demo", ProjectPath: "/tmp/demo",
			HeadSHA: "abc1234", Date: "2026-07-04",
			Params: map[string]string{},
			Refs:   map[string]string{},
			Feeds:  map[string]string{},
		}
		for _, p := range s.Params {
			data.Params[p.Name] = "x"
			data.Refs[p.Name] = "x"
		}
		for _, f := range s.Feeds {
			data.Feeds[feedKey.Replace(f)] = "x"
		}
		if _, err := Render(s, data); err != nil {
			t.Errorf("%s: %v (prompt likely references a param/feed it does not declare)", s.ID, err)
		}
		// parseSpec caps declared reports at maxReportsPerSpec (16). The
		// shipped specs declare at most 2 (architecture, import-graph,
		// key-flow), pinned here so the cap can never silently refuse a
		// built-in: a spec growing past 2 fails this line, not Load.
		if len(s.Reports) > 2 {
			t.Errorf("%s: declares %d reports; built-ins declare at most 2 — raise this assertion deliberately, keeping it under maxReportsPerSpec (%d)", s.ID, len(s.Reports), maxReportsPerSpec)
		}
		if s.Category == "" || s.Weight == 0 {
			t.Errorf("%s: built-ins must declare category and weight (got %q, %d) — the sidebar grouping depends on them", s.ID, s.Category, s.Weight)
		}
		// Provenance is what the UI badges and what the engine stamps onto every
		// report. A built-in that came back as anything else means the loader
		// stopped labelling layers, which would make a repo-supplied override
		// indistinguishable from a shipped module.
		if s.Origin != OriginBuiltin {
			t.Errorf("%s: built-in Origin = %q, want %q", s.ID, s.Origin, OriginBuiltin)
		}
		if s.Overrides != "" {
			t.Errorf("%s: a built-in shadows nothing, so Overrides should be empty; got %q", s.ID, s.Overrides)
		}
	}
}

func TestParseMultiReport(t *testing.T) {
	spec := &Spec{ID: "architecture", Reports: []ReportDecl{
		{ID: "architecture-context", Kind: KindMermaid},
		{ID: "architecture-container", Kind: KindMermaid},
	}}
	out := "===REPORT id=architecture-context===\nC4Context\ntitle x\n===END===\n" +
		"===REPORT id=architecture-container===\n```mermaid\nC4Container\n```\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 2 {
		t.Fatalf("want 2 reports, got %d", len(parsed))
	}
	if !strings.HasPrefix(parsed[1].Body, "C4Container") {
		t.Errorf("fences not stripped: %q", parsed[1].Body)
	}
}

// Agents echo the report manifest's attributes into the marker line, so the
// parser must accept them.
func TestParseMarkerWithAttributes(t *testing.T) {
	spec := &Spec{ID: "architecture", Reports: []ReportDecl{
		{ID: "architecture-context", Kind: KindMermaid},
		{ID: "architecture-container", Kind: KindMermaid},
	}}
	out := "===REPORT id=architecture-context kind=mermaid title=\"C4 — system context\"===\nC4Context\ntitle x\n===END===\n" +
		"===REPORT id=architecture-container kind=mermaid title=\"C4 — containers\"===\nC4Container\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 2 {
		t.Fatalf("want 2 reports, got %d", len(parsed))
	}
	if !strings.HasPrefix(parsed[0].Body, "C4Context") {
		t.Errorf("marker attributes leaked into body: %q", parsed[0].Body)
	}
}

func TestParseSingleReportWithoutMarkers(t *testing.T) {
	spec := &Spec{ID: "overview", Reports: []ReportDecl{{ID: "overview", Kind: KindMarkdown}}}
	parsed, err := ParseOutput(spec, "# Overview\nplain markdown, no markers")
	if err != nil || len(parsed) != 1 {
		t.Fatalf("parsed=%v err=%v", parsed, err)
	}
}

// A single-report module's agent routinely wraps its output in a marker whose id
// it invented (it isn't told the declared id), or leaves the literal <report-id>
// placeholder. Both must still parse to the one declared report with the marker
// lines stripped; strict id-matching here would fail every single-report module
// with "output missing report(s)".
func TestParseSingleReportToleratesMarkerID(t *testing.T) {
	spec := &Spec{ID: "dependencies", Reports: []ReportDecl{{ID: "dependencies", Kind: KindMarkdown}}}

	// Invented, well-formed id that does not match the declared report id.
	parsed, err := ParseOutput(spec, "===REPORT id=dependency-surface===\n# Deps\nbody line\n===END===")
	if err != nil || len(parsed) != 1 {
		t.Fatalf("invented id: parsed=%v err=%v", parsed, err)
	}
	if parsed[0].Body != "# Deps\nbody line" {
		t.Errorf("invented id: body not clean: %q", parsed[0].Body)
	}

	// Literal placeholder the agent forgot to fill (openMarkerLineRe's id
	// pattern can't match "<...>").
	parsed, err = ParseOutput(spec, "===REPORT id=<report-id>===\n# Deps\nbody line\n===END===")
	if err != nil || len(parsed) != 1 {
		t.Fatalf("placeholder: parsed=%v err=%v", parsed, err)
	}
	if strings.Contains(parsed[0].Body, "===") {
		t.Errorf("placeholder: stray marker lines left in body: %q", parsed[0].Body)
	}
}

// The limit of that leniency: a single-report body that legitimately QUOTES the
// output protocol — clew analyzing its own repo, a
// change-digest echoing it — must be preserved intact, not truncated to the quoted
// fragment or have marker-like lines stripped mid-body. And >1 report blocks for
// a single-report spec must error (→ one retry) rather than be concatenated.
func TestParseSingleReportPreservesMarkerLikeBody(t *testing.T) {
	spec := &Spec{ID: "overview", Reports: []ReportDecl{{ID: "overview", Kind: KindMarkdown}}}

	// A full ===REPORT…===/===END=== block quoted mid-prose: keep the WHOLE body.
	quoted := "Intro that matters.\n===REPORT id=foo===\ninner\n===END===\nTrailing that matters."
	parsed, err := ParseOutput(spec, quoted)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("quoted-block: parsed=%v err=%v", parsed, err)
	}
	if parsed[0].Body != quoted {
		t.Errorf("quoted-block: body altered:\n got %q\nwant %q", parsed[0].Body, quoted)
	}

	// A bare ===END=== content line must survive verbatim.
	bare := "before\n===END===\nafter"
	parsed, err = ParseOutput(spec, bare)
	if err != nil || len(parsed) != 1 {
		t.Fatalf("bare-END: parsed=%v err=%v", parsed, err)
	}
	if parsed[0].Body != bare {
		t.Errorf("bare-END: body altered: got %q want %q", parsed[0].Body, bare)
	}

	// Two report blocks for a single-report spec: ambiguous → error (→ retry).
	if _, err := ParseOutput(spec, "===REPORT id=a===\nAAA\n===END===\n===REPORT id=b===\nBBB\n===END==="); err == nil {
		t.Error("two-block single-report: want error (→retry), got nil")
	}
}

// The MULTI-report counterpart of the test above, and the case the lenient
// single-report path never covered: a multi-report spec's prose report may also
// quote this protocol, and must not be truncated at the quoted ===END===. The
// quotes here sit inside a FENCE, so this pins the fence rule; the unfenced
// LAST-closer pairing is TestParseMultiReportPairsWithTheLastEnd's.
//
// This one is silent, which is what makes it the worst of the family: markdown's
// Validate is a no-op, so a body cut at a quoted marker passes validation and is
// STORED, with no error and no retry. import-graph (graph + notes) and key-flow
// (diagram + notes) are exactly this shape — a diagram plus a long-form prose
// report — so clew documenting its own protocol, or any repo that documents a
// marker protocol, is the live trigger.
func TestParseMultiReportPreservesMarkerLikeBody(t *testing.T) {
	spec := &Spec{ID: "import-graph", Reports: []ReportDecl{
		{ID: "import-graph", Kind: KindMermaid},
		{ID: "import-notes", Kind: KindMarkdown},
	}}

	// (a) A quoted block using the placeholder id, inside a fence. Only the
	// quoted ===END=== is the hazard here — the opener is unmatchable.
	notes := "The engine wraps each report:\n\n" +
		"```\n===REPORT id=<report-id>===\n<report body>\n===END===\n```\n\n" +
		"This closing paragraph must survive."
	out := "===REPORT id=import-graph===\ngraph TD\n  A --> B\n===END===\n" +
		"===REPORT id=import-notes===\n" + notes + "\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("placeholder-id quote: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("want 2 reports, got %d", len(parsed))
	}
	if parsed[1].Body != notes {
		t.Errorf("placeholder-id quote: notes truncated at the quoted marker:\n got %q\nwant %q", parsed[1].Body, notes)
	}

	// (b) The harder shape: the quoted block uses a REAL, matchable id (a report
	// documenting the protocol has every reason to show a concrete one), so the
	// quoted opener could be mistaken for a report boundary too. Inside a fence,
	// neither marker is a boundary.
	notes = "For example:\n\n" +
		"```\n===REPORT id=import-notes===\nthe body\n===END===\n```\n\n" +
		"And this trailing analysis must survive too."
	out = "===REPORT id=import-graph===\ngraph TD\n  A --> B\n===END===\n" +
		"===REPORT id=import-notes===\n" + notes + "\n===END==="
	parsed, err = ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("real-id quote: %v", err)
	}
	if parsed[1].Body != notes {
		t.Errorf("real-id quote: notes truncated:\n got %q\nwant %q", parsed[1].Body, notes)
	}
	// The diagram must be unaffected by any of this.
	if parsed[0].Body != "graph TD\n  A --> B" {
		t.Errorf("diagram body altered: %q", parsed[0].Body)
	}
}

// A closed-grammar kind (mermaid/json) keeps a CORRECT strict marker match even
// when the agent prefixed prose, because taking the output verbatim would put
// that prose first and Validate requires the body to start with a diagram type.
//
// The data-model-on-zod shape (observed on the zod smoke repo): the agent
// correctly emits ===REPORT id=data-model=== wrapping a valid
// NO_PERSISTENT_DATA_MODEL erDiagram (the honest no-persistence path, exactly as
// the spec asks) but opens with one line explaining why — the lenient
// single-report path would discard the good match, so the body would begin
// "Zod" and fail the contract.
func TestParseClosedKindKeepsStrictMatchOverPreamble(t *testing.T) {
	out := "Zod is a schema library — no database.\n\n" +
		"===REPORT id=data-model===\nerDiagram\n    NO_PERSISTENT_DATA_MODEL {\n        string searched \"none\"\n    }\n===END==="

	spec := &Spec{ID: "data-model", Reports: []ReportDecl{{ID: "data-model", Kind: KindMermaid}}}
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("mermaid + preamble must parse, got %v", err)
	}
	if !strings.HasPrefix(parsed[0].Body, "erDiagram") {
		t.Errorf("body must start at the diagram, got %q", parsed[0].Body)
	}
	if strings.Contains(parsed[0].Body, "schema library") || strings.Contains(parsed[0].Body, "===") {
		t.Errorf("preamble/markers leaked into body: %q", parsed[0].Body)
	}

	// Same shape as JSON.
	jspec := &Spec{ID: "j", Reports: []ReportDecl{{ID: "j", Kind: KindJSON}}}
	parsed, err = ParseOutput(jspec, "Here it is:\n===REPORT id=j===\n{\"a\":1}\n===END===")
	if err != nil || parsed[0].Body != `{"a":1}` {
		t.Errorf("json + preamble: body=%q err=%v", parsed[0].Body, err)
	}

	// An INVENTED id still falls back to the lenient unwrap (unchanged behavior),
	// so the leniency that keeps every single-report module working is intact.
	parsed, err = ParseOutput(spec, "===REPORT id=invented-name===\nerDiagram\n  A||--|{B : x\n===END===")
	if err != nil || !strings.HasPrefix(parsed[0].Body, "erDiagram") {
		t.Errorf("invented id must still unwrap: body=%q err=%v", parsed[0].Body, err)
	}

	// MARKDOWN is deliberately NOT changed: its body may legitimately quote this
	// protocol, so it keeps the verbatim rule (preambles are prevented at the
	// source by SystemPrompt). Pinned so the exclusion is a decision, not a gap.
	mspec := &Spec{ID: "m", Reports: []ReportDecl{{ID: "m", Kind: KindMarkdown}}}
	md := "Intro prose.\n===REPORT id=m===\n# Body\n===END==="
	parsed, err = ParseOutput(mspec, md)
	if err != nil || parsed[0].Body != md {
		t.Errorf("markdown must stay verbatim: body=%q err=%v", parsed[0].Body, err)
	}
}

// The limit of that rescue: a mermaid body that is ALREADY VALID must be kept
// whole even when the scan also matches a pair quoted inside it. This is the
// clew-on-clew case — a diagram documenting this very output protocol — and it is
// why preferStrictMatch requires the verbatim body to fail validation first.
// Preferring the strict match unconditionally would truncate this to the quoted
// fragment and then fail the run on "body does not start with a known mermaid
// diagram type".
func TestParseValidSelfReferentialMermaidStaysWhole(t *testing.T) {
	spec := &Spec{ID: "architecture", Reports: []ReportDecl{{ID: "architecture-context", Kind: KindMermaid}}}
	// Valid flowchart; a node label quotes the protocol using the DECLARED id, and
	// the body ends on a quoted ===END===, so the scan matches inside it.
	out := "flowchart TD\n" +
		"  A[\"the parser matches ===REPORT id=architecture-context===\"]\n" +
		"  B[\"and then the body\"]\n" +
		"  A --> B\n" +
		"===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("a valid self-referential diagram must parse, got %v", err)
	}
	if parsed[0].Body != out {
		t.Errorf("body was truncated to the quoted fragment:\n got %q\nwant %q", parsed[0].Body, out)
	}
}

// Fence-awareness must not COST a report. An unbalanced ``` in one body leaves
// the scanner "inside" a fence for the rest of the output, so every later opener
// is swallowed and a multi-report run fails with "output missing report(s)" —
// burning its one retry and, if the agent repeats the shape, billing twice for
// nothing. Unclosed fences are an ordinary thing for an agent to emit.
//
// The rescue is non-regressive by construction (see ParseOutput): it only runs
// when a declared report is already missing, so it can never undo the
// fenced-quote handling that TestParseMultiReportPreservesMarkerLikeBody pins.
func TestParseMultiReportSurvivesAnUnbalancedFence(t *testing.T) {
	spec := &Spec{ID: "g", Reports: []ReportDecl{
		{ID: "a", Kind: KindMarkdown},
		{ID: "b", Kind: KindMarkdown},
	}}
	out := "===REPORT id=a===\nintro\n```\nan unclosed fence\n===END===\n" +
		"===REPORT id=b===\nthe second report\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("an unbalanced fence must not lose a report: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("want 2 reports, got %d", len(parsed))
	}
	if parsed[1].Body != "the second report" {
		t.Errorf("second report body = %q", parsed[1].Body)
	}
}

// A single markdown report whose agent forgot the closer: the opener line is
// NOT part of the body — markdown's no-op Validate would otherwise store it as
// the report's first line — and the body runs to the end of the output.
func TestParseSingleReportToleratesMissingEnd(t *testing.T) {
	s := &Spec{ID: "overview", Name: "O", Kind: KindMarkdown, Reports: []ReportDecl{{ID: "overview", Kind: KindMarkdown}}}
	applyDefaults(s)
	out, err := ParseOutput(s, "===REPORT id=overview===\n# Body\nmore\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := out[0].Body; got != "# Body\nmore" {
		t.Fatalf("body = %q, want the opener stripped and the tail kept", got)
	}
}

// The LAST-closer rule, UNFENCED: a body that quotes ===END=== on a bare line
// keeps everything after the quote. The fenced variant is covered elsewhere and
// is handled by the fence rule, so only this case pins the pairing itself —
// pairing with the FIRST closer passed every other test.
func TestParseMultiReportPairsWithTheLastEnd(t *testing.T) {
	s := &Spec{ID: "m", Name: "M", Kind: KindMarkdown, Reports: []ReportDecl{{ID: "a", Kind: KindMarkdown}, {ID: "b", Kind: KindMarkdown}}}
	applyDefaults(s)
	out, err := ParseOutput(s, "===REPORT id=a===\nA1\n===END===\nA2\n===END===\n===REPORT id=b===\nB\n===END===\n")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range out {
		got[p.Decl.ID] = p.Body
	}
	if got["a"] != "A1\n===END===\nA2" || got["b"] != "B" {
		t.Fatalf("bodies = %q, want a to keep its quoted closer and tail", got)
	}
}

// An UNFENCED whole-line marker with an id the spec never declared, quoted
// mid-body after the real reports opened, is a body line: once a declared
// report has opened, only declared ids are boundaries. Without that rule the
// quote ends the notes report at the quoted line — silently, since every
// declared id is still found and markdown's Validate is a no-op. A
// MISSPELLED declared id is still undeclared, so the report it should have
// opened comes back missing — an error, and the one retry — never a guess.
func TestParseMultiReportKeepsUnfencedForeignMarkerInBody(t *testing.T) {
	spec := &Spec{ID: "import-graph", Reports: []ReportDecl{
		{ID: "import-graph", Kind: KindMermaid},
		{ID: "import-notes", Kind: KindMarkdown},
	}}
	notes := "The engine wraps each report, for example:\n\n" +
		"===REPORT id=example===\nthe body\n===END===\n\n" +
		"And this trailing analysis must survive."
	out := "===REPORT id=import-graph===\ngraph TD\n  A --> B\n===END===\n" +
		"===REPORT id=import-notes===\n" + notes + "\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatalf("foreign marker: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("want 2 reports, got %d", len(parsed))
	}
	if parsed[1].Body != notes {
		t.Errorf("notes truncated at the quoted foreign marker:\n got %q\nwant %q", parsed[1].Body, notes)
	}
	if parsed[0].Body != "graph TD\n  A --> B" {
		t.Errorf("diagram body altered: %q", parsed[0].Body)
	}

	// Non-regressive: a misspelled declared id is not rescued into a body.
	misspelled := "===REPORT id=import-graph===\ngraph TD\n  A --> B\n===END===\n" +
		"===REPORT id=import-nots===\nnotes body\n===END==="
	if _, err := ParseOutput(spec, misspelled); err == nil || !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), "import-notes") {
		t.Errorf("misspelled declared id: want a missing-report error naming import-notes, got %v", err)
	}
}

// The single-report shape of the same hazard: the agent used the DECLARED id
// and quoted an undeclared marker on its own line mid-body. The quote is a
// body line, so one opener remains and the lenient unwrap keeps the whole
// body — including the quoted marker pair — instead of the strict match
// truncating it at the quote.
func TestParseSingleReportKeepsUnfencedForeignMarkerWhenDeclaredIDUsed(t *testing.T) {
	spec := &Spec{ID: "overview", Reports: []ReportDecl{{ID: "overview", Kind: KindMarkdown}}}
	body := "Intro that matters.\n===REPORT id=foo===\ninner\n===END===\nTrailing that matters."
	parsed, err := ParseOutput(spec, "===REPORT id=overview===\n"+body+"\n===END===")
	if err != nil || len(parsed) != 1 {
		t.Fatalf("parsed=%v err=%v", parsed, err)
	}
	if parsed[0].Body != body {
		t.Errorf("body truncated at the quoted foreign marker:\n got %q\nwant %q", parsed[0].Body, body)
	}
}
