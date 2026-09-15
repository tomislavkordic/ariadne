import { shellHas } from "./shellDom";
import { useRef, type MouseEvent } from "react";

// Close-on-backdrop handlers for overlay dialogs. The close is ARMED at
// mousedown and only when the press started on the backdrop itself, which
// guards two distinct accidents a plain onClick cannot tell from a real
// backdrop click:
//
//   - A drag that STARTS INSIDE the dialog and releases past its edge —
//     selecting text in a form field or the code viewer — fires its click on
//     the common ancestor (the overlay), and closing there loses the
//     selection or, in ParamsForm, discards the user's typed params.
//   - Clicking the backdrop to dismiss an OPEN Select popover (a native
//     select's OS popup consumed that click; a DOM popover cannot). The
//     popover closes on mousedown and has unmounted by the time the click
//     fires, so a click-time DOM check sees nothing — the decision has to be
//     made at mousedown, while the popover is still in the DOM.
//
// The target check uses e.target === e.currentTarget rather than a hit-test:
// a mousedown inside the dialog bubbles to the overlay with the dialog child
// as its target, so it disarms naturally. The dialogs' own click
// stopPropagation still stands; the click-side target check just makes the
// close correct even without it.
//
// Known asymmetry, accepted: the REVERSE drag — press on the backdrop,
// release inside the dialog — still closes. The click's target is the common
// ancestor (the overlay itself), so both checks pass. That gesture has no
// user intent to protect (nothing inside the dialog was selected or typed —
// the press started outside it), and blocking it would need mouseup-position
// tracking for a case that costs at worst a dismissed dialog.
export function useBackdropClose(onClose: () => void) {
  const armed = useRef(false);
  return {
    onMouseDown: (e: MouseEvent) => {
      armed.current =
        e.target === e.currentTarget && !shellHas(".select-pop");
    },
    onClick: (e: MouseEvent) => {
      if (armed.current && e.target === e.currentTarget) onClose();
    },
  };
}
