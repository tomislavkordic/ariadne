import { useEffect, useRef, useState } from "react";
import { ChevronDown, FolderInput, Plus, X } from "lucide-react";
import type { ProjectInfo } from "../types";
import { pickerLabel, shortPath } from "../projectLabel";
import { useListSelection } from "../useListSelection";

// The header's project switcher: a combobox trigger over a listbox popover
// (name + path per row, the open project marked, a per-row relocate and
// remove) with the add action as footer. It is a popover, not a modal — it must not steal focus
// from the content beside it (invariant 20) — so it owns its open state and
// closes on Escape or an outside mousedown.
//
// Keyboard model: the highlight is the shared useListSelection (arrows, the
// two clamps, scroll-into-view), it starts on the OPEN project, ↵ switches,
// ⌫/Delete asks to remove the highlighted project (the remove button itself
// is hover/highlight-revealed and mouse-only), and a close returns focus to
// the trigger unless the user clicked somewhere else. DOM focus stays on the
// trigger while the list is open — aria-activedescendant is honoured only on
// the focused element, so it lives there.
export function ProjectPicker({
  projects,
  projectId,
  onSelect,
  onAdd,
  onRemove,
  onRelocate,
  openRequest = 0,
}: {
  projects: ProjectInfo[];
  projectId: string;
  onSelect: (id: string) => void;
  onAdd: () => void;
  // Asks; the caller gates it (a ConfirmDialog in useProjectData).
  onRemove: (id: string) => void;
  // Opens the native folder dialog (App.RelocateProject): the repository
  // moved or was renamed, and the project keeps its id — and so its stored
  // reports — instead of being removed and re-added under a new one.
  onRelocate: (id: string) => void;
  // ⌘⇧O: a counter the shell bumps to toggle the list from the keyboard. The
  // picker owns its open state (a click toggles it too), so the request is a
  // signal it consumes, not a controlled prop.
  openRequest?: number;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const { setSel, cSel, listRef, onArrow } = useListSelection<HTMLUListElement>(
    projects.length,
    "",
  );
  const currentIndex = Math.max(
    0,
    projects.findIndex((p) => p.id === projectId),
  );

  // Consume a new open request during render (React's derived-state pattern:
  // the re-render is immediate, and no effect fires setState).
  const [seenRequest, setSeenRequest] = useState(openRequest);
  if (openRequest !== seenRequest) {
    setSeenRequest(openRequest);
    setSel(currentIndex);
    setOpen((o) => !o);
  }
  // A keyboard-opened list needs the trigger focused (see the header comment).
  useEffect(() => {
    if (open) triggerRef.current?.focus({ preventScroll: true });
  }, [open]);

  const current = projects.find((p) => p.id === projectId);
  const openList = () => {
    setSel(currentIndex);
    setOpen(true);
  };
  // returnFocus=false for an outside mousedown: the user is on their way to
  // whatever they clicked, and pulling focus back to the header would undo it.
  const close = (returnFocus = true) => {
    setOpen(false);
    if (returnFocus) triggerRef.current?.focus({ preventScroll: true });
  };

  // Read through refs so the one document listener never captures a stale
  // handler and needs no re-subscription per highlight change.
  const latest = useRef({ projects, cSel, onSelect, onRemove, onArrow, close });
  latest.current = { projects, cSel, onSelect, onRemove, onArrow, close };
  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) latest.current.close(false);
    };
    const onKey = (e: KeyboardEvent) => {
      const l = latest.current;
      if (e.key === "Escape") {
        l.close();
        return;
      }
      if (l.onArrow(e)) return;
      // ↵ and ⌫ act on the highlight only while the trigger holds focus; with
      // focus Tabbed onto "Add repository…" the button's own Enter must not
      // also switch projects.
      if (document.activeElement !== triggerRef.current) return;
      const hit = l.projects[l.cSel];
      if (e.key === "Enter" && hit) {
        // Also suppresses the click a button synthesises for Enter, which
        // would otherwise land on the trigger after close() and reopen it.
        e.preventDefault();
        l.onSelect(hit.id);
        l.close();
      } else if ((e.key === "Backspace" || e.key === "Delete") && hit) {
        e.preventDefault();
        l.close();
        l.onRemove(hit.id);
      }
    };
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const label = current ? pickerLabel(projects, current) : "no projects";
  const triggerTitle = current
    ? current.missing
      ? `${current.path} — folder not found`
      : current.path
    : "No project selected";

  return (
    <div className="picker" ref={ref}>
      <button
        ref={triggerRef}
        className="picker-trigger"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? "picker-pop-list" : undefined}
        // The name announces what the control selects, then its value — the
        // bare project name alone reads as "express, combobox".
        aria-label={`Project: ${label}`}
        aria-activedescendant={
          open && projects[cSel] ? `picker-opt-${projects[cSel].id}` : undefined
        }
        title={triggerTitle}
        onClick={() => (open ? close() : openList())}
      >
        <span className="picker-name">{label}</span>
        {current?.missing && <span className="picker-missing">not found</span>}
        <span className="picker-chevron">
          <ChevronDown size={12} />
        </span>
      </button>
      {open && (
        <div className="picker-pop">
          {/* The add action sits OUTSIDE the listbox: a listbox may own only
              options, and the highlight the arrows move belongs to the rows
              alone. The keys (arrows, ↵, ⌫) are documented in Help → Shortcuts
              and on the remove button's tooltip, not as a footer here. */}
          <ul
            className="picker-list"
            id="picker-pop-list"
            role="listbox"
            aria-label="Projects"
            ref={listRef}
          >
            {projects.map((p, i) => (
              <li
                key={p.id}
                id={`picker-opt-${p.id}`}
                role="option"
                aria-selected={i === cSel}
                aria-current={p.id === projectId ? "true" : undefined}
                data-i={i}
                className={`picker-row ${p.id === projectId ? "current" : ""} ${i === cSel ? "hi" : ""}`}
                onMouseMove={() => setSel(i)}
                onClick={() => {
                  onSelect(p.id);
                  close();
                }}
              >
                <div className="picker-row-main">
                  <span className="picker-row-name">
                    {p.name}
                    {p.missing && (
                      <span
                        className="picker-row-missing"
                        title="The registered folder is not there any more. Its reports are still stored: restore the folder, point Ariadne at its new location (the folder button), or remove the project."
                      >
                        folder not found
                      </span>
                    )}
                  </span>
                  <span className="picker-row-path" title={p.path}>
                    {shortPath(p.path)}
                  </span>
                </div>
                <button
                  className="picker-row-btn"
                  tabIndex={-1}
                  aria-label={`Change the folder of ${p.name}`}
                  title="Project moved? Choose its new folder — the project keeps its reports"
                  onClick={(e) => {
                    e.stopPropagation();
                    close();
                    onRelocate(p.id);
                  }}
                >
                  <FolderInput size={12} />
                </button>
                <button
                  className="picker-row-btn picker-remove"
                  tabIndex={-1}
                  aria-label={`Remove ${p.name}`}
                  title="Remove project… (⌫ on the highlighted row)"
                  onClick={(e) => {
                    e.stopPropagation();
                    close();
                    onRemove(p.id);
                  }}
                >
                  <X size={12} />
                </button>
              </li>
            ))}
          </ul>
          {/* The separator divides the project rows from the add action, so
              with no projects there is nothing to divide — a lone rule above
              the only entry reads as a rendering glitch. */}
          {projects.length > 0 && <div className="picker-sep" />}
          <button
            className="picker-add"
            onClick={() => {
              close();
              onAdd();
            }}
          >
            <Plus size={12} /> Add repository…
          </button>
        </div>
      )}
    </div>
  );
}
