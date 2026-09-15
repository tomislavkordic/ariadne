// The canonical display order for module categories, shared by every surface
// that presents modules grouped or ordered by category — the sidebar launcher,
// the knowledge-health dashboard, and the handbook's reading path — so none of
// them drift. Categories not listed here sort after the known ones
// (alphabetically), with "Other" last.
export const CATEGORY_ORDER = [
  "Start here",
  "Architecture",
  "Concepts",
  "Practices",
  "Risk & quality",
  "Staying current",
];

// orderCategories returns the categories present in `present`, ordered by
// CATEGORY_ORDER, then any unknown ones alphabetically, then "Other" last.
export function orderCategories(present: Iterable<string>): string[] {
  const set = new Set(present);
  const known = CATEGORY_ORDER.filter((c) => set.has(c));
  const extra = [...set]
    .filter((c) => !CATEGORY_ORDER.includes(c) && c !== "Other")
    .sort();
  return [...known, ...extra, ...(set.has("Other") ? ["Other"] : [])];
}
