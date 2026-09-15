import { useEffect, useState, type RefObject } from "react";

// Every clause excludes tabindex="-1": elements taken out of the tab order
// (a Select popover's options) must not count in the trap's wrap-around math,
// or Tab at a dialog's edge lands on something Tab could never reach.
const FOCUSABLE =
  'a[href]:not([tabindex="-1"]), button:not([disabled]):not([tabindex="-1"]), input:not([disabled]):not([tabindex="-1"]), select:not([disabled]):not([tabindex="-1"]), textarea:not([disabled]):not([tabindex="-1"]), [tabindex]:not([tabindex="-1"])';

// Keep Tab focus inside a modal dialog and restore focus to whatever was
// focused before it opened. Focuses the first focusable element on mount.
//
// The restore target is captured at RENDER time (a useState initialiser), not
// in the effect: React applies a child's `autoFocus` during commit, before any
// effect runs, so an effect-time `document.activeElement` is already the
// dialog's own autofocused control (ConfirmDialog's Cancel, the palette's
// input, a form's first field). Captured there, the trap would "restore" focus
// on unmount to an element that has just left the DOM, and focus would fall to
// <body> — outside whatever dialog is still open underneath (Settings' discard
// prompt, Usage's ledger delete), whose trap listens for Tab on its own element
// and never sees keydowns targeting body.
export function useFocusTrap(ref: RefObject<HTMLElement | null>) {
  const [restore] = useState(() => document.activeElement as HTMLElement | null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const focusables = () =>
      Array.from(el.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
        (n) => n.offsetParent !== null,
      );
    // Respect a child's `autoFocus`: React applies it during commit, before
    // this effect, so if focus is already inside the dialog the first field
    // has it — moving it to focusables()[0] (usually the ✕ button, which
    // precedes the fields in ParamsForm, FilePickDialog, FileMentionsDialog)
    // made typing after "Explain a file" opened go nowhere and Enter cancel.
    if (!el.contains(document.activeElement)) focusables()[0]?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Tab") return;
      const items = focusables();
      if (!items.length) return;
      const idx = items.indexOf(document.activeElement as HTMLElement);
      if (e.shiftKey && idx <= 0) {
        e.preventDefault();
        items[items.length - 1].focus();
      } else if (!e.shiftKey && idx === items.length - 1) {
        e.preventDefault();
        items[0].focus();
      }
    };
    el.addEventListener("keydown", onKey);
    return () => {
      el.removeEventListener("keydown", onKey);
      // StrictMode's dev-only mount→cleanup→mount runs this while the dialog
      // is still in the DOM; restoring focus to the trigger THEN would make
      // the re-run see focus outside and steal it from the autoFocused field
      // — production never sees that, and dev should not differ.
      if (el.isConnected) return;
      if (restore && restore.isConnected) restore.focus?.();
    };
  }, [ref, restore]);
}
