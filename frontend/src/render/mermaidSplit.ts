// Split a markdown body into prose and ```mermaid diagram segments — the ONE
// splitter for both renderers (Markdown.tsx in-app, exportHtml.ts for the
// handbook/static exports), so the two can't drift on which blocks are
// diagrams.
//
// A pure line scanner, not a regex split, for the same reasons the Go parser's
// scanMarkers is (internal/module/render.go):
//
//   - LINE-ANCHORED: a "```mermaid" mentioned mid-prose is text, not a fence.
//   - OUTER-FENCE-AWARE: a report QUOTING a mermaid example inside a longer
//     ````/~~~ fence keeps the quote as prose — a bare regex split would
//     extract it as a live diagram and hand the enclosing fence's two halves
//     to marked as broken fragments. Reports about diagram tooling (clew
//     analyzing itself) are the canonical trigger.
//   - An UNTERMINATED ```mermaid stays prose — marked then shows an open code
//     block, which is the honest rendering of an unclosed fence.
//
// Known, accepted cost of splitting at all:
// each prose segment is parsed by marked IN ISOLATION, so markdown context
// does not survive across a diagram — a numbered list resumes at 1., a
// blockquote breaks. Inherent to avoiding marked's renderer API, whose shape
// churns across majors; agents essentially never emit that structure.
export type MdSegment = { kind: "prose" | "mermaid"; text: string };

// A fence line, per CommonMark as marked implements it: up to THREE spaces
// of indent (four or more is an indented CODE BLOCK — the other common way to
// quote a fenced example, which must stay prose), then 3+ backticks or tildes
// and the info string. Closers are the same char, at least as long, no info.
const fenceRe = /^ {0,3}(`{3,}|~{3,})(.*)$/;

// asFence classifies one RAW line (indentation matters, so no pre-trim).
// Backtick fences additionally forbid backticks in the info string:
// "```inline``` is how you quote code" is a PARAGRAPH with an inline code
// span to marked, and treating it as a fence opener would silently swallow
// every later real diagram into prose. Tilde fences legitimately allow backticks in
// their info, so only backtick fences get the guard.
const asFence = (line: string): { marker: string; info: string } | null => {
  const m = fenceRe.exec(line);
  if (!m) return null;
  if (m[1][0] === "`" && m[2].includes("`")) return null;
  return { marker: m[1], info: m[2].trim() };
};

export function splitMermaid(source: string): MdSegment[] {
  const lines = source.split("\n");
  const out: MdSegment[] = [];
  let prose: string[] = [];
  const flushProse = () => {
    if (prose.length) {
      out.push({ kind: "prose", text: prose.join("\n") });
      prose = [];
    }
  };
  let inFence: { char: string; len: number } | null = null;
  let i = 0;
  while (i < lines.length) {
    const f = asFence(lines[i]);
    if (inFence) {
      // Inside a generic fence everything is content — including a quoted
      // ```mermaid opener. Only the matching closer ends it.
      prose.push(lines[i]);
      if (
        f &&
        f.marker[0] === inFence.char &&
        f.marker.length >= inFence.len &&
        f.info === ""
      ) {
        inFence = null;
      }
      i++;
      continue;
    }
    // Exactly three backticks with the "mermaid" info string opens a diagram;
    // a longer fence (````mermaid) is a QUOTING fence around an example.
    if (f && f.marker === "```" && f.info === "mermaid") {
      let j = i + 1;
      for (; j < lines.length; j++) {
        const fc = asFence(lines[j]);
        if (fc && fc.marker[0] === "`" && fc.marker.length >= 3 && fc.info === "") {
          break;
        }
      }
      if (j < lines.length) {
        flushProse();
        out.push({ kind: "mermaid", text: lines.slice(i + 1, j).join("\n") });
        i = j + 1;
        continue;
      }
      // Unterminated — prose (see the header note: an open code block is the
      // honest rendering).
    }
    if (f) inFence = { char: f.marker[0], len: f.marker.length };
    prose.push(lines[i]);
    i++;
  }
  flushProse();
  return out;
}
