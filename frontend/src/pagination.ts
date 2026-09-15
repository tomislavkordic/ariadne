// Client-side paging for the two ledger-like tables (Run history, Usage &
// spend). The data is already in memory and bounded by the backend's own caps
// (maxRunHistory, the usage report's buckets); paging is a READING aid — a
// two-thousand-row table is scrolled, never scanned — not a fetch strategy.
// Pure, so the arithmetic (clamping when the data shrinks under an open page,
// the 1-based range label) is unit-tested rather than trusted.

/** How many pages `total` items make at `size` per page — at least one. */
export function pageCount(total: number, size: number): number {
  if (size <= 0) return 1;
  return Math.max(1, Math.ceil(total / size));
}

/** `page` (0-based) brought back into range for the current data: a filter
 * that shrinks the list under an open later page lands on the last page. */
export function clampPage(page: number, total: number, size: number): number {
  const last = pageCount(total, size) - 1;
  if (!Number.isFinite(page) || page < 0) return 0;
  return Math.min(Math.floor(page), last);
}

/** The items of one page, after clamping. */
export function pageSlice<T>(items: readonly T[], page: number, size: number): T[] {
  if (size <= 0) return [...items];
  const p = clampPage(page, items.length, size);
  return items.slice(p * size, p * size + size);
}

/** "1–25 of 300" for the range a page shows; "0 of 0" for nothing. */
export function pageLabel(page: number, total: number, size: number): string {
  if (total === 0) return "0 of 0";
  const p = clampPage(page, total, size);
  const from = p * size + 1;
  const to = Math.min(total, from + size - 1);
  return `${from}–${to} of ${total}`;
}
