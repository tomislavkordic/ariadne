// One home for pointer-drag mechanics, beside focusTrap and menuKeyNav for the
// same reason: shared DOM behaviour that several components would otherwise
// each hand-roll. Four surfaces drag with a pointer — the bottom panel, the
// Q&A dock, the sidebar (resizes), and the diagram viewer (pans) — and the
// mechanics they share live here once, so a fix lands everywhere at once:
//
// - setPointerCapture, so a button release OUTSIDE the window still delivers
//   pointerup instead of wedging the drag with a stuck cursor. try/catch: a
//   synthetic pointer (tests) is never "active", and capture failing must not
//   break the drag itself — it just loses the outside-window case.
// - preventDefault on the down event, so the drag doesn't start a text
//   selection sweep across the content underneath.
// - window-level move/up listeners, removed on release — and on
//   pointercancel too: a touch or pen gesture, a pointer captured away or a
//   window switch mid-drag ends a pointer WITHOUT a pointerup, which left the
//   listeners live and the body's resize cursor and user-select: none stuck
//   until the next drag happened to finish.
// - a cancelled pointerdown also suppresses the compatibility mousedown, and
//   with it click-to-focus: a caller whose surface is keyboard-operable (the
//   diagram viewer) must focus it itself before calling this.
// - an optional body-wide cursor (plus user-select suppression) for resize
//   affordances, restored on release before onEnd runs.
//
// What stays with the caller is the drag's MEANING: its start state, clamp,
// axis, per-move effect, and what to persist when it ends.
export interface DragPointerOptions {
  // Body-wide cursor while dragging (e.g. "row-resize"); also suppresses text
  // selection for the drag. Omit for drags with their own affordance (the
  // diagram viewer's grab cursor is a class on the viewport).
  cursor?: string;
  onMove: (ev: PointerEvent) => void;
  // Runs after the listeners are removed and the cursor restored.
  onEnd?: () => void;
}

export function dragPointer(
  e: React.PointerEvent<Element>,
  { cursor, onMove, onEnd }: DragPointerOptions,
): void {
  e.preventDefault();
  try {
    e.currentTarget.setPointerCapture(e.pointerId);
  } catch {
    /* synthetic or already-released pointer — drag still works in-window */
  }
  if (cursor) {
    document.body.style.cursor = cursor;
    document.body.style.userSelect = "none";
  }
  const move = (ev: PointerEvent) => onMove(ev);
  const up = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", up);
    window.removeEventListener("pointercancel", up);
    if (cursor) {
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    }
    onEnd?.();
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", up);
  window.addEventListener("pointercancel", up);
}
