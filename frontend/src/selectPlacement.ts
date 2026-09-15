// Where a Select popover opens and how tall it may grow — extracted pure
// because its failure modes live in layouts the preview browser can't be made
// to show on demand (a short window under a long branch list, a trigger near
// the viewport bottom), and by this repo's convention only extracted pure
// helpers get unit tests.
export interface PopPlacement {
  up: boolean;
  maxHeight: number;
}

// Breathing room kept to the viewport edge on whichever side the pop opens.
const MARGIN = 8;

// The popover prefers below the trigger; it flips above only when below
// cannot fit the list AND above has more room — flipping into the smaller
// space would trade a scrollable list for a clipped one. Whichever side is
// chosen, the height is clamped to the room actually there, so the tail of a
// long list is always reachable by scrolling inside the pop rather than
// sitting off-viewport (the shell itself never scrolls).
//
// `bounds` is the nearest SCROLL CONTAINER's top/bottom when the select lives
// inside one (a dialog panel, a long params form): the popover is absolutely
// positioned inside it and clipped by its overflow, so room the window has
// below the container's edge is room the popover cannot use. The effective
// edges are the tighter of the window's and the container's.
export function popPlacement(
  trigTop: number,
  trigBottom: number,
  popHeight: number,
  winHeight: number,
  bounds?: { top: number; bottom: number },
): PopPlacement {
  const top = Math.max(0, bounds?.top ?? 0);
  const bottom = Math.min(winHeight, bounds?.bottom ?? winHeight);
  const below = bottom - trigBottom - MARGIN;
  const above = trigTop - top - MARGIN;
  const up = popHeight > below && above > below;
  return {
    up,
    maxHeight: Math.max(0, Math.min(popHeight, up ? above : below)),
  };
}
