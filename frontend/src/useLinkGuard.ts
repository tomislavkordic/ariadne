// The navigation guard over agent-rendered content (docs/invariants/10).
//
// Report/Q&A bodies are agent-generated from an untrusted repo; a link in one
// (e.g. [docs](https://evil.com)) would otherwise navigate the whole WKWebView
// — which holds the Go bridge — away from the app, with no back button. Catch
// clicks on EVERY anchor in the document (agent content is the only source of
// anchors; the diagram viewer's SVG sits outside .prose). Capture phase, so it
// wins before nav.
//
// The rule is ORIGIN, not protocol. A protocol test cannot express it: the
// most common link is RELATIVE — `[see](docs/x.md)`, which agents emit
// constantly — and it resolves against the app's own base, which differs by
// environment: `wails://wails/docs/x.md` in the packaged app (base
// `wails://wails/`, wails v2.15 darwin/frontend.go), `http://localhost:…`
// under dev and the preview browser. A `protocol === "http(s):"` check would
// therefore follow that link in production — one click unloads the SPA —
// while refusing it everywhere testable.
//
// Comparing origins behaves the same under both bases: only a genuinely
// external address is handed to the system browser, and anything resolving
// to our own origin (every relative link) is refused rather than followed.
// The decision lives in linkPolicy.ts so it is unit-tested against BOTH
// bases — the packaged base is unreachable from any test environment any other way.
import { useEffect } from "react";
import type { Dispatch, SetStateAction } from "react";
import { OpenExternal } from "./api";
import { linkAction, linkFacts } from "./linkPolicy";

export function useLinkGuard(
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >,
) {
  useEffect(() => {
    const onClick = (e: MouseEvent) => {
      // a[*|href] alongside a[href]: an SVG <a> can carry its target as
      // xlink:href only, which a[href] does not match — the sanitizer forbids
      // that attribute too (render/sanitize.ts), so this selector is the
      // defense-in-depth half of the same closure.
      const a = (e.target as Element | null)?.closest?.(
        "a[href], a[*|href]",
      ) as Element | null;
      // EVERY anchor, not only those under .prose: the whole-report diagram
      // viewer (Mermaid.tsx, mounted under .report-body and the diagram
      // modal) has no .prose ancestor, and a mermaid label can carry an <a>
      // (mermaid's strict mode keeps it — see render/mermaidInit.ts, which now
      // forbids it, this guard being the second half). The app renders no
      // anchors of its own (grep components/, app.tsx, render/: none), so
      // policing the whole document costs nothing and forgets nothing.
      if (!a) return;
      const raw = a.getAttribute("href") ?? a.getAttribute("xlink:href") ?? "";
      // Resolved via linkFacts, not element properties: an SVGAElement has no
      // .protocol/.origin, and its .href is not a string (see linkPolicy.ts).
      const facts = linkFacts(raw, document.baseURI);
      const action = facts
        ? linkAction(raw, facts.protocol, facts.origin, window.location.origin)
        : "refuse";
      if (action === "allow") return; // in-document anchor: scrolls, never unloads
      e.preventDefault();
      if (action === "external" && facts) {
        // A failed hand-off must say so too — this is the one outcome on this
        // path that would otherwise be silent, and a link that does nothing on
        // click reads as broken content, not a broken bridge call.
        OpenExternal(facts.href).catch(() => {
          setNotice({ msg: "Couldn't open that link in your browser.", kind: "err" });
        });
        return;
      }
      // Refused. Say so rather than swallowing the click silently, or the user
      // just clicks a dead link again. A STATUS, not an error: the app is
      // declining an action it does not support (`[see](docs/x.md)` is the
      // commonest link agents emit), nothing failed — an alert-styled toast on
      // every such click would read as breakage. The failed hand-off above
      // stays an error because there something did fail.
      setNotice({
        msg: "That link isn't an external web address, so it wasn't opened. Click a file:line citation to open a repository file.",
        kind: "ok",
      });
    };
    // Middle-click fires auxclick, not click, and its default is a NEW window —
    // which a bare WKWebView has no delegate to create, so relying on that
    // default being dropped would rest the guard on unverifiable host behaviour.
    // Route it through the same policy instead. Middle button only: button 2's
    // default is the context menu, which must stay a context menu — not a
    // navigation to intercept, and certainly not a link to open.
    const onAux = (e: MouseEvent) => {
      if (e.button === 1) onClick(e);
    };
    // A file or URL DROPPED on the window is a top-level navigation by WebKit
    // default, and it involves no anchor for the click guard to police. Refuse
    // every drop (nothing in this app accepts one); main.go also sets
    // DisableWebViewDrop so the host refuses it before the page is asked.
    const onDrag = (e: DragEvent) => e.preventDefault();
    document.addEventListener("click", onClick, true);
    document.addEventListener("auxclick", onAux, true);
    document.addEventListener("dragover", onDrag, true);
    document.addEventListener("drop", onDrag, true);
    return () => {
      document.removeEventListener("click", onClick, true);
      document.removeEventListener("auxclick", onAux, true);
      document.removeEventListener("dragover", onDrag, true);
      document.removeEventListener("drop", onDrag, true);
    };
  }, [setNotice]);
}
