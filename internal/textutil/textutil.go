// Package textutil holds the small string helpers shared across layers. It
// exists so that truncation — which is applied to agent output, git output, and
// subprocess stderr, all of which routinely contain multibyte characters — is
// implemented correctly in exactly one place rather than re-derived per caller.
package textutil

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"
)

// Clip trims s and shortens it to at most n bytes of the ORIGINAL, appending an
// ellipsis (three bytes, one rune) when it had to cut — so a cut result is up
// to n+3 bytes long; size a label budget accordingly. The cut backs off to a
// UTF-8 boundary, so it can never leave a
// partial rune: a naive s[:n] splits multibyte characters (em dashes and curly
// quotes in agent prose, accented characters in file paths) and renders as a
// stray U+FFFD in the activity feed and error toasts.
func Clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		// A caller computing a budget can arrive here with nothing left to
		// spend; "everything was cut" is the honest answer, and s[:n] with a
		// negative n would panic.
		if s == "" {
			return ""
		}
		return "…"
	}
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// CapWriter is an io.Writer that retains at most Max bytes and counts the rest.
// It exists for subprocess output: the agent adapter, the PDF renderer, and every
// git invocation attach a buffer to a child they do not control, and a plain
// bytes.Buffer grows without limit for as long as that child keeps talking.
//
// Use it for BOTH streams of a child process, and note the asymmetry in how the
// result is read back. Stderr is diagnostic, so String() is right: it appends a
// dropped-byte note, which belongs in an error message. Stdout is data the caller
// parses, so Head()/Dropped() are right: a note spliced into the middle of a diff
// or a file list would corrupt it, and the caller decides whether the shortfall
// is fatal (a truncated `ls-tree` would make ResolveUnique's uniqueness check a
// lie) or expected and worth labelling (a diff feed already tells the reader it
// was cut).
//
// It keeps the HEAD of the stream, which is where a failing process puts the
// error worth reading and where the most recent commits of a git log live; later
// output is counted, not stored. Write never fails and always reports a full
// write, so capping our own buffer can never hand the child an I/O error or a
// short write — the child runs to completion and exits normally, rather than
// dying on EPIPE the way a reader that simply stopped reading would cause.
//
// Safe for concurrent use, which is REQUIRED, not a nicety: os/exec attaches a
// non-*os.File Stderr by spawning an internal io.Copy goroutine that only
// cmd.Wait() joins, so a caller that reads the capture before Wait returns races
// that goroutine. pdf.go does exactly that on its timeout path — it reports the
// browser's stderr while the browser is still running and still writing — so the
// lock lives here rather than at one call site, covering every present and future
// reader. Contention is irrelevant: stderr writes are rare and small.
type CapWriter struct {
	Max int // retained bytes; <= 0 keeps nothing but still counts

	mu      sync.Mutex
	buf     []byte
	dropped int
}

func (w *CapWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room := w.Max - len(w.buf); room > 0 {
		n := min(room, len(p))
		w.buf = append(w.buf, p[:n]...)
		w.dropped += len(p) - n
	} else {
		w.dropped += len(p)
	}
	return len(p), nil
}

// String returns the retained output, with a note when anything was dropped so a
// truncated capture is never mistaken for the whole of it. Safe to call while the
// child is still writing (see the type comment). For stdout that a caller parses,
// use Head with Dropped instead — this note would corrupt the data.
func (w *CapWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dropped == 0 {
		return string(w.buf)
	}
	return fmt.Sprintf("%s\n… +%d more bytes", w.buf, w.dropped)
}

// Head returns the retained bytes verbatim — no truncation note. For captured
// stdout, where the caller parses the result and reports any shortfall in its own
// terms; pair it with Dropped to find out whether anything was cut.
func (w *CapWriter) Head() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

// Dropped is how many bytes were discarded past Max — 0 when the whole stream fit.
func (w *CapWriter) Dropped() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dropped
}

// CutClean truncates b to at most maxBytes: the cut is taken at the last newline
// within the window, dropping the partial final line, EXCEPT when that newline
// is the window's first byte — a window holding one line-break and the start
// of a line keeps the partial line rather than returning nothing, since the
// caller labels the result as cut either way and an empty cut would present a
// body that exists as one that does not. A window with no newline at all is
// the same case: cut at the byte cap with any trailing partial UTF-8 rune
// trimmed (so no stray U+FFFD). Returns b unchanged (and false) when it fits
// or maxBytes is not positive.
//
// Lives here with Clip so the codebase has ONE line-boundary truncation. Clip is
// for a short single-line label (it appends an ellipsis); CutClean is for a
// document body, where an ellipsis would corrupt the content and the cut has to
// respect line structure — a markdown fence or a diff hunk cut mid-line renders
// broken.
func CutClean(b []byte, maxBytes int) ([]byte, bool) {
	if maxBytes <= 0 || len(b) <= maxBytes {
		return b, false
	}
	cut := b[:maxBytes]
	if i := bytes.LastIndexByte(cut, '\n'); i > 0 {
		return cut[:i], true // cut on a line boundary — no partial final line
	}
	// One giant line with no newline in the window (or a newline only as its
	// first byte, where cutting there would keep nothing): drop a trailing
	// partial UTF-8 rune so the last glyph isn't a stray U+FFFD.
	for len(cut) > 0 {
		if r, size := utf8.DecodeLastRune(cut); r == utf8.RuneError && size <= 1 {
			cut = cut[:len(cut)-1]
			continue
		}
		break
	}
	return cut, true
}
