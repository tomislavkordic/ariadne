import { describe, expect, it } from "vitest";
import { splitMermaid } from "./mermaidSplit";

// Reconstructing every line proves nothing was dropped at segment boundaries;
// diagram fences themselves are the only lines allowed to disappear.
const allText = (segs: ReturnType<typeof splitMermaid>) =>
  segs.map((s) => s.text).join("\n");

describe("splitMermaid", () => {
  it("splits a plain body into prose / diagram / prose", () => {
    const segs = splitMermaid(
      "before\n```mermaid\ngraph TD; A-->B\n```\nafter",
    );
    expect(segs.map((s) => s.kind)).toEqual(["prose", "mermaid", "prose"]);
    expect(segs[1].text).toBe("graph TD; A-->B");
    expect(segs[0].text).toBe("before");
    expect(segs[2].text).toBe("after");
  });

  // A report QUOTING a mermaid example inside a longer fence: a bare regex
  // split would extract the quote as a live diagram and hand the outer fence's
  // halves to marked as broken fragments.
  it("keeps a mermaid example quoted inside an outer fence as prose", () => {
    const src = [
      "To embed a diagram, write:",
      "````",
      "```mermaid",
      "graph TD; A-->B",
      "```",
      "````",
      "and it renders inline.",
    ].join("\n");
    const segs = splitMermaid(src);
    expect(segs).toEqual([{ kind: "prose", text: src }]);
  });

  it("keeps a mermaid example inside a tilde fence as prose", () => {
    const src = "~~~\n```mermaid\nx\n```\n~~~";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  // Line-anchored: an unanchored regex would match a mid-prose mention
  // followed by a newline anywhere in the text.
  it("ignores a mid-line mention of the fence", () => {
    const src = "write ```mermaid\ngraph TD\n``` to embed";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  // A four-backtick ````mermaid opener is a QUOTING fence, not a diagram.
  it("treats a longer mermaid-tagged fence as a plain fence", () => {
    const src = "````mermaid\ngraph TD\n````";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  it("leaves an unterminated mermaid fence as prose (an open code block)", () => {
    const src = "text\n```mermaid\ngraph TD; A-->B";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  it("handles adjacent diagrams and an indented opener", () => {
    const segs = splitMermaid(
      "```mermaid\nA\n```\n  ```mermaid\nB\n```",
    );
    expect(segs.map((s) => s.kind)).toEqual(["mermaid", "mermaid"]);
    expect(segs.map((s) => s.text)).toEqual(["A", "B"]);
  });

  it("does not treat an info-string mismatch as a diagram", () => {
    const src = "```mermaidjs\ngraph TD\n```";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  // CommonMark: a backtick fence's info string may not contain a backtick —
  // a line-start inline-code span ("```inline``` quotes code") is a paragraph.
  // Treating it as an opener would set inFence and swallow every LATER real
  // diagram into prose.
  it("does not open a fence on a line-start inline code span", () => {
    const segs = splitMermaid(
      "```inline``` is how you quote code\n```mermaid\ngraph TD\n```",
    );
    expect(segs.map((s) => s.kind)).toEqual(["prose", "mermaid"]);
    expect(segs[1].text).toBe("graph TD");
  });

  // Tilde fences legitimately allow backticks in their info string.
  it("still honors a tilde fence whose info contains a backtick", () => {
    const src = "~~~a`b\n```mermaid\nx\n```\n~~~";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  // CommonMark: four or more spaces of indent is an indented CODE BLOCK — the
  // other common way to quote a fenced example. It must stay prose, not run.
  it("keeps a 4-space-indented quoted example as prose", () => {
    const src = "quoted:\n\n    ```mermaid\n    graph TD\n    ```";
    expect(splitMermaid(src)).toEqual([{ kind: "prose", text: src }]);
  });

  it("does not close a live diagram on an over-indented fence line", () => {
    const segs = splitMermaid("```mermaid\nA\n    ```\nB\n```");
    expect(segs.map((s) => s.kind)).toEqual(["mermaid"]);
    expect(segs[0].text).toBe("A\n    ```\nB");
  });

  it("drops no content lines across any input", () => {
    const src = [
      "p1",
      "```go",
      "code // not a diagram",
      "```",
      "```mermaid",
      "graph TD",
      "```",
      "p2",
      "",
    ].join("\n");
    const segs = splitMermaid(src);
    // Every non-fence line survives in some segment.
    for (const line of ["p1", "code // not a diagram", "graph TD", "p2"]) {
      expect(allText(segs)).toContain(line);
    }
    // The go fence stays prose; the mermaid block is extracted.
    expect(segs.filter((s) => s.kind === "mermaid")).toHaveLength(1);
  });
});
