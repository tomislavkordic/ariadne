package textutil

import (
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// Clip must never cut mid-rune — agent prose and subprocess stderr are full of
// multibyte characters (em dashes, curly quotes, accented path components), and
// a byte-boundary cut renders as mojibake.
func TestClip(t *testing.T) {
	if got := Clip("abc", 10); got != "abc" {
		t.Errorf("short string should be untouched; got %q", got)
	}
	if got := Clip("  padded  ", 10); got != "padded" {
		t.Errorf("input should be trimmed; got %q", got)
	}
	if got := Clip("abcdef", 4); got != "abcd…" {
		t.Errorf("ascii clip = %q, want %q", got, "abcd…")
	}
	// "éé" is 4 bytes; a cut at 3 lands mid-rune and must back off.
	if got := Clip("éé", 3); got != "é…" {
		t.Errorf("mid-rune clip = %q, want %q", got, "é…")
	}
	// A realistic case: a path with an accented component, cut anywhere.
	path := "/Users/Tomislav Kordić/repo/internal/run/engine.go"
	for n := 1; n < len(path); n++ {
		got := Clip(path, n)
		if !utf8.ValidString(got) {
			t.Fatalf("Clip(path, %d) produced invalid UTF-8: %q", n, got)
		}
	}
	if got := Clip(strings.Repeat("→", 100), 100); !utf8.ValidString(got) {
		t.Errorf("clip produced invalid UTF-8: %q", got)
	}
	// A caller whose budget ran out must get a value, not a slice-bounds panic.
	if got := Clip("anything", 0); got != "…" {
		t.Errorf("Clip(_, 0) = %q, want the ellipsis", got)
	}
	if got := Clip("anything", -5); got != "…" {
		t.Errorf("Clip(_, negative) = %q, want the ellipsis", got)
	}
	if got := Clip("   ", -5); got != "" {
		t.Errorf("Clip(blank, negative) = %q, want empty", got)
	}
}

// CapWriter backs subprocess stderr, so the properties that matter are: it never
// grows past Max however much is written, it never fails or short-writes (that
// would surface to the child as an I/O error), and it admits when it dropped
// something rather than looking like the complete output.
func TestCapWriter(t *testing.T) {
	w := &CapWriter{Max: 10}
	n, err := w.Write([]byte("abcdef"))
	if n != 6 || err != nil {
		t.Fatalf("Write = (%d, %v), want (6, nil)", n, err)
	}
	if got := w.String(); got != "abcdef" {
		t.Errorf("under cap = %q, want %q", got, "abcdef")
	}

	// Straddles the cap: 4 bytes fit, 6 are dropped, and the full length is still
	// reported as written.
	if n, err = w.Write([]byte("0123456789")); n != 10 || err != nil {
		t.Fatalf("Write = (%d, %v), want (10, nil)", n, err)
	}
	got := w.String()
	if !strings.HasPrefix(got, "abcdef0123") {
		t.Errorf("must retain the head of the stream, got %q", got)
	}
	if !strings.Contains(got, "+6 more bytes") {
		t.Errorf("dropped bytes must be stated, got %q", got)
	}

	// Writes past a full buffer keep counting and keep succeeding.
	big := strings.Repeat("x", 1<<20)
	if n, err = w.Write([]byte(big)); n != len(big) || err != nil {
		t.Fatalf("Write past cap = (%d, %v), want (%d, nil)", n, err, len(big))
	}
	if len(w.buf) > 10 {
		t.Errorf("retained %d bytes, cap is 10", len(w.buf))
	}
	if !strings.Contains(w.String(), "+1048582 more bytes") {
		t.Errorf("drop count wrong: %q", w.String())
	}

	// Max <= 0 stores nothing but still accepts and counts every write.
	zero := &CapWriter{}
	if n, err = zero.Write([]byte("hello")); n != 5 || err != nil {
		t.Fatalf("zero-cap Write = (%d, %v), want (5, nil)", n, err)
	}
	if got := zero.String(); !strings.Contains(got, "+5 more bytes") {
		t.Errorf("zero-cap should report the drop, got %q", got)
	}
}

// Reading the capture while the child is still writing must not race. This is the
// real usage: os/exec copies a non-*os.File Stderr on an internal goroutine that
// only cmd.Wait() joins, and pdf.go reports the browser's stderr on its timeout
// path — i.e. before Wait, while the browser is still running. Run with -race;
// without the lock in CapWriter this fails.
func TestCapWriterConcurrentReadWrite(t *testing.T) {
	w := &CapWriter{Max: 64}
	var wg sync.WaitGroup
	stop := make(chan struct{})

	wg.Add(1)
	go func() { // the "child" writing stderr
		defer wg.Done()
		for i := 0; i < 2000; i++ {
			w.Write([]byte("noise from a chatty subprocess\n"))
		}
		close(stop)
	}()

	wg.Add(1)
	go func() { // a reader building an error message mid-flight
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = w.String()
			}
		}
	}()
	wg.Wait()

	// Still coherent afterwards: head retained, remainder counted, nothing lost.
	got := w.String()
	if !strings.HasPrefix(got, "noise from a chatty subprocess") {
		t.Errorf("head not retained: %q", got)
	}
	if !strings.Contains(got, "more bytes") {
		t.Errorf("drops not reported: %q", got)
	}
}

// CutClean is the ONE line-boundary truncation (ReadHead, the diff feed, the
// Q&A history all cut through it), so its edges are pinned here rather than
// re-derived per caller: the cut lands on the LAST newline inside the window
// and drops the partial final line; the one exception is a window whose only
// newline is its first byte, where the partial line is kept — deliberate: the
// caller labels the result as cut either way, and an empty result would present
// a body that exists as one that does not. A window with no newline is cut at
// the cap on a rune boundary. Tabs are bytes like any other — indentation plays
// no part in where the cut lands.
func TestCutClean(t *testing.T) {
	check := func(name string, in string, max int, want string, wantCut bool) {
		t.Helper()
		got, cut := CutClean([]byte(in), max)
		if string(got) != want || cut != wantCut {
			t.Errorf("%s: CutClean(%q, %d) = (%q, %v), want (%q, %v)", name, in, max, got, cut, want, wantCut)
		}
		if !utf8.Valid(got) {
			t.Errorf("%s: produced invalid UTF-8: %q", name, got)
		}
	}
	check("fits", "a\nb\n", 10, "a\nb\n", false)
	check("fits exactly", "a\nb", 3, "a\nb", false)
	check("zero cap means no cut", "a\nb\nc", 0, "a\nb\nc", false)
	check("negative cap means no cut", "a\nb\nc", -1, "a\nb\nc", false)
	// The cut lands on the LAST newline inside the window: "line1\nlin" → "line1".
	check("line boundary", "line1\nline2\nline3", 9, "line1", true)
	check("boundary at the window's end", "line1\nline2\nline3", 12, "line1\nline2", true)
	check("tab-indented lines are bytes like any other", "\tfoo\n\tbar\n\tbaz", 8, "\tfoo", true)
	// Newline ONLY at index 0: the i > 0 branch is skipped and the partial line
	// is kept rather than cutting to nothing.
	check("newline only as the first byte keeps the partial line", "\nabcdefgh", 5, "\nabcd", true)
	check("no newline at all cuts at the cap", "abcdefgh", 3, "abc", true)
	// "ééé" is six bytes; a cap of 3 lands mid-rune and trims back to "é".
	check("mid-rune cap backs off", "ééé", 3, "é", true)
	// A body of only continuation-less bytes still returns something valid.
	check("cap of one on multibyte", "é", 1, "", true)
}

// fenceWalk feeds lines to one FenceState and returns Step's answer per line.
func fenceWalk(lines ...string) []bool {
	var f FenceState
	out := make([]bool, len(lines))
	for i, l := range lines {
		out[i] = f.Step(l)
	}
	return out
}

func boolsEqual(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// FenceState is the ONE fenced-code scanner shared by the citation extractor,
// the published-title scan and the output-protocol parser, so what it calls
// fenced is pinned here once. The CommonMark rules it applies: ``` and ~~~
// open; a closer is the SAME char, at least as long as the opener, with nothing
// but whitespace after it (so a ```` quoting fence keeps a ``` example fenced);
// an unterminated fence runs to the end; up to three spaces of indent still
// mark a fence and four never do; a backtick opener whose info string carries a
// backtick is a paragraph, not a fence.
//
// One divergence from CommonMark, pinned as the current behaviour: only SPACES
// count as indent. A TAB before the run (CommonMark: a tab advances to the next
// multiple of four columns, so a tab-indented ``` is an indented code block) is
// trimmed as whitespace and the line opens a fence here.
func TestFenceState(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  []bool
	}{
		{"backtick fence opens, holds and closes", []string{"```go", "x := 1", "```", "after"}, []bool{true, true, true, false}},
		{"tilde fence opens, holds and closes", []string{"~~~", "x", "~~~", "after"}, []bool{true, true, true, false}},
		{"a closer shorter than the opener does not close", []string{"````", "```", "x", "````", "after"}, []bool{true, true, true, true, false}},
		{"a quoting fence keeps its example fenced, markers included", []string{"````markdown", "```go", "code", "```", "````", "after"}, []bool{true, true, true, true, true, false}},
		{"a closer longer than the opener closes", []string{"```", "x", "`````", "after"}, []bool{true, true, true, false}},
		{"the other char does not close", []string{"```", "~~~", "x"}, []bool{true, true, true}},
		{"a closer with text after it is content", []string{"```", "``` x", "after"}, []bool{true, true, true}},
		{"trailing spaces after a closer are fine", []string{"```", "x", "```   ", "after"}, []bool{true, true, true, false}},
		{"an unterminated fence runs to the end", []string{"```", "a", "b", "# not a heading"}, []bool{true, true, true, true}},
		{"one space of indent still marks a fence", []string{" ```", "x", " ```", "after"}, []bool{true, true, true, false}},
		{"three spaces of indent still mark a fence", []string{"   ```", "x", "   ```", "after"}, []bool{true, true, true, false}},
		{"four spaces of indent never mark a fence", []string{"    ```", "plain"}, []bool{false, false}},
		{"four spaces of indent do not close either", []string{"```", "    ```", "still inside"}, []bool{true, true, true}},
		{"a backtick opener with a backtick in its info string is a paragraph", []string{"```foo`bar", "plain"}, []bool{false, false}},
		{"a tilde opener may carry backticks in its info string", []string{"~~~ `x`", "inside", "~~~", "after"}, []bool{true, true, true, false}},
		{"two backticks are inline code, not a fence", []string{"``x``", "plain"}, []bool{false, false}},
		{"blank and plain lines outside a fence are not fenced", []string{"", "text", "  more"}, []bool{false, false, false}},
		// The divergence, pinned: a tab is not counted as indent, so a
		// tab-indented run opens a fence (CommonMark would read it as indented
		// code). Changing this changes what the renderer and the three scanners
		// agree on — update this case with the code.
		{"a tab-indented run opens a fence (divergence from CommonMark)", []string{"\t```", "x", "```", "after"}, []bool{true, true, true, false}},
	}
	for _, c := range cases {
		if got := fenceWalk(c.lines...); !boolsEqual(got, c.want) {
			t.Errorf("%s: Step over %q = %v, want %v", c.name, c.lines, got, c.want)
		}
	}
	// FenceMarker, the run detector both halves of Step use.
	if c, n, rest := FenceMarker("```go"); c != '`' || n != 3 || rest != "go" {
		t.Errorf("FenceMarker(```go) = %q %d %q", c, n, rest)
	}
	if c, n, rest := FenceMarker("~~~~~"); c != '~' || n != 5 || rest != "" {
		t.Errorf("FenceMarker(~~~~~) = %q %d %q", c, n, rest)
	}
	for _, not := range []string{"", "``", "~~", "x```", " ```"} {
		if _, n, _ := FenceMarker(not); n != 0 {
			t.Errorf("FenceMarker(%q) reported a run of %d, want none (it takes the TRIMMED line)", not, n)
		}
	}
}
