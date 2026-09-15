// Scroll the first unresolved citation into view and flash it — the click
// target behind the citation badge in both document headers.
import { scrollBehavior } from "./scrollBehavior";

export function jumpToBrokenCite(root: HTMLElement | null): void {
  const el = root?.querySelector<HTMLElement>(
    '.cite[data-status="missing"], .cite[data-status="out_of_range"]',
  );
  if (!el) return;
  el.scrollIntoView({ block: "center", behavior: scrollBehavior() });
  el.classList.add("cite-flash");
  setTimeout(() => el.classList.remove("cite-flash"), 1200);
}
