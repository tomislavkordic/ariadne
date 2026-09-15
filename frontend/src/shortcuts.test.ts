import { describe, expect, it } from "vitest";
import { SHORTCUTS, SHORTCUT_GROUPS } from "./components/shortcuts";

// SHORTCUTS is pure data the Help tab renders and two keyboard handlers
// implement (the shell's and the find bar's — see invariant 20). What a test
// can pin is the data's own consistency: every entry sits in a group the tab
// renders (an entry in an unknown group would vanish from Help without a
// trace), and no two entries claim one key combination (the second would be
// a lie about what the key does).
describe("SHORTCUTS", () => {
  it("places every shortcut in a rendered group", () => {
    for (const s of SHORTCUTS) expect(SHORTCUT_GROUPS, s.label).toContain(s.group);
    for (const g of SHORTCUT_GROUPS) expect(SHORTCUTS.some((s) => s.group === g), g).toBe(true);
  });

  it("claims each key combination once", () => {
    const combos = SHORTCUTS.map((s) => s.keys.join("+"));
    expect(new Set(combos).size).toBe(combos.length);
  });

  it("names the three promises the Help guide must keep", () => {
    // The guide's rule (invariant 20) is about the GUIDE tab; the shortcuts
    // list must at least still offer the palette, find and Escape.
    const labels = SHORTCUTS.map((s) => s.label.toLowerCase());
    expect(labels.some((l) => l.includes("palette"))).toBe(true);
    expect(labels.some((l) => l.includes("find"))).toBe(true);
    expect(SHORTCUTS.some((s) => s.keys.includes("Esc"))).toBe(true);
  });
});
