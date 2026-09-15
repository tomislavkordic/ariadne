// Platform wording plus one piece of layout: isMacUA also gates the titlebar's
// traffic-light inset (<html data-mac>, stamped in main.tsx). Behavior is
// identical on every OS beyond that (the keydown handlers accept ⌘ and Ctrl
// alike, and the backend picks the real launcher in launch_*.go). Pure
// functions over the UA string so the rules are unit-testable
// (platform.test.ts), with the live UA read in one place.
//
// UA sniffing rather than a backend call, deliberately: it is synchronous at
// first paint — the same reason shortcuts.ts's MOD always worked this way —
// and a wrong guess miswords labels and misplaces the titlebar inset, never
// routing: worst case is cosmetic. (WebKitGTK's default UA reports X11/Linux;
// its Macintosh masquerade is a per-site quirk that never applies to the
// app's own origin — verified against WebKit's UserAgentGLib.cpp.)
export const UA = typeof navigator === "undefined" ? "" : navigator.userAgent;

export function isMacUA(ua: string): boolean {
  return /Mac|iPhone|iPad/.test(ua);
}

export function modKey(ua: string): "⌘" | "Ctrl" {
  return isMacUA(ua) ? "⌘" : "Ctrl";
}

// The modifier's LABEL for this platform — ⌘ on Apple, Ctrl elsewhere — used
// by every tooltip and menu entry that names a shortcut (and by the SHORTCUTS
// list in components/shortcuts.ts). The handlers accept THAT modifier only
// (isModPressed below). Lives here, not in components/, so the hooks that
// word a label (useProjectData, useHandbookExport, commands.ts) depend on the
// platform module, never on a component module.
export const MOD = modKey(UA);

// Whether a key event carries THE platform's shortcut modifier — Command on
// Apple platforms, Control elsewhere — and only that one. Accepting either
// (`metaKey || ctrlKey`) reads as harmless until a text field has focus on a
// Mac: WKWebView honours the Cocoa editing bindings there, so Ctrl+K (kill to
// end of line), Ctrl+B (back a character) and Ctrl+J would open the palette,
// hide the sidebar and toggle the panel instead of editing text. On the other
// platforms the Windows/Super key is not a shortcut modifier at all.
export function isModPressed(
  e: { metaKey: boolean; ctrlKey: boolean },
  ua: string,
): boolean {
  return isMacUA(ua) ? e.metaKey : e.ctrlKey;
}

// The OS file manager, for label grammar like "Reveal ~/.clew in <name>".
export function fileManagerName(ua: string): string {
  if (isMacUA(ua)) return "Finder";
  if (/Windows/.test(ua)) return "Explorer";
  return "your file manager";
}

// The report action's menu label (App.RevealReport → launch_*.go revealFile).
export function revealLabel(ua: string): string {
  if (isMacUA(ua)) return "Reveal in Finder";
  if (/Windows/.test(ua)) return "Show in Explorer";
  return "Show in file manager";
}
