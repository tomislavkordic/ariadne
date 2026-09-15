import { useEffect, useRef, type RefObject } from "react";

// When a popover (menu, listbox) closes, its focused item unmounts and focus
// falls to <body> — where a dialog's focus trap cannot see keydowns (its Tab
// handler listens on the dialog element). Put focus back on the trigger, but
// DEFERRED past the browser's default mousedown focusing: checked synchronously
// this wins races it must lose — a click on another focusable control focuses
// that control only after this effect has run, so the timer sees it and yields.
//
// One hook for the report header's menus (ReportView), the Select control and
// any future popover: the same rule was written out twice before.
//
// The focus is `preventScroll`: the report header's triggers live at the TOP
// of .content-body, and a plain focus() scrolls its scroller until the element
// is in view — which undid the smooth scroll a Sections item had just started
// and put the reader back at the top of the report. The trigger was clicked a
// moment ago, so it is in view or the reader has deliberately moved on.
export function useMenuFocusReturn(
  open: boolean,
  btnRef: RefObject<HTMLElement | null>,
) {
  const wasOpen = useRef(false);
  useEffect(() => {
    if (open) {
      wasOpen.current = true;
      return;
    }
    if (!wasOpen.current) return;
    wasOpen.current = false;
    const t = window.setTimeout(() => {
      if (document.activeElement === document.body)
        btnRef.current?.focus({ preventScroll: true });
    }, 0);
    return () => window.clearTimeout(t);
  }, [open, btnRef]);
}
