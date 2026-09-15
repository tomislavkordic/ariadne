import { describe, expect, it } from "vitest";
import { linkAction, linkFacts } from "./linkPolicy";

// The bases the app runs under. EVERY case below iterates this table,
// because a link rule can hold under one base and fail under another — and
// only one of them is reachable from a running app here (invariant 10).
//  - packaged: the built macOS/Linux bundle (WKWebView/WebKitGTK) serves the
//    frontend over a custom scheme, whose origin a browser reports as opaque.
//  - dev: wails dev / the preview browser, plain http on localhost.
//  - windows: WebView2 serves the frontend over a private http(s) host instead
//    of a custom scheme, so a same-app relative link is http(s) there — the
//    case that proves a protocol test can NEVER express the rule, and only
//    the origin comparison behaves the same on all three.
const BASES = [
  { name: "packaged", origin: "wails://wails", protocol: "wails:" },
  { name: "dev", origin: "http://localhost:34115", protocol: "http:" },
  { name: "windows", origin: "http://wails.localhost", protocol: "http:" },
] as const;
const PACKAGED = BASES[0].origin;

describe("linkAction", () => {
  it("lets an in-document anchor through under every base", () => {
    for (const b of BASES)
      expect(linkAction("#setup", b.protocol, b.origin, b.origin), b.name).toBe("allow");
  });

  it("hands a genuinely external web link to the system browser under every base", () => {
    for (const b of BASES) {
      expect(
        linkAction("https://example.com/x", "https:", "https://example.com", b.origin),
        b.name,
      ).toBe("external");
      expect(
        linkAction("http://example.com/x", "http:", "http://example.com", b.origin),
        b.name,
      ).toBe("external");
    }
  });

  // The case that makes origin the right rule. An agent writes
  // [see the guide](docs/setup.md); the browser resolves it against the app's
  // own base. Under the packaged base that is `wails://wails/docs/setup.md` —
  // not http(s) — so a protocol-only guard lets it navigate and the SPA is
  // gone. Under the Windows base the resolved link is http(s) AND same-origin,
  // so protocol alone waves it through and only the origin comparison refuses
  // it. Refusing under every base is also what keeps dev and production
  // behaving the same.
  it("refuses a relative link under every base — the one that would unload the app", () => {
    for (const b of BASES)
      expect(linkAction("docs/setup.md", b.protocol, b.origin, b.origin), b.name).toBe("refuse");
  });

  it("refuses a root-relative and a same-origin absolute link under every base", () => {
    for (const b of BASES) {
      expect(linkAction("/index.html", b.protocol, b.origin, b.origin), b.name).toBe("refuse");
      expect(
        linkAction(`${b.origin}/index.html`, b.protocol, b.origin, b.origin),
        b.name,
      ).toBe("refuse");
    }
  });

  it("refuses non-web schemes under every base, which OpenExternal would reject anyway", () => {
    for (const b of BASES)
      for (const [href, proto] of [
        ["mailto:a@b.com", "mailto:"],
        ["ftp://h/f", "ftp:"],
        ["file:///etc/passwd", "file:"],
        ["javascript:alert(1)", "javascript:"],
      ])
        expect(linkAction(href, proto, "null", b.origin), `${b.name} ${href}`).toBe("refuse");
  });

  // If a WebView ever reports an opaque origin for the custom scheme, both sides
  // compare equal and every link refuses — inert, never a navigation. The guard
  // has to fail closed, since failing open is what unloads the app.
  it("fails closed when the origin is opaque on both sides", () => {
    expect(linkAction("docs/x.md", "wails:", "null", "null")).toBe("refuse");
  });
});

// linkFacts is the extraction half of the guard: it turns a raw href
// attribute (from href OR xlink:href — SVG anchors carry the latter and
// expose no .protocol/.origin) into the resolved inputs linkAction takes.
// End-to-end pairs below assert the composed decision under each base.
describe("linkFacts", () => {
  it("resolves an external address the same under every base", () => {
    for (const b of BASES) {
      const f = linkFacts("https://example.com/x", b.origin + "/");
      expect(f?.protocol, b.name).toBe("https:");
      expect(f?.origin, b.name).toBe("https://example.com");
      expect(f?.href, b.name).toBe("https://example.com/x");
    }
  });

  it("resolves a relative link into the page's own origin under every base — the refuse case", () => {
    for (const b of BASES) {
      const f = linkFacts("docs/x.md", b.origin + "/");
      expect(f?.protocol, b.name).toBe(b.protocol);
      expect(f && linkAction("docs/x.md", f.protocol, f.origin, b.origin), b.name).toBe("refuse");
    }
    // Packaged base: a non-special scheme's origin is opaque ("null") — the
    // fail-closed case linkAction already pins.
    expect(linkFacts("docs/x.md", PACKAGED + "/")?.origin).toBe("null");
  });

  it("refuses an unparseable href by returning null under every base", () => {
    for (const b of BASES) {
      expect(linkFacts("https://", b.origin + "/"), b.name).toBeNull();
      // An SVG anchor's xlink:href is fed through the same path: a raw
      // external address resolves identically to a plain href.
      const f = linkFacts("https://evil.example/x", b.origin + "/");
      expect(
        f && linkAction("https://evil.example/x", f.protocol, f.origin, b.origin),
        b.name,
      ).toBe("external");
    }
  });
});
