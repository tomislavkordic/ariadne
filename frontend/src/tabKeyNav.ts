import type { KeyboardEvent } from "react";

// Arrow-key navigation for a `role="tablist"`: moves focus between its
// `role="tab"` children, wrapping at both ends.
//
// The sibling of menuKeyNav, and it exists for the identical reason. `role="tab"`
// inside a `role="tablist"` PROMISES assistive tech that arrow keys move along
// the strip and that Tab jumps past it — announce a tab set and a screen-reader
// user will reach for arrows. Four tablists here make that promise (Help,
// Settings, the report's sibling outputs, and the sidebar); without this helper
// none would keep it: arrows would do nothing and Tab would walk every tab
// individually — the wrong model, and slower than plain buttons.
//
// Both axes are handled in one helper: Left/Right for a horizontal strip,
// Up/Down for the vertical one in Settings. Accepting both everywhere costs
// nothing and means no call site has to declare its orientation twice (the
// `aria-orientation` attribute already does that for AT).
//
// Focus only — MANUAL activation, which the ARIA tabs pattern explicitly allows.
// The tabs are real <button>s, so Enter/Space activate them with no extra code,
// and arrowing does not fire a tab switch the user did not ask for. (Automatic
// activation would need this helper to know how to select, i.e. to reach into
// each call site's state.) Roving tabindex is deliberately NOT implemented: it
// would need every tab to manage tabIndex, and the honest promise here is "arrows
// move between tabs", which this keeps.
export function tabKeyNav(e: KeyboardEvent<HTMLElement>) {
  const back = e.key === "ArrowLeft" || e.key === "ArrowUp";
  const fwd = e.key === "ArrowRight" || e.key === "ArrowDown";
  if (!back && !fwd) return;
  e.preventDefault();
  const tabs = Array.from(
    e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]'),
  ).filter((t) => !t.disabled);
  if (!tabs.length) return;
  const idx = tabs.indexOf(document.activeElement as HTMLButtonElement);
  const next = fwd ? idx + 1 : idx - 1;
  // Modulo twice so -1 (nothing focused yet, ArrowLeft) wraps to the last tab —
  // same guard menuKeyNav uses.
  tabs[((next % tabs.length) + tabs.length) % tabs.length].focus();
}
