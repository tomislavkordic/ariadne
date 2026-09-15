package report

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"clew/internal/textutil"
)

// Citation is a file:line reference parsed from a report body, e.g.
// decode.go:143 or internal/api/api.go:20-42. End == Line for a single
// line (not a range).
type Citation struct {
	File string `json:"file"`
	Line int    `json:"line"`
	End  int    `json:"end"`
}

// CitationContext is a Citation plus the report's prose line it appears on
// (whitespace-collapsed, length-capped) — enough for a reverse index to
// preview what a report says about a file without opening it.
type CitationContext struct {
	Citation
	Snippet string `json:"snippet"`
}

// snippetMax caps a preview snippet in runes, keeping the reverse-index UI
// tidy when a citation sits inside a long markdown paragraph.
const snippetMax = 220

// snippetScanBytes bounds the INPUT a snippet is built from — how far past
// the prose line's start lineSnippet reads — as snippetMax bounds its output.
// A report body is agent output, and one "line" of it may be the whole body:
// collapsing the entire line for every citation on it is quadratic in the
// body, so the scan stops here and the snippet ends in an ellipsis. Generous
// against snippetMax (220 runes fit in 880 bytes) so an ordinary paragraph is
// never cut by the input bound.
const snippetScanBytes = 8 << 10

// citationRe mirrors the frontend regex in frontend/src/render/citations.ts
// so extraction here matches what the UI linkifies: a repo-relative path, a
// colon, a start line, and an optional -end range (group 3, which the
// frontend match consumes but doesn't capture). The path is either a file
// with a 1–10 char extension, or one of the well-known extension-less build
// files (Makefile, Dockerfile, CODEOWNERS, …) under any directory prefix. The
// extension-or-known-name requirement keeps it from matching clock times
// (3:42), version numbers (1.19) or ratios (3:2). The path may begin with a
// single dot so dot-directories resolve (.github/workflows/ci.yml:12); the
// first char is otherwise a word char (not / or -). We can't lead with \b — a
// word boundary can't sit before a dot preceded by whitespace, which would
// drop the leading dot of .github paths; the known-name branch carries its
// own \b so myMakefile:3 is not a citation.
var citationRe = regexp.MustCompile(`((?:\.?[\w][\w.\-/]*\.[a-zA-Z][a-zA-Z0-9]{0,9})|(?:(?:[\w.\-]+/)*\b(?:Makefile|GNUmakefile|Dockerfile|Containerfile|Justfile|justfile|Procfile|Gemfile|Rakefile|Vagrantfile|Jenkinsfile|CODEOWNERS))):(\d+)(?:-(\d+))?\b`)

// stripFences drops every fenced line (```/~~~ blocks, the ```mermaid diagrams
// the renderer splits out included). Inline `code` spans are left intact —
// those are linkified. Unfenced lines keep their own newlines, so snippets
// still see one prose line at a time.
func stripFences(body string) string {
	var b strings.Builder
	b.Grow(len(body))
	var f textutil.FenceState
	rest := body
	for rest != "" {
		line := rest
		if j := strings.IndexByte(rest, '\n'); j >= 0 {
			line, rest = rest[:j+1], rest[j+1:]
		} else {
			rest = ""
		}
		if !f.Step(line) {
			b.WriteString(line)
		}
	}
	return b.String()
}

// citationAt decodes one citationRe match. Groups: [full, file(1),
// startline(2), endline(3)]; group 3 is -1/-1 when the -end range is absent.
func citationAt(stripped string, loc []int) Citation {
	file := stripped[loc[2]:loc[3]]
	line, _ := strconv.Atoi(stripped[loc[4]:loc[5]])
	end := line
	if loc[6] >= 0 {
		if e, err := strconv.Atoi(stripped[loc[6]:loc[7]]); err == nil {
			end = e
		}
	}
	return Citation{File: file, Line: line, End: end}
}

// lineSnippet collapses the prose line s[ls:le] to single spaces and caps it
// at snippetMax runes — reading at most snippetScanBytes of it, so a line the
// size of the body costs the same as a paragraph. A cut on either bound ends
// in an ellipsis.
func lineSnippet(s string, ls, le int) string {
	end, capped := le, false
	if le-ls > snippetScanBytes {
		end, capped = ls+snippetScanBytes, true
	}
	var b strings.Builder
	runes, pendingSpace := 0, false
	for i := ls; i < end; {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace && runes > 0 {
			if runes == snippetMax {
				return b.String() + "…"
			}
			b.WriteByte(' ')
			runes++
		}
		pendingSpace = false
		if runes == snippetMax {
			return strings.TrimSpace(b.String()) + "…"
		}
		b.WriteRune(r)
		runes++
	}
	if capped {
		return strings.TrimSpace(b.String()) + "…"
	}
	return b.String()
}

// ExtractCitationsWithContext is ExtractCitations plus, for each citation, the
// enclosing prose line as a preview snippet. Fences are stripped first (exactly
// as ExtractCitations), so snippets come from the prose the user sees
// linkified, never from inside code blocks. The snippet is built ONCE per
// prose line (keyed on the line's start) and shared by every citation on it.
func ExtractCitationsWithContext(body string) []CitationContext {
	stripped := stripFences(body)
	locs := citationRe.FindAllStringSubmatchIndex(stripped, -1)
	out := make([]CitationContext, 0, len(locs))
	snippets := map[int]string{}
	for _, loc := range locs {
		// The prose line the citation sits on: back to the previous newline
		// (LastIndexByte returns -1 → start 0), forward to the next.
		ls := strings.LastIndexByte(stripped[:loc[0]], '\n') + 1
		snippet, ok := snippets[ls]
		if !ok {
			le := len(stripped)
			if rel := strings.IndexByte(stripped[ls:], '\n'); rel >= 0 {
				le = ls + rel
			}
			snippet = lineSnippet(stripped, ls, le)
			snippets[ls] = snippet
		}
		out = append(out, CitationContext{Citation: citationAt(stripped, loc), Snippet: snippet})
	}
	return out
}

// ExtractCitations pulls every file:line citation out of a report body,
// preserving order and duplicates (callers dedupe as needed). No snippet is
// built — the callers of this form never read one.
func ExtractCitations(body string) []Citation {
	stripped := stripFences(body)
	locs := citationRe.FindAllStringSubmatchIndex(stripped, -1)
	out := make([]Citation, 0, len(locs))
	for _, loc := range locs {
		out = append(out, citationAt(stripped, loc))
	}
	return out
}
