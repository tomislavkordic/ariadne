// The Sections menu's data, shared by the report and published panes: the
// body's h1–h3 collected after render, and a jump by INDEX — scroll targets
// are resolved at click time rather than by assigning ids, because React
// re-applies the body's innerHTML on re-render and would wipe any ids set here.
import { useEffect, useState, type RefObject } from "react";
import { scrollBehavior } from "./scrollBehavior";

export interface Heading {
  idx: number; // position among the body's h1/h2/h3
  text: string;
  level: number;
}

export function useHeadings(
  bodyRef: RefObject<HTMLElement | null>,
  // The rendered content and theme key — the body re-renders on either.
  content: string,
  modeKey: string,
): { headings: Heading[]; jump: (idx: number) => void } {
  const [headings, setHeadings] = useState<Heading[]>([]);
  useEffect(() => {
    const root = bodyRef.current;
    if (!root) return;
    const hs = Array.from(root.querySelectorAll<HTMLElement>("h1, h2, h3"));
    setHeadings(
      hs.map((h, i) => ({ idx: i, text: h.textContent ?? "", level: +h.tagName[1] })),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [content, modeKey]);
  const jump = (idx: number) =>
    bodyRef.current
      ?.querySelectorAll<HTMLElement>("h1, h2, h3")
      // `start` lands the heading at the scroller's top edge — under the
      // sticky find bar when ⌘F is open, which style.css offsets with
      // scroll-margin-top on the prose headings.
      [idx]?.scrollIntoView({ block: "start", behavior: scrollBehavior() });
  return { headings, jump };
}
