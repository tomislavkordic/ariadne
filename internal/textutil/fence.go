package textutil

import "strings"

// FenceMarker reports whether the trimmed line t starts with a fence run (three
// or more of ` or ~): the marker char, the run length and the rest of the line
// (a fence's info string), or n == 0.
func FenceMarker(t string) (c byte, n int, rest string) {
	if t == "" || (t[0] != '`' && t[0] != '~') {
		return 0, 0, ""
	}
	c = t[0]
	for n < len(t) && t[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, ""
	}
	return c, n, t[n:]
}

// FenceState is the ONE fenced-code scanner the backend has, shared by the
// citation extractor and the published-title scan (internal/report) and the
// output-protocol parser (internal/module, scanMarkers), so no two of them can
// disagree about what a fence is — and so all of them agree with the renderer
// (marked, and mermaidSplit.ts on the frontend), which does not linkify inside
// <pre>. CommonMark's rules, as far as they matter here: a fence opens on a
// line whose first non-blank run is three or more backticks or tildes (up to
// three spaces of indent; four is an indented code block, left to the caller);
// a backtick fence's info string may not contain a backtick (a line-start
// inline code span is a paragraph); it closes only on a line of the SAME char,
// at least as long, with nothing else on it — so a ```` quoting fence keeps the
// ``` example inside it; and an unterminated fence runs to the end. A regex
// that paired any ``` with the next ``` got the quoting and unterminated cases
// wrong, and so indexed citations the reader never saw as buttons — and the
// protocol parser's own per-line toggle let a ``` inside a ```` quote close the
// fence, so a quoted ===REPORT marker inside it split a real report.
//
// It lives here rather than in internal/report because internal/report imports
// internal/module (report.Ext keys on module.ReportKind), so the module package
// could not import it from there.
type FenceState struct {
	open byte
	n    int
}

// Step consumes one line and reports whether it is fenced — the fence markers
// themselves included.
func (f *FenceState) Step(line string) bool {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) >= 4 {
		t = "" // indented code, never a fence marker
	}
	t = strings.TrimSpace(t)
	c, n, rest := FenceMarker(t)
	if f.open == 0 {
		if n == 0 || (c == '`' && strings.IndexByte(rest, '`') >= 0) {
			return false
		}
		f.open, f.n = c, n
		return true
	}
	if n > 0 && c == f.open && n >= f.n && strings.TrimSpace(rest) == "" {
		f.open, f.n = 0, 0
	}
	return true
}
