import type { KeyboardEvent } from "react";

// Arrow-key navigation for a `role="menu"` container: ArrowDown/ArrowUp move
// focus between its `role="menuitem"` children, wrapping at both ends; Home
// and End jump to the first and last, as the Select control's list does.
//
// Lives in its own module (beside focusTrap) because it is a generic a11y helper,
// not part of any one component's surface — every surface claiming role="menu"
// attaches it (the sidebar's row menus, the report header's actions and history
// menus, and both TOC menus), and importing it from a sibling component would
// make one component depend on another for no reason.
//
// A `role="menu"` promises assistive tech that arrow keys work; without this the
// keys do nothing and Tab walks the items instead, which is the wrong model.
export function menuKeyNav(e: KeyboardEvent<HTMLElement>) {
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "Home" && e.key !== "End") return;
  e.preventDefault();
  const items = Array.from(
    e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'),
  );
  if (!items.length) return;
  if (e.key === "Home" || e.key === "End") {
    items[e.key === "Home" ? 0 : items.length - 1].focus();
    return;
  }
  const idx = items.indexOf(document.activeElement as HTMLButtonElement);
  const next = e.key === "ArrowDown" ? idx + 1 : idx - 1;
  // Modulo twice so -1 (nothing focused yet, ArrowUp) wraps to the last item.
  items[((next % items.length) + items.length) % items.length].focus();
}
