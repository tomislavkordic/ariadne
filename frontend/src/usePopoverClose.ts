import { useEffect, useRef } from "react";
import { isEscapePress, isOutsidePress, type PressTarget } from "./popoverClose";

// The close rule every non-modal popover shares — the report header's actions
// and history menus, the published pane's actions menu, the Sections menu, the
// sidebar's module and category kebabs: while `open`, a document mousedown
// outside the element `wrapSelector` names closes it, and so does Escape. One
// hook rather than the same two listeners in each component, so no popover
// can drift from the rule.
//
// Escape is NOT stopped here. The three document-level Escape handlers — the
// shell's (closes the report), the find bar's (hides the bar) and this one —
// all listen on `document`, where stopPropagation would not reach a sibling
// listener anyway; the shell and the find bar stand down by the DOM instead
// (shellHas over ESCAPE_POPOVERS, reservedMarkup.ts), which is why every
// popover this hook closes must carry one of those classes. Focus return to
// the toggle is the caller's (useMenuFocusReturn).
//
// `close` rides in a ref so the listeners are registered once per open, not
// once per render — the callers pass inline arrows.
export function usePopoverClose(open: boolean, wrapSelector: string, close: () => void) {
  const closeRef = useRef(close);
  useEffect(() => {
    closeRef.current = close;
  });
  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      // A mousedown's target is a Node; only an Element has `closest`, and
      // the pure check treats a target without it as outside.
      if (isOutsidePress(e.target as PressTarget | null, wrapSelector)) closeRef.current();
    };
    const onKey = (e: KeyboardEvent) => {
      if (isEscapePress(e)) closeRef.current();
    };
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open, wrapSelector]);
}
