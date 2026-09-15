import { useEffect, useRef, useState } from "react";

// The combobox-list selection the file picker, the file-mentions dialog and
// the project picker share: a 0-based `sel` moved by the arrow keys, reset when the query
// changes, clamped when the list shrinks, and scrolled into view. Two rules
// worth one home rather than two copies:
//  - render-side clamp: between a list shrink and the state-clamp effect there
//    is one frame where `sel` exceeds the new length — everything the USER
//    sees derives from `cSel`, so that frame never paints a missing row or an
//    activedescendant id that doesn't exist;
//  - two-sided clamp: ArrowDown on an EMPTY list (still loading) drives sel to
//    -1 (min(1, -1)), and a one-sided clamp never recovers it when the rows
//    land — no row highlighted, Enter dead.
export function useListSelection<T extends HTMLElement = HTMLUListElement>(
  shownLength: number,
  query: string,
) {
  const [sel, setSel] = useState(0);
  const listRef = useRef<T>(null);
  const cSel = Math.max(0, Math.min(sel, shownLength - 1));
  useEffect(() => setSel(0), [query]);
  useEffect(
    () => setSel((s) => Math.max(0, Math.min(s, shownLength - 1))),
    [shownLength],
  );
  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-i="${sel}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [sel]);
  /** The input's arrow-key handling (plus Home/End, as the Select control and
   * menuKeyNav take them — one keyboard vocabulary for every list); the caller
   * handles Enter. */
  const onArrow = (e: { key: string; preventDefault: () => void }): boolean => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSel((s) => Math.min(s + 1, Math.max(0, shownLength - 1)));
      return true;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      setSel((s) => Math.max(s - 1, 0));
      return true;
    }
    if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      setSel(e.key === "Home" ? 0 : Math.max(0, shownLength - 1));
      return true;
    }
    return false;
  };
  return { sel, setSel, cSel, listRef, onArrow };
}
