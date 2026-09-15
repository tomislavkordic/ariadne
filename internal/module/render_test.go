package module

import (
	"strings"
	"testing"
)

// TestRenderRefusesAnAmplifiedPrompt: every feed is capped, but a template can
// reference a feed any number of times. A per-project spec of thousands of
// {{.Feeds.x}} against an 80 KB feed would render to hundreds of MB and be piped
// into the CLI; Render must refuse while executing, before that allocation.
func TestRenderRefusesAnAmplifiedPrompt(t *testing.T) {
	s := &Spec{ID: "amp", Prompt: strings.Repeat("{{.Feeds.x}} ", 3000), Reports: []ReportDecl{{ID: "amp", Kind: KindMarkdown}}}
	data := PromptData{Params: map[string]string{}, Refs: map[string]string{}, Feeds: map[string]string{"x": strings.Repeat("d", 80<<10)}}
	_, err := Render(s, data)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("want a size refusal naming the module, got %v", err)
	}
	// An ordinary prompt with the same feed renders fine.
	ok := &Spec{ID: "fine", Prompt: "Summarise {{.Feeds.x}}", Reports: []ReportDecl{{ID: "fine", Kind: KindMarkdown}}}
	if _, err := Render(ok, data); err != nil {
		t.Fatalf("a single reference must render: %v", err)
	}
}

// Validate's mermaid arm is the cheap gate BEFORE the real parser, so what it
// refuses never reaches the parser that would accept it: a valid diagram fails
// both attempts of a paid run. Two prefixes mermaid accepts ahead of the
// diagram keyword — a --- frontmatter block and %% directive/comment lines —
// and every diagram type mermaid 11 detects must pass; prose and an empty
// body must not.
func TestValidateMermaid(t *testing.T) {
	ok := []string{
		"flowchart TD\n  A --> B",
		"---\ntitle: Pipeline\n---\nflowchart LR\n  A --> B",
		"%%{init: {'theme': 'neutral'}}%%\ngraph TD\n  A --> B",
		"%%{init: {\n  'theme': 'neutral'\n}}%%\nsequenceDiagram\n  A->>B: hi",
		"%% a comment\n\n%% another\nerDiagram\n  A ||--o{ B : has",
		"---\nconfig:\n  theme: base\n---\n%%{init: {}}%%\nC4Context\n  title x",
		"stateDiagram-v2\n  [*] --> A",
		"mindmap\n  root",
		"timeline\n  2024 : x",
		"gitGraph LR:\n  commit",
		"quadrantChart\n  title q",
		"requirementDiagram\n  requirement r { id: 1 }",
		"xychart-beta\n  x-axis [a]",
		"block-beta\n  a",
		"sankey-beta\n  a,b,1",
		"packet-beta\n  0-7: x",
		"architecture-beta\n  group g",
		"kanban\n  todo",
		"radar-beta\n  axis a",
		"treemap-beta\n  \"a\": 1",
		"zenuml\n  A->B: x",
		"journey\n  title j",
		"gantt\n  title g",
		"pie\n  \"a\" : 1",
		"classDiagram\n  class A",
	}
	for _, body := range ok {
		if err := Validate(KindMermaid, body); err != nil {
			t.Errorf("valid mermaid rejected: %v\n%s", err, body)
		}
	}
	bad := map[string]string{
		"prose":                     "Here is the diagram:\nflowchart TD\n  A --> B",
		"empty":                     "",
		"only a directive":          "%%{init: {}}%%\n",
		"only frontmatter":          "---\ntitle: x\n---\n",
		"frontmatter then prose":    "---\ntitle: x\n---\nThe system has three parts.",
		"unknown keyword":           "diagram TD\n  A --> B",
		"fenced (stripFences' job)": "```mermaid\nflowchart TD\n```",
	}
	for name, body := range bad {
		if err := Validate(KindMermaid, body); err == nil {
			t.Errorf("%s: Validate accepted %q", name, body)
		}
	}
}

// The protocol parser's fence rule is the SAME rule as everywhere else in the
// backend (textutil.FenceState): a ```` fence that quotes a ``` example keeps
// the example — marker lines included — fenced. The per-line toggle this
// replaced let the inner ``` close the fence; a quoted opener for the DECLARED
// id then became a second opener, and its fragment silently replaced the real
// notes body (last opener wins, markdown's Validate is a no-op, and
// declaredFound still counted two, so the fence-blind rescue never fired).
func TestParseMultiReportSurvivesAQuotingFence(t *testing.T) {
	spec := &Spec{ID: "import-graph", Reports: []ReportDecl{
		{ID: "import-graph", Kind: KindMermaid},
		{ID: "import-notes", Kind: KindMarkdown},
	}}
	notes := "The README shows the protocol inside a fence:\n\n" +
		"````markdown\n```\n===REPORT id=import-notes===\nx\n===END===\n```\n````\n\n" +
		"This closing paragraph must survive."
	out := "===REPORT id=import-graph===\ngraph TD\n  A --> B\n===END===\n" +
		"===REPORT id=import-notes===\n" + notes + "\n===END==="
	parsed, err := ParseOutput(spec, out)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range parsed {
		got[p.Decl.ID] = p.Body
	}
	if got["import-notes"] != notes {
		t.Errorf("notes truncated to the quoted fragment:\n got %q\nwant %q", got["import-notes"], notes)
	}
	if got["import-graph"] != "graph TD\n  A --> B" {
		t.Errorf("graph body = %q", got["import-graph"])
	}
}

// stripFences unwraps ``` AND ~~~ (agents use both), removes only an
// OUTERMOST pair, and leaves markdown alone.
func TestStripFencesBothMarkers(t *testing.T) {
	cases := map[string]string{
		"```mermaid\nflowchart TD\n  A --> B\n```":      "flowchart TD\n  A --> B",
		"~~~json\n{\"a\": 1}\n~~~":                      "{\"a\": 1}",
		"````\nflowchart TD\n```\ninner\n```\n````":     "flowchart TD\n```\ninner\n```",
		"```\nflowchart TD\n  A --> B":                  "flowchart TD\n  A --> B", // no closer: body runs to the end
		"flowchart TD\n  A --> B":                       "flowchart TD\n  A --> B",
		"```mermaid\nflowchart TD\n```\ntrailing prose": "flowchart TD\n```\ntrailing prose",
	}
	for in, want := range cases {
		if got := stripFences(in, KindMermaid); got != want {
			t.Errorf("stripFences(%q) = %q, want %q", in, got, want)
		}
	}
	md := "```\nkept\n```"
	if got := stripFences(md, KindMarkdown); got != md {
		t.Errorf("markdown must be left alone, got %q", got)
	}
}
