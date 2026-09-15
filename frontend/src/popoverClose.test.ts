import { describe, expect, it } from "vitest";
import { isEscapePress, isOutsidePress } from "./popoverClose";

// A fake press target: `closest` answers with a truthy value for the
// selectors the element sits inside.
const inside = (...wraps: string[]) => ({
  closest: (sel: string) => (wraps.includes(sel) ? {} : null),
});

describe("isOutsidePress", () => {
  it("is inside when the target sits under the wrapper", () => {
    expect(isOutsidePress(inside(".mod-menu-wrap"), ".mod-menu-wrap")).toBe(false);
  });
  it("is outside for a press under another wrapper or none", () => {
    expect(isOutsidePress(inside(".cat-menu-wrap"), ".mod-menu-wrap")).toBe(true);
    expect(isOutsidePress(inside(), ".report-menu-wrap")).toBe(true);
  });
  it("treats a target without closest (a text node) and a null target as outside", () => {
    expect(isOutsidePress({}, ".toc-wrap")).toBe(true);
    expect(isOutsidePress(null, ".toc-wrap")).toBe(true);
  });
});

describe("isEscapePress", () => {
  it("is Escape outside an IME composition", () => {
    expect(isEscapePress({ key: "Escape", isComposing: false })).toBe(true);
  });
  it("ignores other keys and a composing Escape", () => {
    expect(isEscapePress({ key: "Enter", isComposing: false })).toBe(false);
    expect(isEscapePress({ key: "Escape", isComposing: true })).toBe(false);
  });
});
