import { describe, it, expect } from "vitest";
import { CITATION } from "./citations";

// Mirrors the intent of internal/report/citation_test.go — the two patterns
// must agree, or a citation clickable in one place is dead in the other.
//
// Exercised the way production consumes it: Markdown.tsx's linkifier does
// text.matchAll(CITATION) and reads m[1]/m[2]/m[0]. The helper below is this
// file's shorthand for that, not a shipped API — an exported wrapper here would
// have no consumer outside this file, so the module exports only CITATION.
const matches = (text: string) =>
  [...text.matchAll(CITATION)].map((m) => ({
    file: m[1],
    line: m[2],
    text: m[0],
  }));

describe("CITATION", () => {
  it("matches file:line and reports a range's start line", () => {
    const got = matches("see internal/api/api.go:20 and x.go:33-42 too");
    expect(got.map((c) => `${c.file}:${c.line}`)).toEqual([
      "internal/api/api.go:20",
      "x.go:33",
    ]);
  });

  it("keeps a leading-dot path (dot-directories)", () => {
    const got = matches("config at .github/workflows/ci.yml:12");
    expect(got).toHaveLength(1);
    expect(got[0].file).toBe(".github/workflows/ci.yml");
    expect(got[0].line).toBe("12");
  });

  it("ignores times and version numbers (no file extension)", () => {
    expect(matches("met at 3:42, upgraded to go 1.19, ratio 1:2")).toHaveLength(0);
  });

  it("finds multiple citations across a line", () => {
    expect(matches("a.go:1 then b/c.ts:99")).toHaveLength(2);
  });

  // Extensionless well-known files, bare or under directories; the range's
  // start line is what group 2 reports, as for every other shape.
  it("matches extensionless well-known file names", () => {
    const got = matches("Makefile:12, docker/Dockerfile:3, .github/CODEOWNERS:1, build/GNUmakefile:7-9");
    expect(got.map((c) => `${c.file}:${c.line}`)).toEqual([
      "Makefile:12",
      "docker/Dockerfile:3",
      ".github/CODEOWNERS:1",
      "build/GNUmakefile:7",
    ]);
    expect(got[3].text).toBe("build/GNUmakefile:7-9");
  });

  // The word boundary before the name: a name that merely ENDS in Makefile is
  // not a citation of it, and the name alone needs a line number like every
  // other path.
  it("does not match a suffix, a bare name, or a ratio", () => {
    for (const text of ["myMakefile:3", "Makefile", "a 3:2 ratio", "at 10:30"])
      expect(matches(text), text).toHaveLength(0);
  });
});
