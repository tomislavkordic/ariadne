import { describe, it, expect } from "vitest";
import { FORBID_TAGS, FORBID_ATTR, MERMAID_FORBID_ATTR, MERMAID_FORBID_TAGS, SANITIZE_OPTS } from "./sanitize";
import { RESERVED_ATTRS } from "../reservedMarkup";

// These pin the DENY-LIST, not the sanitizer's behavior, and that is deliberate:
// vitest runs in the node environment with no jsdom (see prefs.test.ts), and
// DOMPurify with no DOM sets isSupported = false and returns its input
// unchanged — so a "does it strip a form?" test here would pass while proving
// the opposite of what it claims. Adding jsdom to test one function is a
// dependency decision this repo's near-zero bias hasn't paid for, so the
// behavior is verified by hand in a packaged build (the CSP is build-only
// anyway) and what is pinned here is the list itself, which is the part that
// regresses silently: an entry deleted during a refactor re-opens a navigation
// path that no test and no dev run would notice.
describe("sanitize config", () => {
  // Each of these is in DOMPurify 3.4.14's DEFAULT allowlist (src/tags.ts,
  // src/attrs.ts), so dropping the explicit denial silently restores it.
  it("denies the tags that can navigate or overlay", () => {
    // form/area are navigation the a[href] click guard cannot see; style is a
    // document-scoped overlay over real app controls.
    for (const tag of ["form", "area", "map", "style"])
      expect(FORBID_TAGS).toContain(tag);
  });

  it("denies the attributes that aim a submission or position an overlay", () => {
    for (const attr of ["action", "method", "enctype", "usemap", "style"])
      expect(FORBID_ATTR).toContain(attr);
  });

  it("denies the SVG-anchor href the click guard's a[href] selector cannot see", () => {
    // DOMPurify's default profile keeps SVG <a> and xlink:href; an inline SVG
    // in a report could otherwise wrap a clickable region that navigates the
    // bridge-holding webview past both defense layers.
    expect(FORBID_ATTR).toContain("xlink:href");
  });

  // The top-layer / label-activation attributes DOMPurify 3.4.14 allows by
  // default: a popover floats over the app's chrome with no `style`, and
  // `for`/`commandfor`/`popovertarget` let report text drive real app controls.
  it("denies the top-layer and label-activation attributes", () => {
    for (const a of ["popover", "popovertarget", "popovertargetaction", "command", "commandfor", "for"])
      expect(FORBID_ATTR).toContain(a);
  });

  // Agent-authored id/name must not clobber document.* (an <img name="hasFocus">
  // made every run:done handler throw); mermaid labels get the prose deny list
  // plus `a`, the one element that can navigate from inside a diagram.
  it("prefixes named props and forbids anchors in diagram labels", () => {
    expect(SANITIZE_OPTS.SANITIZE_NAMED_PROPS).toBe(true);
    expect(MERMAID_FORBID_TAGS).toContain("a");
    for (const t of FORBID_TAGS) expect(MERMAID_FORBID_TAGS).toContain(t);
    // Exactly the prose list plus `a` — nothing else is denied to a label
    // that prose may carry, and nothing prose is denied is allowed there.
    expect(MERMAID_FORBID_TAGS).toEqual([...FORBID_TAGS, "a"]);
  });

  // A mermaid label is sanitized by mermaid, not by sanitizeHtml, and its SVG
  // lands in the document AFTER stripReservedMarkup ran over the prose — so a
  // label's deny list must itself carry the reserved data-* names the baked
  // citation is read from (data-file/data-line), or a flowchart label could
  // plant a `.cite` the delegated click handler opens.
  it("denies the reserved data-* attributes to diagram labels", () => {
    for (const a of RESERVED_ATTRS) expect(MERMAID_FORBID_ATTR).toContain(a);
    for (const a of FORBID_ATTR) expect(MERMAID_FORBID_ATTR).toContain(a);
    // `class` stays: mermaid's own label markup and its icon syntax carry
    // classes, so the reserved CLASS names are stripped after render instead.
    expect(MERMAID_FORBID_ATTR).not.toContain("class");
  });

  // The affordances the app itself bakes into report HTML before sanitizing.
  // Denying `button` would strip every file:line citation and every diagram
  // expand control in the app — a visible break, but one worth pinning because
  // "tighten the deny-list" is the obvious wrong instinct when reading this file.
  it("keeps the tags the app's own report markup depends on", () => {
    expect(FORBID_TAGS).not.toContain("button"); // .cite / .mermaid-expand
    expect(FORBID_TAGS).not.toContain("input"); // GFM task-list checkboxes
  });
});
