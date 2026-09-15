// The one clipboard path for EVERY user-initiated copy (the report's "Copy raw
// source", a Q&A answer's Copy, a prompt, a dry run's prompt, a diagram's
// source, the code viewer's path). The async clipboard API can be
// permission-gated or absent — notably outside the packaged WKWebView — so the
// selection fallback runs when it rejects or does not exist — one path for
// every surface, so the same click cannot succeed in one and fail in another.
// Resolves true only when a copy actually happened, so feedback never claims
// one that did not.
//
// DOM by nature (navigator.clipboard, a throwaway textarea), so it has no unit
// test; it is kept to the minimum that makes both routes correct.
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to the selection route
  }
  // select() moves focus onto the throwaway textarea; put it back on whatever
  // had it (the Copy button) — removing the node would otherwise drop a
  // keyboard user's focus to <body>.
  const hadFocus = document.activeElement;
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  document.body.appendChild(ta);
  ta.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    ta.remove();
    // preventScroll: the Copy control may sit in the report header at the top
    // of the scroller (menuFocusReturn.ts has the same hazard).
    if (hadFocus instanceof HTMLElement) hadFocus.focus({ preventScroll: true });
  }
}
