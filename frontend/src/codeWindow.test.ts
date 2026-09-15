import { describe, expect, it } from "vitest";
import { OVERSCAN, beyondFile, centerOffset, windowBounds } from "./codeWindow";

describe("windowBounds", () => {
  it("mounts the viewport plus overscan on each side, clamped to the file", () => {
    expect(windowBounds(0, 190, 1000, 19)).toEqual({ first: 0, last: 10 + OVERSCAN });
    expect(windowBounds(19 * 100, 190, 1000, 19)).toEqual({
      first: 100 - OVERSCAN,
      last: 110 + OVERSCAN,
    });
    expect(windowBounds(19 * 995, 190, 1000, 19)).toEqual({ first: 995 - OVERSCAN, last: 1000 });
  });
  it("is empty for an empty file and safe on a zero row height", () => {
    expect(windowBounds(0, 600, 0, 19)).toEqual({ first: 0, last: 0 });
    expect(windowBounds(0, 600, 10, 0)).toEqual({ first: 0, last: 0 });
  });
  it("never yields last < first when scrolled past the end", () => {
    const w = windowBounds(19 * 5000, 190, 10, 19);
    expect(w.last).toBeGreaterThanOrEqual(w.first);
  });
});

describe("centerOffset", () => {
  it("puts the line mid-viewport and clamps at the top", () => {
    expect(centerOffset(1, 600, 19)).toBe(0);
    expect(centerOffset(10, 600, 19)).toBe(0); // 171 - 300 < 0
    expect(centerOffset(100, 600, 19)).toBe(99 * 19 - 300);
  });
});

describe("beyondFile", () => {
  it("claims 'beyond' only for a whole file whose last line precedes the citation", () => {
    expect(beyondFile(50, 40, false)).toBe(true);
    expect(beyondFile(40, 40, false)).toBe(false);
    expect(beyondFile(50, 40, true)).toBe(false); // the cut hides the answer
    expect(beyondFile(1, 0, false)).toBe(false); // nothing shown, nothing claimed
  });
});
