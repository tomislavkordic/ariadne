// The source viewer's virtualization arithmetic, pure so it can be tested: the
// rows to mount for a scroll position, the offset that centres a cited line,
// and when "beyond this file" may honestly be claimed.

/** Rows rendered past the viewport on each side, so a scroll tick never shows a gap. */
export const OVERSCAN = 24;

/** The row window [first, last) to mount for a scroll position. */
export function windowBounds(
  scrollTop: number,
  viewHeight: number,
  total: number,
  rowHeight: number,
  overscan = OVERSCAN,
): { first: number; last: number } {
  if (rowHeight <= 0 || total <= 0) return { first: 0, last: 0 };
  const first = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
  const last = Math.min(total, Math.ceil((scrollTop + viewHeight) / rowHeight) + overscan);
  return { first, last: Math.max(first, last) };
}

/** The scrollTop that puts 1-based `line` in the middle of a viewport; never negative. */
export function centerOffset(line: number, viewHeight: number, rowHeight: number): number {
  return Math.max(0, (line - 1) * rowHeight - viewHeight / 2);
}

/**
 * "Line N is beyond this file" is a definite claim, so it is made only when the
 * WHOLE file is shown: for a truncated one `total` counts the shown portion and
 * the cited line may exist past the cut — a verdict about a line nobody read.
 */
export function beyondFile(line: number, total: number, truncated: boolean): boolean {
  return !truncated && total > 0 && line > total;
}
