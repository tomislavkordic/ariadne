// The class and data-* vocabulary agent HTML may NOT carry (stripReservedMarkup
// below removes it from the agent's prose before Markdown.tsx bakes the app's
// own affordances into the same document, and from the SVG mermaid renders).
// DOMPurify keeps `class` and `data-*`, so the strip is what stops a report
// from:
//   - spoofing a BAKED affordance: <button class="cite" data-file="…"> rides
//     the delegated click handler and opens a file the visible text never
//     names; class="mermaid" feeds mermaid.run;
//   - spoofing a SHELL SENTINEL: the shell asks `document.querySelector(".overlay")`
//     to know a modal is open (shortcuts stand down, Escape closes the dialog
//     not the report), and `.overlay` is an unscoped fixed full-window backdrop
//     that dims the whole window and swallows every click while present.
// The shell's checks ALSO ignore matches inside .prose (shellDom.ts), so
// neither side alone is load-bearing. reservedMarkup.test.ts pins that every
// sentinel the shell queries is in this list.
export const RESERVED_CLASSES: ReadonlySet<string> = new Set([
  // baked affordances
  "cite",
  "mermaid",
  "mermaid-block",
  "mermaid-expand",
  "table-wrap",
  "diagram-controls",
  "diagram-failed",
  "icon-btn",
  // shell sentinels (queried with document.querySelector)
  "overlay",
  "diagram-overlay",
  "select-pop",
  "find-bar",
  "mod-menu",
  "report-menu",
  "toc-menu",
  "history-menu",
  "picker-pop",
  "prose",
]);

// The popovers that own Escape ahead of BOTH document-level Escape handlers —
// the shell's (closes the report) and the find bar's (hides the bar). Each
// closes itself on that key, so while one is open the other two handlers
// stand down on this ONE list: a popover missing from it would be closed
// together with the report or the find state by the same keypress.
export const ESCAPE_POPOVERS = [
  "mod-menu",
  "picker-pop",
  "select-pop",
  "report-menu",
  "toc-menu",
  "history-menu",
] as const;
// The selectors the shell queries to learn its own state — pinned so a new
// sentinel is added to the list above (the test cross-checks the two). The
// element type is what shellDom.ts's `shellHas` accepts, so a query for a
// class outside this list does not compile.
export const SHELL_SENTINELS = ["overlay", "diagram-overlay", "find-bar", ...ESCAPE_POPOVERS] as const;
export type ShellSentinel = (typeof SHELL_SENTINELS)[number];

// The selector-list form of several sentinels (`.a, .b`), for shellHasAny.
export const sentinelSelector = (names: readonly ShellSentinel[]) =>
  names.map((c) => `.${c}`).join(", ");

export const RESERVED_ATTRS = ["data-file", "data-line", "data-idx", "data-status"] as const;

// Elements the strip must visit: anything with a class, or with a reserved
// data-* attribute.
export const RESERVED_SELECTOR = "[class], " + RESERVED_ATTRS.map((a) => `[${a}]`).join(", ");

// The per-element rule, ONE function for every surface untrusted markup can
// reach the document through: the agent's prose (Markdown.tsx
// stripReservedMarkup, on a detached parse before baking), the SVG mermaid
// renders — its HTML labels land in <foreignObject> and a `classDef`/`:::`
// class lands on an SVG <g>, both AFTER the prose strip and outside
// sanitize.ts, and the pan/zoom viewer's SVG has no .prose ancestor for
// shellHas to discount — and the handbook's directly rendered diagram
// (exportHtml.ts, whose stylesheet styles `.cite` and `.diagram-failed`).
// Mermaid's own vocabulary (node, edgeLabel, cluster, …) shares no name with
// the list, so the rule is applied to the whole rendered subtree.
export function stripReservedFromElement(el: Element): void {
  for (const c of Array.from(el.classList)) if (RESERVED_CLASSES.has(c)) el.classList.remove(c);
  if (!el.classList.length) el.removeAttribute("class");
  for (const a of RESERVED_ATTRS) el.removeAttribute(a);
}

// The rule over every DESCENDANT of `root` (the root itself is the app's own
// container — a `.mermaid` block, the viewer's `.diagram-content` — and keeps
// its class).
export function stripReservedFromTree(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll(RESERVED_SELECTOR))) stripReservedFromElement(el);
}

// The rule over an HTML STRING, on a detached parse: marked's output before
// Markdown.tsx bakes and sanitizes it, and the SVG string mermaid.render
// hands the handbook export. The parse is skipped only when the
// case-insensitive probe finds neither attribute name — the parser folds
// attribute names to lowercase, so any casing of `class`/`data-*` in the
// input is the reserved attribute once parsed.
export function stripReservedMarkup(htmlStr: string): string {
  if (!mayCarryReservedMarkup(htmlStr)) return htmlStr;
  const doc = new DOMParser().parseFromString(htmlStr, "text/html");
  stripReservedFromTree(doc.body);
  return doc.body.innerHTML;
}

// Whether an HTML string can carry any of the vocabulary above, i.e. whether
// stripReservedMarkup must parse it. HTML attribute names are case-insensitive
// — the parser folds `CLASS=` and `Data-File=` to `class` and `data-file` —
// so the probe is case-insensitive too; a case-sensitive one would wave an
// uppercase attribute past the strip and into a document where it then names
// the reserved attribute. Pure, so the skip rule is unit-tested even though
// the DOM walk it guards is not.
const reservedProbe = /class|data-/i;
export function mayCarryReservedMarkup(html: string): boolean {
  return reservedProbe.test(html);
}
