import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Content-Security-Policy for the *built* app. Reports are agent-generated
// from untrusted repos and rendered in a webview that holds the Wails Go
// bridge. DOMPurify (render/sanitize.ts) is the primary defense — it strips
// scripts/handlers before they reach the DOM — and this CSP is the second
// layer: even if something slipped through, it blocks the channels that would
// make it dangerous — external connections (exfiltration), plugins, iframes,
// and <base> hijacking.
//
// script-src is 'self' with NO 'unsafe-inline': the app's own bundle is an
// external module script (<script src=/assets/…>, so 'self' covers it) and the
// macOS Wails runtime is injected via native WKUserScript/evaluateJavaScript
// (WailsContext.m), which WebKit exempts from the page CSP — so no inline
// script needs allowing, and dropping 'unsafe-inline' restores a real
// script-injection backstop behind DOMPurify. (style-src keeps 'unsafe-inline'
// for CSS-in-JS / mermaid's inline styles.) The CSP is build-only, so verify a
// packaged build still boots + can reach the bridge when touching this.
//
// form-action is listed EXPLICITLY and must stay: it is one of the directives
// that does NOT fall back to default-src, so 'self' above never covered it. A
// report is agent-authored markdown from an untrusted repo, DOMPurify allows
// <form action> by default (denied in render/sanitize.ts, the other half of this
// fix), and the click guard in useLinkGuard.ts only inspects closest("a[href]") — so a
// form submission was a navigation path with no layer watching it. Navigating
// this webview hands a foreign document the Wails bridge; see
// docs/invariants/10-webview-navigation.md.
const CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data:",
  "font-src 'self' data:",
  "connect-src 'self'",
  "object-src 'none'",
  "base-uri 'self'",
  "frame-src 'none'",
  "form-action 'none'", // no fallback to default-src — see above
  "media-src 'none'",
  // Ignored when the policy arrives by <meta> (the spec drops it there); kept
  // so the list is complete if the policy ever moves to a response header.
  "frame-ancestors 'none'",
].join("; ");

// Injected only on `vite build`, never during `wails dev`, so the dev server's
// HMR (inline scripts + websocket) is left alone.
function cspMeta() {
  return {
    name: "inject-csp",
    apply: "build" as const,
    transformIndexHtml() {
      return [
        {
          tag: "meta",
          attrs: {
            "http-equiv": "Content-Security-Policy",
            content: CSP,
          },
          injectTo: "head-prepend" as const,
        },
      ];
    },
  };
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react(), cspMeta()],
  // Anchored to THIS file, not the cwd: vitest (which reads this config too)
  // writes its results cache under `<cacheDir>/vitest`, and a relative default
  // resolves against wherever the command was launched — a run from `src/`
  // would drop a `node_modules/.vite` tree inside the source directory.
  cacheDir: fileURLToPath(new URL("./node_modules/.vite", import.meta.url)),
  build: {
    // Vite's 500 kB warning is about NETWORK payload. This bundle is loaded
    // from disk inside a packaged desktop app — there is no download, so the
    // default threshold flagged every single build and trained us to ignore it.
    // Raised to just above the current main chunk (mermaid pulls in cytoscape,
    // katex and its diagram grammars) so the warning still fires on a genuine
    // step change rather than continuously. Deliberately NOT solved with
    // manualChunks: splitting a locally-loaded bundle buys nothing and mermaid
    // already code-splits its diagram types on demand.
    chunkSizeWarningLimit: 1100,
  },
});
