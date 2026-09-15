import { useEffect, useRef } from "react";
import { useFocusTrap } from "./focusTrap";
import { useBackdropClose } from "./backdropClose";

// The modal trio every dialog needs, from one place: a focus trap on the dialog
// element (useFocusTrap), the ARMED backdrop-close pair for the overlay
// (useBackdropClose), and the document-level Escape listener that closes it.
//
// Why one hook rather than the same three lines in every dialog. overlay.ts
// (the caveat above its `Overlay` union) records the hole the union leaves
// open: a ConfirmDialog legitimately stacks ON TOP of another modal, so two
// document-level Escape handlers coexist there, and each host dialog hand-codes
// its own stand-down while the prompt is up. Closing that class properly needs
// "only the topmost modal handles Escape" — a rule EVERY dialog would have to
// participate in, which is only feasible once every dialog registers its Escape
// through the same code path. This hook is that code path. It does NOT keep a
// stack today: the stand-down is still the caller's, expressed as
// `escape: !confirming` (SettingsDialog, UsageDialog) — but it is now the one
// place a topmost-owns-Escape rule can be added later without touching every
// component.
//
// `escape` gates the LISTENER, not just the call: while it is false nothing is
// registered on document, so a stacked dialog's own handler is the only one
// that runs. A dialog whose Escape means more than "close" keeps its own
// handler and passes `escape: false` — FileMentionsDialog steps out of a file
// first; DiagramModal owns Escape in the CAPTURE phase so the shell's
// close-report handler never sees it; CommandPalette answers it in its own
// onKeyDown with the arrow keys.
//
// Returns `ref` for the `role="dialog"` element — the trap attaches to it on
// mount, so the element must be rendered WITH the component (see the modals
// invariant) — and `backdrop`, the `{onMouseDown, onClick}` pair to spread on
// the `.overlay` element.
export function useModal({
  onClose,
  escape = true,
}: {
  onClose: () => void;
  escape?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useFocusTrap(ref);
  const backdrop = useBackdropClose(onClose);
  useEffect(() => {
    if (!escape) return;
    const onKey = (e: KeyboardEvent) => {
      // An IME's Escape cancels the composition in the field, not the dialog
      // (the shell handler and the find bar make the same check).
      if (e.isComposing) return;
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose, escape]);
  return { ref, backdrop };
}
