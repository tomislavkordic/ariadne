import { ChevronLeft, ChevronRight } from "lucide-react";
import { clampPage, pageCount, pageLabel } from "../pagination";

// Previous / "1–25 of 300" / Next under a paged table. Renders NOTHING when the
// data fits on one page, so a short table carries no controls. The arithmetic
// is pagination.ts; this is the one piece of markup for it, shared by the Run
// history and Usage & spend dialogs so the two page alike.
export function Pager({
  page,
  total,
  size,
  onPage,
  label,
}: {
  page: number;
  total: number;
  size: number;
  onPage: (page: number) => void;
  // Names the table for assistive tech ("Run history pages").
  label: string;
}) {
  const pages = pageCount(total, size);
  if (pages <= 1) return null;
  const p = clampPage(page, total, size);
  return (
    <nav className="pager mono small-text" aria-label={`${label} pages`}>
      {/* Named by their visible text (the icons are aria-hidden): an aria-label
          that differs from the label a sighted user sees breaks voice control
          ("click Prev" finds nothing named that). */}
      <button className="small" disabled={p === 0} onClick={() => onPage(p - 1)}>
        <ChevronLeft size={12} aria-hidden /> Prev
      </button>
      <span className="muted">{pageLabel(p, total, size)}</span>
      <button className="small" disabled={p >= pages - 1} onClick={() => onPage(p + 1)}>
        Next <ChevronRight size={12} aria-hidden />
      </button>
    </nav>
  );
}
