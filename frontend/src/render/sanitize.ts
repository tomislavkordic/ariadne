import DOMPurify from "dompurify";
import { RESERVED_ATTRS } from "../reservedMarkup";

// OUR OWN DOMPurify instance, never the shared default one. mermaid imports the
// same `dompurify` package (one copy in node_modules) and registers hooks on
// the DEFAULT instance the first time it sanitizes a label: its
// afterSanitizeAttributes hook puts `target` BACK on every <a>. Had this
// boundary used that instance, FORBID_ATTR's "target" would silently stop
// holding after the first diagram rendered in a session — a dependency
// editing the app's one sanitize boundary at runtime. DOMPurify hooks are
// per-instance, so a fresh instance is immune. Created lazily, on the first
// sanitize: the unit tests import this module under node, where there is no
// window and vitest's interop hands the default export over as an object — so
// there, and only there, this falls back to the default instance (which in
// node passes text through, as it always did for exportHtml.test.ts).
let own: typeof DOMPurify | null = null;
const purifier = (): typeof DOMPurify => {
  if (!own)
    own =
      typeof DOMPurify === "function" && typeof window !== "undefined"
        ? DOMPurify(window)
        : DOMPurify;
  return own;
};

// The one sanitize boundary for agent-authored HTML — used by the in-app
// renderer (render/Markdown.tsx) and the handbook export (render/exportHtml.ts),
// which must not drift apart. Report and Q&A bodies are written by an agent
// reading whatever repository it was pointed at, and the webview that renders
// them holds the Wails Go bridge, so what survives this function IS the attack
// surface.
//
// DOMPurify's defaults strip scripts and event handlers — that is what stops
// code execution, and it is why this is a hardening layer rather than the
// primary defense. What the defaults do NOT strip is the list below (verified
// against dompurify 3.4.14's own src/tags.ts and src/attrs.ts: `form`, `area`,
// `map` and `style` are all in its default `html` allowlist, as are the
// `action`/`method`/`enctype`/`usemap`/`style` attributes). That leaves two ways
// for report content to ACT on the app rather than merely be read by it:
//
//   - NAVIGATION. The capture-phase guard in useLinkGuard.ts decides link clicks by
//     origin (see docs/invariants/10-webview-navigation.md), but it resolves its
//     target with closest("a[href]") — it cannot see a form submission, and it
//     does not match <area> in an image map. A top-level navigation here is not
//     merely "the SPA is gone with no back button": Wails registers its
//     `external` script-message handler on the shared WKUserContentController,
//     so a foreign document would load in front of the same Go bridge. Wails
//     v2.15's macOS webview implements no decidePolicyForNavigationAction, so
//     nothing on the host side vetoes the navigation either — this list and the
//     CSP's form-action (frontend/vite.config.ts) are the whole guard.
//   - OVERLAY. Denying `style` (and the popover attributes) stops a report
//     from POSITIONING an element over the app's controls with its own CSS —
//     but DOMPurify keeps `class`, and the shell's own stylesheet has
//     unscoped rules (`.overlay` is a fixed full-window backdrop), so the
//     class route is closed elsewhere: Markdown.tsx strips the reserved
//     classes (reservedMarkup.ts) from agent prose, every diagram render
//     site strips them from mermaid's SVG (stripReservedFromTree), and the
//     shell's DOM sentinel checks ignore matches inside .prose (shellDom.ts).
//
// Markdown never legitimately produces any of these, so denying them costs
// nothing. They are listed EXPLICITLY rather than left to DOMPurify's defaults
// so that a future release widening its allowlist cannot quietly re-open either
// path — the same reason moduleOrigin.ts pins its own vocabulary instead of
// trusting what arrives.
//
// Deliberately NOT denied, and both would break visibly if added:
//   - `button` — the file:line citation and diagram-expand affordances ARE
//     buttons, baked into the html string before sanitizing (Markdown.tsx), so
//     denying it would strip every citation in the app.
//   - `input` — GFM task lists render as checkboxes, and reports legitimately
//     use checklists (the `recipes` module is built around them).
// Neither can navigate alone: submission needs a form ancestor, and `form` is
// denied below. DOMPurify hoists the children of a removed element, so the
// button in `<form action=…><button>` survives with nothing to submit to.
export const FORBID_TAGS = [
  "form", // submits — the vector closest("a[href]") cannot see
  "area", // image-map link — also invisible to the click guard
  "map",
  "style", // document-scoped CSS: overlay over real app controls
  "select",
  "textarea",
];

export const FORBID_ATTR = [
  "action", // where a form submits
  "method",
  "enctype",
  "formaction", // submit-button overrides of the above
  "formmethod",
  "formtarget",
  "usemap", // wires an <img> to a <map>
  "target", // new-window navigation (kept by DOMPurify's default profile; and
  // restored by mermaid's hook on the DEFAULT instance — see `purify` above)
  "ping",
  "style", // inline overlay positioning
  // The top-layer and label-activation attributes DOMPurify 3.4.14 allows:
  // `popover` + `popovertarget` float a viewport-centred element over the
  // app's chrome with no `style` at all (the UA stylesheet positions it), and
  // `for`/`commandfor`/`popovertarget` let report text drive REAL app controls
  // by id (label activation, invoker commands).
  "popover",
  "popovertarget",
  "popovertargetaction",
  "command",
  "commandfor",
  "for",
  // The SVG anchor's href: DOMPurify's default profile keeps SVG <a> and
  // xlink:href, and an anchor carrying ONLY xlink:href has no `href`
  // attribute for the click guard's a[href] selector to see — an inline SVG
  // in a report could wrap a clickable region that navigates the
  // bridge-holding webview. The guard also matches a[*|href] as
  // defense-in-depth; this entry closes the vector at the boundary. Mermaid's
  // own SVG (which uses xlink:href internally) never passes through
  // sanitizeHtml, so diagrams are unaffected.
  "xlink:href",
];

// Sanitize agent-authored HTML for rendering. Callers must pass markup that is
// already fully assembled (citations linkified, mermaid escaped) — sanitizing
// LAST is what makes this the boundary.
export function sanitizeHtml(html: string): string {
  return purifier().sanitize(html, { FORBID_TAGS, FORBID_ATTR, ...SANITIZE_OPTS });
}

// Shared with mermaid's label sanitizer (render/mermaidInit.ts passes these as
// `dompurifyConfig`), so a diagram label is held to the same deny list as
// prose — plus `a`: the ONLY way a label can navigate, and mermaid's own link
// mechanism (`click`) is already disabled by securityLevel "strict" — and
// plus the reserved data-* attributes (MERMAID_FORBID_ATTR below).
export const SANITIZE_OPTS = {
  // Prefix agent-authored id/name with "user-content-" so a report cannot
  // clobber document.hasFocus / document.body / document.getElementById with
  // <img name="hasFocus">, which every run:done handler would then throw on.
  SANITIZE_NAMED_PROPS: true,
} as const;
export const MERMAID_FORBID_TAGS = [...FORBID_TAGS, "a"];
// Labels also lose the app's reserved data-* attributes (reservedMarkup.ts).
// Prose loses them in stripReservedMarkup BEFORE this boundary; a label is
// sanitized by mermaid itself and lands in the document as rendered SVG,
// after both the strip and sanitizeHtml — so for a label the deny list IS
// the strip. `class` stays (mermaid's own markup and its icon syntax carry
// classes), and the reserved CLASS names are removed from the rendered SVG
// by stripReservedFromTree at each render site.
export const MERMAID_FORBID_ATTR = [...FORBID_ATTR, ...RESERVED_ATTRS];
