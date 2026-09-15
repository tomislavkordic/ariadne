import { useCallback, useEffect, useState } from "react";
import { X } from "lucide-react";
import { useModal } from "../useModal";
import { ago } from "../ago";
import type { ReportMeta } from "../types";

export interface HandbookCandidate {
  meta: ReportMeta;
  category: string;
}

export type HandbookFormat = "html" | "pdf";

// Curation + format dialog for the whole-project onboarding handbook. The
// sections (the latest run of each report, already in reading order) default
// to all-on; the user can drop any and pick a self-contained HTML page or a
// PDF. Each row states its commit, its age and whether it predates HEAD — the
// facts a reader needs to leave a stale section out, the same facts the
// sidebar row shows and the export itself prints per section (invariant 18:
// facts, never a verdict; an unknown staleness is shown as nothing, not as
// current). Escape / backdrop cancels — but not while an export is in flight
// (a PDF render shells out to a headless browser and can take a while,
// bounded at two minutes by the backend).
export function ExportHandbookDialog({
  candidates,
  staleShas,
  busy,
  onExport,
  onCancel,
}: {
  candidates: HandbookCandidate[];
  // The SHAs whose reports predate HEAD (the dashboard's set); null while the
  // staleness check has not answered — then no row claims either way.
  staleShas: readonly string[] | null;
  busy: boolean;
  onExport: (ids: string[], format: HandbookFormat) => void;
  onCancel: () => void;
}) {
  // Escape and the backdrop share one gate: neither closes the dialog while an
  // export is in flight.
  const close = useCallback(() => {
    if (!busy) onCancel();
  }, [busy, onCancel]);
  const { ref, backdrop } = useModal({ onClose: close });
  const [selected, setSelected] = useState<Set<string>>(
    () => new Set(candidates.map((c) => c.meta.id)),
  );
  const [format, setFormat] = useState<HandbookFormat>("html");

  // Candidates are LIVE while the dialog is open: a run finishing mid-dialog
  // replaces an area's latest report with a new meta.id. Without this prune
  // the dead id lingers in `selected`, so the button claims "Export N
  // sections" while the export filters the stale id to nothing — and a
  // replaced section shows unchecked while still counting. The replacement's
  // NEW id is deliberately not auto-selected: the user may have unchecked
  // that section, and re-adding it would undo their choice.
  useEffect(() => {
    const ids = new Set(candidates.map((c) => c.meta.id));
    setSelected((prev) => {
      const next = new Set([...prev].filter((id) => ids.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [candidates]);

  const toggle = (id: string) =>
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const allOn = selected.size === candidates.length;
  const setAll = () =>
    setSelected(allOn ? new Set() : new Set(candidates.map((c) => c.meta.id)));

  const n = selected.size;
  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog handbook-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Export onboarding handbook"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>Export onboarding handbook</h2>
          <button className="icon-btn" title="Close (Esc)" aria-label="Cancel" onClick={close} disabled={busy}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text">
          One self-contained file — the latest run of each report, in reading
          order. Choose what to include and the format; a section that predates
          HEAD is marked so you can leave it out.
        </p>

        <div className="hbd-toolbar">
          <button className="hbd-selectall" onClick={setAll} disabled={busy}>
            {allOn ? "Clear all" : "Select all"}
          </button>
          <div className="hbd-format" role="radiogroup" aria-label="Format">
            <label className={format === "html" ? "active" : ""}>
              <input
                type="radio"
                name="hb-format"
                checked={format === "html"}
                onChange={() => setFormat("html")}
                disabled={busy}
              />
              Web page
            </label>
            <label className={format === "pdf" ? "active" : ""}>
              <input
                type="radio"
                name="hb-format"
                checked={format === "pdf"}
                onChange={() => setFormat("pdf")}
                disabled={busy}
              />
              PDF
            </label>
          </div>
        </div>

        <ul className="hbd-list">
          {candidates.map((c) => (
            <li key={c.meta.id}>
              <label>
                <input
                  type="checkbox"
                  checked={selected.has(c.meta.id)}
                  onChange={() => toggle(c.meta.id)}
                  disabled={busy}
                />
                <span className="hbd-title">{c.meta.title}</span>
                <span className="hbd-meta mono" title={new Date(c.meta.created_at).toLocaleString()}>
                  {c.meta.sha.slice(0, 7)} · {ago(c.meta.created_at)}
                  {staleShas?.includes(c.meta.sha) && (
                    <span className="hbd-stale"> · predates HEAD</span>
                  )}
                </span>
                <span className="hbd-cat">{c.category}</span>
              </label>
            </li>
          ))}
        </ul>

        {busy && (
          <p className="muted small-text hbd-busy">
            {format === "pdf"
              ? "Rendering the PDF in a headless browser — this can take a while, and gives up after two minutes."
              : "Assembling the page…"}
          </p>
        )}
        <div className="dialog-actions">
          <button onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || n === 0}
            onClick={() => onExport([...selected], format)}
          >
            {busy ? "Exporting…" : `Export ${n} section${n === 1 ? "" : "s"}`}
          </button>
        </div>
      </div>
    </div>
  );
}
