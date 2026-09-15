// ⌘] / ⌘[: step through the Reports list in THE SIDEBAR'S current order — the
// sorted, grouped, filtered order the list renders (Sidebar reports it upward
// as a flat list of the ids its rows open). Pure, so the edges are pinned:
// nothing open steps onto the first (or last) entry, the ends do not wrap, and
// an open report that the current filter hides behaves like nothing open.

/** The id to open after stepping `dir` (+1 next, -1 previous) from `current`,
 * or null when there is nowhere to go. */
export function stepReport(
  order: readonly string[],
  current: string,
  dir: 1 | -1,
): string | null {
  if (order.length === 0) return null;
  const i = order.indexOf(current);
  if (i < 0) return dir > 0 ? order[0] : order[order.length - 1];
  const j = i + dir;
  if (j < 0 || j >= order.length) return null;
  return order[j];
}
