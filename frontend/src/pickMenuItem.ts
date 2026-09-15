import type { MouseEvent } from "react";

// A sidebar menu item's action, with focus returned to the kebab FIRST: the
// item unmounts with the menu, and a dialog the action opens (View prompt,
// Dry run, Generate with…, the bulk confirm) saves document.activeElement at
// mount as its restore target — a gone menu item restores to <body>. The
// kebab is hidden by opacity, not visibility, so it can take focus (and
// :focus-visible reveals it). Shared by the module card's menu
// (components/ModuleCard.tsx) and the category header's
// (components/CategorySection.tsx); `kebab` is the toggle's selector inside
// the item's `.mod-menu-wrap` / `.cat-menu-wrap`.
export const pickMenuItem = (
  e: MouseEvent<HTMLElement>,
  kebab: string,
  closeMenu: () => void,
  action: () => void,
) => {
  e.currentTarget
    .closest(".mod-menu-wrap, .cat-menu-wrap")
    ?.querySelector<HTMLElement>(kebab)
    ?.focus({ preventScroll: true });
  closeMenu();
  action();
};
