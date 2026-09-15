import { useEffect, useRef, useState } from "react";
import { List } from "lucide-react";
import { menuKeyNav } from "../menuKeyNav";
import { useMenuFocusReturn } from "../menuFocusReturn";
import { usePopoverClose } from "../usePopoverClose";
import type { Heading } from "../useHeadings";

// The "Sections" popover both document panes offer: a table of contents over
// the body's headings. Owns its open state, closes on an outside mousedown or
// Escape (the shell's Escape stands down on `.toc-menu`, and so does the find
// bar's), and returns focus to its toggle on close. Renders nothing for a
// document too short to need it.
export function SectionsMenu({
  headings,
  onJump,
}: {
  headings: Heading[];
  onJump: (idx: number) => void;
}) {
  const [open, setOpen] = useState(false);
  const btnRef = useRef<HTMLButtonElement>(null);
  useMenuFocusReturn(open, btnRef);
  usePopoverClose(open, ".toc-wrap", () => setOpen(false));
  // Close on a document switch: the component is reused across docs.
  useEffect(() => setOpen(false), [headings]);
  if (headings.length <= 2) return null;
  return (
    <div className="toc-wrap">
      <button
        ref={btnRef}
        className={`icon-btn ${open ? "active" : ""}`}
        title="Sections"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <List size={14} />
      </button>
      {open && (
        <div className="toc-menu" role="menu" aria-label="Sections" onKeyDown={menuKeyNav}>
          {headings.map((h, i) => (
            <button
              key={h.idx}
              className={`toc-item lvl-${h.level}`}
              role="menuitem"
              // menuKeyNav needs focus inside the container before arrows work.
              autoFocus={i === 0}
              // Long headings ellipsize; the title has the full text.
              title={h.text}
              onClick={() => {
                onJump(h.idx);
                setOpen(false);
              }}
            >
              {h.text}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
