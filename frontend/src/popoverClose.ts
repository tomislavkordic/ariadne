// The two decisions usePopoverClose makes, as pure functions: whether a
// document mousedown landed OUTSIDE the popover's wrapper, and whether a
// keydown is the Escape that closes it. Kept apart from the hook so the rules
// are unit-tested in plain node (popoverClose.test.ts) — the hook itself only
// registers and removes the listeners.

// The subset of EventTarget the outside-press check reads. A mousedown's
// target is a Node, not always an Element (a text node has no `closest`), so
// the method is optional and a target without it counts as outside.
export interface PressTarget {
  closest?: (selector: string) => unknown;
}

// A press anywhere that is not inside the element `wrapSelector` names — the
// popover's toggle and its menu share one wrapper, so a click on the toggle
// is INSIDE (the toggle's own onClick decides what it does) and every other
// press closes the popover.
export function isOutsidePress(target: PressTarget | null, wrapSelector: string): boolean {
  return !target?.closest?.(wrapSelector);
}

// Escape closes the popover — except while an IME composition owns the
// keyboard, where Escape cancels the composition in the field (the same check
// useModal, the shell handler and the find bar make).
export function isEscapePress(e: { key: string; isComposing: boolean }): boolean {
  return e.key === "Escape" && !e.isComposing;
}
