import mermaid from "mermaid";
import { MERMAID_FORBID_ATTR, MERMAID_FORBID_TAGS, SANITIZE_OPTS } from "./sanitize";

// One initialize site for both render components, re-run when the app's
// resolved light/dark mode changes so diagrams match the chrome.
export function applyMermaidMode(mode: "light" | "dark") {
  mermaid.initialize({
    startOnLoad: false,
    // "strict" disables click/script directives and %%init%% overrides of
    // itself — but with HTML labels on (the default) it does NOT encode label
    // HTML: mermaid's `sanitizeMore` routes strict (and antiscript, sandbox)
    // through `removeScript`, i.e. DOMPurify with its DEFAULT config, which
    // keeps <a>, <form>, popover attributes… Only the OTHER levels entity-
    // encode the text. Verified against 11.17.2 (the installed version;
    // look for `sanitizeMore` in the mermaid.core chunk — bundle file names
    // change per release, so none is quoted here).
    // The SVG then lands via innerHTML (Mermaid.tsx) without passing
    // sanitize.ts, so the labels get the app's own deny list here, through
    // mermaid's dompurifyConfig — plus `a`, the one element that can
    // navigate the bridge-holding webview from inside a diagram, and plus
    // the reserved data-* attributes a baked citation is read from (a label
    // is the one agent HTML that stripReservedMarkup never sees). The
    // reserved CLASS names are stripped from the rendered SVG at each render
    // site instead (stripReservedFromTree), since `class` must stay.
    securityLevel: "strict",
    dompurifyConfig: {
      FORBID_TAGS: MERMAID_FORBID_TAGS,
      FORBID_ATTR: MERMAID_FORBID_ATTR,
      ...SANITIZE_OPTS,
    },
    theme: mode === "light" ? "neutral" : "dark",
  });
}

applyMermaidMode("dark"); // matches the pre-hydration default

// Remove the temp elements a FAILED containerless mermaid.render strands in
// document.body. mermaid 11 appends its work div to the body and, on a parse
// error, throws BEFORE its own removeTempElements() runs (re-verified in
// 11.17.2's `render`: a parse exception is held, the error diagram is drawn
// and serialised, then `throw parseEncounteredException` precedes the
// cleanup; the draw-error path cleans up only under suppressErrorRendering)
// — leaving the rendered error diagram in the body forever:
// invisible under the shell's overflow: hidden, but accumulating one hidden
// subtree per failure, in the a11y tree included. suppressErrorRendering
// would stop it globally but ALSO kills the in-node error box mermaid.run
// gives inline blocks (which Markdown.tsx relies on), so failed render()
// callers clean up their own ids instead. The ids follow mermaid's
// appendDivSvgG: "d"+id (container div), the id itself (svg), "i"+id
// (sandbox iframe).
export function removeMermaidTempElements(id: string) {
  for (const tid of [`d${id}`, id, `i${id}`]) {
    document.getElementById(tid)?.remove();
  }
}
