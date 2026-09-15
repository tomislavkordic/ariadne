// What to do with a link clicked inside rendered agent content (.prose).
//
// Report and Q&A bodies are agent-generated from an untrusted repository, and
// they render inside the WKWebView that holds the Go bridge. Following a link
// there does not open a tab — it UNLOADS the app, with no back button.
//
// Extracted as a pure function on purpose: the rule's behaviour depends on the
// document's base URL, which differs between the packaged app
// (`wails://wails/` — wails v2.15, darwin/frontend.go) and every environment
// that can exercise the running app (`http://localhost:…` under `wails dev` and
// the preview browser). A guard written against one base can be wrong in the
// other while looking correct everywhere it is testable, so the decision is
// made here, from explicit inputs, and tested against BOTH bases.
export type LinkAction =
  // In-document anchor (#section): scrolls, never unloads. Let it through.
  | "allow"
  // A real external address: hand to the system browser (App.OpenExternal).
  | "external"
  // Anything else — refuse. Covers every relative link (which resolves against
  // our own origin under EITHER base) and every non-web scheme (mailto:, ftp:,
  // file:), which App.OpenExternal refuses anyway.
  | "refuse";

// linkAction decides from the RESOLVED anchor properties, not the raw href, so
// the answer does not depend on which base the document happens to be served
// from. `href` is the raw attribute (only to spot a fragment); `protocol` and
// `origin` are the anchor's resolved values; `pageOrigin` is
// window.location.origin.
//
// Origin comparison rather than a protocol allowlist is the whole point: a
// relative link is not an address the user asked to visit, and it is
// indistinguishable from an intentional one by scheme alone.
export function linkAction(
  href: string,
  protocol: string,
  origin: string,
  pageOrigin: string,
): LinkAction {
  if (href.startsWith("#")) return "allow";
  const web = protocol === "http:" || protocol === "https:";
  if (web && origin !== pageOrigin) return "external";
  return "refuse";
}

// linkFacts resolves a raw href attribute against the document base and
// returns the inputs linkAction needs. Reading them off the element does not
// work for every anchor kind: an SVG <a> (SVGAElement) exposes no
// .protocol/.origin, and its .href is an SVGAnimatedString rather than a
// string — element properties would hand linkAction undefined and, worse,
// hand OpenExternal a non-string. Resolving the raw attribute through the URL
// parser gives every anchor kind the same facts, and keeps this half testable
// against both bases too. Null when the href does not parse; callers refuse
// those.
export function linkFacts(
  raw: string,
  base: string,
): { protocol: string; origin: string; href: string } | null {
  try {
    const u = new URL(raw, base);
    return { protocol: u.protocol, origin: u.origin, href: u.href };
  } catch {
    return null;
  }
}
