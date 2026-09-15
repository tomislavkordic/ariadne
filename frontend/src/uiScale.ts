// UI scale: the whole shell rendered larger or smaller, as a preference
// (Settings → Appearance) and as ⌘+ / ⌘- / ⌘0.
//
// Mechanism: CSS `zoom` on <html>. It scales every length — px, em, and the
// viewport units too, which is the one place it needs help: `100vh` inside a
// zoomed root computes to the viewport height and is then drawn 1.25× taller,
// so the shell would overflow and dialogs capped at 80vh would spill. Lengths
// that must follow the VIEWPORT therefore use `var(--vh)` / `var(--vw)`
// (style.css), which applyUiScale sets to `1vh / zoom`; at 100% they are plain
// 1vh / 1vw. Geometry APIs report zoomed coordinates (getBoundingClientRect,
// clientX): code that turns a pointer position or a measured rect into a
// layout length divides by uiZoom() — the popover placement and the three
// drag resizers do; see the callers.
//
// Not root font-size + rem: the stylesheet is px throughout, and rewriting it
// for one preference is the wrong trade. Not transform: scale — it does not
// take part in layout, so a scaled shell would leave a gap or overflow, and
// text renders blurry.
export const UI_SCALES = [75, 80, 90, 100, 110, 125, 150] as const;
export type UiScale = (typeof UI_SCALES)[number];
export const DEFAULT_UI_SCALE: UiScale = 100;

/** The stored pref, validated like every enum-like pref (prefs.pick's rule). */
export function parseUiScale(s: string | null | undefined): UiScale {
  const n = Number(s);
  return (UI_SCALES as readonly number[]).includes(n)
    ? (n as UiScale)
    : DEFAULT_UI_SCALE;
}

/** One step larger (+1) or smaller (-1), clamped to the ends of the list. */
export function stepUiScale(cur: UiScale, dir: 1 | -1): UiScale {
  const i = UI_SCALES.indexOf(cur);
  const from = i < 0 ? UI_SCALES.indexOf(DEFAULT_UI_SCALE) : i;
  const j = Math.min(UI_SCALES.length - 1, Math.max(0, from + dir));
  return UI_SCALES[j];
}

/** The root styles a scale needs — pure, so the mapping is testable. */
export function scaleCss(scale: UiScale): { zoom: string; vh: string; vw: string } {
  if (scale === 100) return { zoom: "", vh: "1vh", vw: "1vw" };
  const z = scale / 100;
  return { zoom: String(z), vh: `calc(1vh / ${z})`, vw: `calc(1vw / ${z})` };
}

export function applyUiScale(
  scale: UiScale,
  root: HTMLElement = document.documentElement,
) {
  const c = scaleCss(scale);
  if (c.zoom) root.style.setProperty("zoom", c.zoom);
  else root.style.removeProperty("zoom");
  root.style.setProperty("--vh", c.vh);
  root.style.setProperty("--vw", c.vw);
}

/**
 * The zoom in force, for code that mixes pointer/rect coordinates (which the
 * browser reports zoomed) with layout lengths (which are not): divide the
 * former by this. 1 outside a document.
 */
export function uiZoom(): number {
  if (typeof document === "undefined") return 1;
  const z = parseFloat(
    getComputedStyle(document.documentElement).getPropertyValue("zoom"),
  );
  return Number.isFinite(z) && z > 0 ? z : 1;
}
