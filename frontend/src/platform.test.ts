import { describe, expect, it } from "vitest";
import { fileManagerName, isMacUA, isModPressed, modKey, revealLabel } from "./platform";

// Real UA strings from the three webviews this app ships in: WKWebView
// (macOS), WebView2 (Windows), WebKitGTK (Linux).
const MAC =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)";
const WINDOWS =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36 Edg/120.0";
const LINUX =
  "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15";

describe("platform wording", () => {
  it("detects the mac webview", () => {
    expect(isMacUA(MAC)).toBe(true);
    expect(isMacUA(WINDOWS)).toBe(false);
    expect(isMacUA(LINUX)).toBe(false);
  });

  it("labels the modifier per platform", () => {
    expect(modKey(MAC)).toBe("⌘");
    expect(modKey(WINDOWS)).toBe("Ctrl");
    expect(modKey(LINUX)).toBe("Ctrl");
  });

  it("names the file manager per platform", () => {
    expect(fileManagerName(MAC)).toBe("Finder");
    expect(fileManagerName(WINDOWS)).toBe("Explorer");
    expect(fileManagerName(LINUX)).toBe("your file manager");
    expect(revealLabel(MAC)).toBe("Reveal in Finder");
    expect(revealLabel(WINDOWS)).toBe("Show in Explorer");
    expect(revealLabel(LINUX)).toBe("Show in file manager");
  });

  // An empty UA (no navigator — tests, or an exotic embedder) words for the
  // generic case rather than claiming an OS.
  it("degrades to generic wording on an unknown UA", () => {
    expect(modKey("")).toBe("Ctrl");
    expect(fileManagerName("")).toBe("your file manager");
  });
});

describe("isModPressed", () => {
  const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15";
  const linux = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36";
  it("is Command alone on a Mac — Control is a text-editing modifier there", () => {
    expect(isModPressed({ metaKey: true, ctrlKey: false }, mac)).toBe(true);
    expect(isModPressed({ metaKey: false, ctrlKey: true }, mac)).toBe(false);
  });
  it("is Control alone elsewhere — the Super/Windows key is not a shortcut modifier", () => {
    expect(isModPressed({ metaKey: false, ctrlKey: true }, linux)).toBe(true);
    expect(isModPressed({ metaKey: true, ctrlKey: false }, linux)).toBe(false);
  });
  it("is false with neither", () => {
    expect(isModPressed({ metaKey: false, ctrlKey: false }, mac)).toBe(false);
  });
});
