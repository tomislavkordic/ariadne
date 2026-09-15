import { describe, expect, it } from "vitest";
import {
  ESCAPE_POPOVERS,
  RESERVED_ATTRS,
  RESERVED_CLASSES,
  RESERVED_SELECTOR,
  SHELL_SENTINELS,
  mayCarryReservedMarkup,
  sentinelSelector,
} from "./reservedMarkup";

describe("reservedMarkup", () => {
  it("probes for reserved attributes case-insensitively", () => {
    // The HTML parser folds attribute names to lowercase, so every casing
    // below is the reserved attribute once parsed and must reach the strip.
    for (const html of [
      '<div class="overlay"></div>',
      '<div CLASS="overlay"></div>',
      '<div Class="overlay"></div>',
      '<button DATA-FILE="x.go" DATA-LINE="1">y.go:1</button>',
      '<span Data-Idx="0"></span>',
      '<p>text <b Class=cite>x</b></p>',
    ])
      expect(mayCarryReservedMarkup(html), html).toBe(true);
  });
  it("skips the parse only for HTML that names neither attribute", () => {
    for (const html of ["<p>plain prose</p>", "<h2>Data flow</h2><p>a data model</p>", ""])
      expect(mayCarryReservedMarkup(html), html).toBe(false);
    // Over-approximation is the safe direction: prose that merely contains the
    // words costs a parse, never a missed strip.
    expect(mayCarryReservedMarkup("<p>the Class hierarchy</p>")).toBe(true);
    expect(mayCarryReservedMarkup('<pre><code class="language-go">x</code></pre>')).toBe(true);
  });
  it("reserves every shell sentinel class the shell queries", () => {
    for (const c of SHELL_SENTINELS) expect(RESERVED_CLASSES.has(c)).toBe(true);
    // Two halves pin the set. The TYPE pins the call sites: `shellHas` takes a
    // `ShellSentinelSelector` and `shellHasAny` a `ShellSentinel`, so a shell
    // query for a class outside SHELL_SENTINELS does not compile. This loop
    // pins the LIST's contents: the four sentinels named here must stay in it,
    // so an emptied or renamed list cannot pass the loop above (which is
    // vacuous over an empty list) while agent prose paints an .overlay.
    for (const c of ["overlay", "select-pop", "find-bar", "report-menu"])
      expect(SHELL_SENTINELS, c).toContain(c);
  });
  it("reserves the baked citation and diagram vocabulary", () => {
    for (const c of ["cite", "mermaid", "mermaid-expand", "table-wrap"]) expect(RESERVED_CLASSES.has(c)).toBe(true);
    for (const a of ["data-file", "data-line"]) expect(RESERVED_ATTRS).toContain(a);
  });
  it("visits every element with a class or a reserved attribute", () => {
    // The selector the DOM walk (stripReservedFromTree) runs — a reserved
    // attribute missing here would survive on an element with no class.
    expect(RESERVED_SELECTOR).toContain("[class]");
    for (const a of RESERVED_ATTRS) expect(RESERVED_SELECTOR).toContain(`[${a}]`);
  });
  it("gives both Escape handlers one popover list", () => {
    // The shell's Escape (closes the report) and the find bar's (hides the
    // bar) stand down on ESCAPE_POPOVERS (shellHasAny); every popover that
    // closes itself on Escape must be in it, the project picker and Select
    // included, or one keypress closes the popover AND the report / the find
    // state.
    for (const c of ["mod-menu", "picker-pop", "select-pop", "report-menu", "toc-menu", "history-menu"])
      expect(ESCAPE_POPOVERS, c).toContain(c);
    const selector = sentinelSelector(ESCAPE_POPOVERS);
    for (const c of ESCAPE_POPOVERS) {
      expect(selector).toContain(`.${c}`);
      expect(SHELL_SENTINELS, c).toContain(c);
      expect(RESERVED_CLASSES.has(c)).toBe(true);
    }
    // The find bar is not a popover: it is the surface the find handler owns,
    // and the shell alone stands down on it.
    expect(ESCAPE_POPOVERS as readonly string[]).not.toContain("find-bar");
    expect(ESCAPE_POPOVERS as readonly string[]).not.toContain("overlay");
  });
  it("leaves marked's own classes alone", () => {
    for (const c of ["language-go", "task-list-item", "task-list-item-checkbox"]) expect(RESERVED_CLASSES.has(c)).toBe(false);
  });
});
