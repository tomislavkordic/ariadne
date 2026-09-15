package report

import (
	"strings"
	"testing"
	"time"
)

func TestExtractCitations(t *testing.T) {
	body := "See decode.go:143 and internal/api/api.go:20-42 for details.\n" +
		"Inline `parse.go:5` counts too.\n" +
		"A dot-directory .github/workflows/ci.yml:12 must keep its leading dot.\n" +
		"Not a time 3:42, not a version 1.19, not a bare word foo:5.\n" +
		"```go\nignored.go:99\n```\n" +
		"Trailing README.md:16-19."

	got := ExtractCitations(body)
	want := []Citation{
		{File: "decode.go", Line: 143, End: 143},
		{File: "internal/api/api.go", Line: 20, End: 42},
		{File: "parse.go", Line: 5, End: 5},                   // inline `code` is linkified, so extracted
		{File: ".github/workflows/ci.yml", Line: 12, End: 12}, // dot-directory: leading dot preserved
		{File: "README.md", Line: 16, End: 19},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d citations %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("citation %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestExtractCitationsWithContext(t *testing.T) {
	body := "The parser lives in decode.go:143 and handles TOML.\n" +
		"```go\nignored.go:99\n```\n" +
		"See also internal/api/api.go:20-42 for the surface."

	got := ExtractCitationsWithContext(body)
	if len(got) != 2 { // the fenced ignored.go:99 is excluded
		t.Fatalf("got %d citations, want 2: %+v", len(got), got)
	}
	if got[0].File != "decode.go" || got[0].Line != 143 {
		t.Errorf("citation 0 = %+v", got[0].Citation)
	}
	if got[0].Snippet != "The parser lives in decode.go:143 and handles TOML." {
		t.Errorf("snippet 0 = %q", got[0].Snippet)
	}
	if got[1].File != "internal/api/api.go" || got[1].Line != 20 || got[1].End != 42 {
		t.Errorf("citation 1 = %+v", got[1].Citation)
	}
	if got[1].Snippet != "See also internal/api/api.go:20-42 for the surface." {
		t.Errorf("snippet 1 = %q", got[1].Snippet)
	}

	// A citation buried in a long paragraph yields a capped snippet.
	long := strings.Repeat("word ", 100) + "buried.go:7 " + strings.Repeat("more ", 100)
	cc := ExtractCitationsWithContext(long)
	if len(cc) != 1 {
		t.Fatalf("got %d, want 1", len(cc))
	}
	if r := []rune(cc[0].Snippet); len(r) > snippetMax+1 { // +1 for the ellipsis
		t.Errorf("snippet not capped: %d runes", len(r))
	}
}

// The fence scanner's CommonMark cases, which a regex pairing any ``` with the
// next ``` gets wrong: a quoting fence keeps its example fenced, an
// unterminated fence runs to the end, a line-start inline code span is not a
// fence, and a tilde fence may carry a backtick in its info string.
func TestExtractCitationsFenceRules(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"quoting fence keeps the inner example fenced",
			"see a.go:1\n````md\n```go\nquoted.go:2\n```\n````\nthen b.go:3\n",
			[]string{"a.go", "b.go"}},
		{"unterminated fence runs to the end",
			"see a.go:1\n```\nhidden.go:2\nstill.go:3",
			[]string{"a.go"}},
		{"a line-start inline code span is a paragraph, not a fence",
			"```x``` is inline, see a.go:1\n```\nhidden.go:2\n```\nb.go:3",
			[]string{"a.go", "b.go"}},
		{"a tilde fence may carry a backtick in its info string",
			"~~~a`b\nhidden.go:2\n~~~\nc.go:4",
			[]string{"c.go"}},
		{"a shorter closer does not close a longer opener",
			"````\n```\nhidden.go:2\n````\nd.go:5",
			[]string{"d.go"}},
		{"four spaces of indent is an indented code block, not a fence marker",
			"    ```\nvisible.go:6\n",
			[]string{"visible.go"}},
	}
	for _, c := range cases {
		var got []string
		for _, ci := range ExtractCitations(c.body) {
			got = append(got, ci.File)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// The well-known extension-less build files are citations too: Makefile:12 is
// a location a reader can open. The known-name branch carries its own word
// boundary, so a name merely ENDING in one (myMakefile) is not a citation, and
// a bare name without a line, a ratio and a clock time stay prose.
func TestExtractCitationsWellKnownExtensionlessFiles(t *testing.T) {
	cases := []struct {
		in   string
		want []Citation
	}{
		{"see Makefile:12 for the gate", []Citation{{File: "Makefile", Line: 12, End: 12}}},
		{"built by docker/Dockerfile:3", []Citation{{File: "docker/Dockerfile", Line: 3, End: 3}}},
		{"owners in .github/CODEOWNERS:1", []Citation{{File: ".github/CODEOWNERS", Line: 1, End: 1}}},
		{"see build/GNUmakefile:7-9", []Citation{{File: "build/GNUmakefile", Line: 7, End: 9}}},
		{"not a citation: myMakefile:3", nil},
		{"a bare Makefile has no line", nil},
		{"a 3:2 ratio", nil},
		{"at 10:30 sharp", nil},
	}
	for _, c := range cases {
		got := ExtractCitations(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q: got %+v, want %+v", c.in, got, c.want)
			continue
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%q: citation %d = %+v, want %+v", c.in, i, got[i], c.want[i])
			}
		}
	}
}

// naiveSnippets is the reference the bounded extractor must agree with on
// ordinary input: the whole enclosing line collapsed and capped per citation.
func naiveSnippets(body string) []CitationContext {
	stripped := stripFences(body)
	var out []CitationContext
	for _, loc := range citationRe.FindAllStringSubmatchIndex(stripped, -1) {
		ls := strings.LastIndexByte(stripped[:loc[0]], '\n') + 1
		le := len(stripped)
		if rel := strings.IndexByte(stripped[loc[1]:], '\n'); rel >= 0 {
			le = loc[1] + rel
		}
		snippet := strings.Join(strings.Fields(stripped[ls:le]), " ")
		if r := []rune(snippet); len(r) > snippetMax {
			snippet = strings.TrimSpace(string(r[:snippetMax])) + "…"
		}
		out = append(out, CitationContext{Citation: citationAt(stripped, loc), Snippet: snippet})
	}
	return out
}

// One prose line the size of a report with thousands of citations on it: the
// snippet is built once per line from a bounded window, so the extraction
// stays linear in the body. Collapsing the whole line per citation is
// quadratic — 5 000 citations on 200 KB is a gigabyte of scanning.
func TestExtractCitationsWithContextBoundedOnOneLongLine(t *testing.T) {
	// Equal to the reference on small input, including the rune cap, the
	// ellipsis and a multi-byte character straddling the cut.
	small := []string{
		"The parser lives in decode.go:143 and handles TOML.\n\nSee internal/api/api.go:20-42 too.",
		strings.Repeat("wörd ", 100) + "buried.go:7 " + strings.Repeat("more ", 100),
		"  leading   and\ttrailing   a.go:1   ",
		strings.Repeat("é", snippetMax) + " x.go:1",
		strings.Repeat("é", snippetMax-1) + " x.go:1",
		"a.go:1 b.go:2 c.go:3 on one line\nd.go:4 on the next",
	}
	for _, body := range small {
		got, want := ExtractCitationsWithContext(body), naiveSnippets(body)
		if len(got) != len(want) {
			t.Fatalf("%q: got %d citations, want %d", body, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%q: citation %d = %+v, want %+v", body, i, got[i], want[i])
			}
		}
	}

	var b strings.Builder
	for i := 0; i < 5000; i++ {
		b.WriteString("some prose about the thing in a.go:1 and more words ")
	}
	body := b.String()
	if len(body) < 200<<10 {
		t.Fatalf("fixture is %d bytes, want at least 200 KB", len(body))
	}
	start := time.Now()
	got := ExtractCitationsWithContext(body)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("extraction took %v on one %d KB line with %d citations", d, len(body)>>10, len(got))
	}
	if len(got) != 5000 {
		t.Fatalf("got %d citations, want 5000", len(got))
	}
	// Every citation shares the line's one snippet, which ends in an ellipsis
	// — the line is longer than both bounds.
	for i, cc := range got {
		if cc.Snippet != got[0].Snippet || !strings.HasSuffix(cc.Snippet, "…") {
			t.Fatalf("citation %d snippet %q, want the shared capped line snippet %q", i, cc.Snippet, got[0].Snippet)
		}
	}
	// The plain extractor returns the same citations without snippet work.
	plain := ExtractCitations(body)
	if len(plain) != len(got) || plain[0] != got[0].Citation || plain[4999] != got[4999].Citation {
		t.Errorf("ExtractCitations disagrees with the context form: %d vs %d", len(plain), len(got))
	}
}
