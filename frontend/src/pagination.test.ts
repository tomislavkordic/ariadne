import { describe, expect, it } from "vitest";
import { clampPage, pageCount, pageLabel, pageSlice } from "./pagination";

describe("pagination", () => {
  it("counts pages, never fewer than one", () => {
    expect(pageCount(0, 25)).toBe(1);
    expect(pageCount(25, 25)).toBe(1);
    expect(pageCount(26, 25)).toBe(2);
    expect(pageCount(10, 0)).toBe(1);
  });

  it("clamps a page into the range the current data allows", () => {
    expect(clampPage(0, 0, 25)).toBe(0);
    expect(clampPage(5, 30, 25)).toBe(1); // data shrank under an open page
    expect(clampPage(-3, 30, 25)).toBe(0);
    expect(clampPage(NaN, 30, 25)).toBe(0);
    expect(clampPage(1.7, 100, 25)).toBe(1);
  });

  it("slices one page and labels it 1-based", () => {
    const items = Array.from({ length: 53 }, (_, i) => i);
    expect(pageSlice(items, 0, 25)).toEqual(items.slice(0, 25));
    expect(pageSlice(items, 2, 25)).toEqual([50, 51, 52]);
    expect(pageSlice(items, 9, 25)).toEqual([50, 51, 52]); // clamped to the last page
    expect(pageSlice(items, 0, 0)).toEqual(items); // no size = everything
    expect(pageLabel(0, 53, 25)).toBe("1–25 of 53");
    expect(pageLabel(2, 53, 25)).toBe("51–53 of 53");
    expect(pageLabel(0, 0, 25)).toBe("0 of 0");
  });
});
