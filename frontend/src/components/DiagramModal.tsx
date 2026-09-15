import { useEffect, useRef } from "react";
import { X } from "lucide-react";
import { Mermaid } from "../render/Mermaid";
import { useModal } from "../useModal";

// The expanded-diagram modal, shared by ReportView (embedded ```mermaid blocks
// and whole-report diagrams) and PublishedView (embedded blocks in a committed
// doc). Its own component so it MOUNTS with the overlay: useModal's focus trap
// attaches on mount and its ref would be null forever if the hook lived in an
// always-mounted parent — which is how every other dialog here works too (they
// are conditionally rendered, so the hook mounts with them).
//
// role + aria-modal PROMISE assistive tech that focus is confined, so the trap
// has to be real: without it Tab walks the pane behind the overlay and Escape
// drops focus to <body>. Escape is handled HERE, capture-phase, so it closes
// the modal without reaching the shell's close-report handler underneath.
export function DiagramModal({
  source,
  caption,
  modeKey,
  onClose,
}: {
  source: string;
  // Which diagram this is — the nearest heading above an embedded block, or
  // the report's title for a whole-report diagram. A report can hold several,
  // and "Expanded diagram" alone does not say which one is open.
  caption?: string;
  modeKey: string;
  onClose: () => void;
}) {
  // escape: false — Escape is owned HERE, capture-phase (below), so the hook's
  // bubble-phase listener stays off; only the trap and the backdrop are shared.
  const { ref, backdrop } = useModal({ onClose, escape: false });
  // onClose rides a ref so the capture listener subscribes ONCE: the callers
  // pass inline arrows, and ReportView re-renders every second while a run's
  // elapsed clock ticks — re-subscribing a document listener per tick is
  // churn with no upside.
  const onCloseRef = useRef(onClose);
  useEffect(() => {
    onCloseRef.current = onClose;
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onCloseRef.current();
      }
    };
    document.addEventListener("keydown", onKey, true);
    return () => document.removeEventListener("keydown", onKey, true);
  }, []);
  return (
    <div className="overlay diagram-overlay" {...backdrop}>
      <div
        className="diagram-modal"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={caption ? `Expanded diagram — ${caption}` : "Expanded diagram"}
        onClick={(e) => e.stopPropagation()}
      >
        {caption && (
          <span className="diagram-modal-caption mono small-text" title={caption}>
            {caption}
          </span>
        )}
        <button
          className="icon-btn diagram-modal-close"
          title="Close (Esc)"
          aria-label="Close diagram"
          onClick={onClose}
        >
          <X size={16} />
        </button>
        {/* wheelZoom: the modal has nothing else to scroll, so plain wheel
            zooms here — inline viewers keep it for page scrolling. */}
        <Mermaid source={source} key={modeKey} wheelZoom />
      </div>
    </div>
  );
}
