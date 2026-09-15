import { useEffect, useMemo, useState } from "react";
import { ChevronLeft, FileText, Search, X } from "lucide-react";
import { useModal } from "../useModal";
import { FileMentions, ListRepoFiles } from "../api";
import { ago } from "../ago";
import { indexFiles, matchIndexed } from "../fileMatch";
import { useListSelection } from "../useListSelection";
import type { FileIndexEntry } from "../types";

const MAX_SHOWN = 60;

// Highlight the cited token inside its snippet, so the eye lands on the
// reference. The token may be absent when a long line was truncated before it.
function highlightCite(snippet: string, cite: string) {
  const i = snippet.indexOf(cite);
  if (i < 0) return snippet;
  return (
    <>
      {snippet.slice(0, i)}
      <span className="fmx-cite">{cite}</span>
      {snippet.slice(i + cite.length)}
    </>
  );
}

// Reverse citation index — "what do my reports say about this file?". Opens on
// the files the knowledge base cites (most-discussed first); typing looks up
// any tracked file, including ones no report mentions yet (a coverage gap).
// Picking a file lists each report's citation with the prose around it;
// clicking a mention opens that report scrolled to the citation.
export function FileMentionsDialog({
  projectId,
  onOpen,
  onClose,
}: {
  projectId: string;
  onOpen: (reportId: string, cite: string) => void;
  onClose: () => void;
}) {
  // escape: false — Escape here does more than close (it steps out of a file to
  // the list first), so the dialog keeps its own handler below.
  const { ref, backdrop } = useModal({ onClose, escape: false });
  const [index, setIndex] = useState<FileIndexEntry[]>([]);
  // The sweep's honesty bit, carried on the RESULT so it survives an empty
  // index: every body unreadable must not render each tracked file as "no
  // mentions" with no trace that nothing was read.
  const [partialScan, setPartialScan] = useState(false);
  const [repoFiles, setRepoFiles] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [q, setQ] = useState("");
  const [selected, setSelected] = useState<string | null>(null);

  useEffect(() => {
    let live = true;
    // Reset both before fetching — a re-run with a changed projectId must not
    // show the previous project's error (or its spinner state) over fresh data.
    setLoading(true);
    setLoadError("");
    Promise.all([FileMentions(projectId), ListRepoFiles(projectId)])
      .then(([idx, files]) => {
        if (!live) return;
        setIndex(idx.entries ?? []);
        setPartialScan(idx.partial);
        setRepoFiles(files ?? []);
      })
      // A failed index must render as an error, never as an empty one:
      // "no mentions" is a coverage-gap verdict, and a rejection falling
      // back to [] would stamp it on every file.
      .catch((e) => live && setLoadError(String(e)))
      .finally(() => live && setLoading(false));
    return () => {
      live = false;
    };
  }, [projectId]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      // Escape steps out of a file to the list first, then closes.
      if (selected) setSelected(null);
      else onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose, selected]);

  const byPath = useMemo(() => {
    const m = new Map<string, FileIndexEntry>();
    for (const e of index) m.set(e.path, e);
    return m;
  }, [index]);
  const repoSet = useMemo(() => new Set(repoFiles), [repoFiles]);
  // Lowercased once per load, not per keystroke (fileMatch.ts) — the tracked
  // files and the cited-but-untracked paths together.
  const fileIndex = useMemo(
    () => indexFiles([...repoFiles, ...index.filter((e) => !repoSet.has(e.path)).map((e) => e.path)]),
    [repoFiles, index, repoSet],
  );

  const query = q.trim().toLowerCase();

  // No query → the index (mentioned files, most-discussed first, already sorted
  // by the backend). With a query → every tracked file matching it, annotated
  // with its mention count (0 = a coverage gap), most-discussed first; plus any
  // cited-but-untracked path (e.g. since-deleted) that matches.
  const rows = useMemo(() => {
    if (!query)
      return index.map((e) => ({
        path: e.path,
        count: e.count,
        reports: e.reports,
      }));
    return matchIndexed(fileIndex, query)
      .map((p) => {
        const e = byPath.get(p);
        return { path: p, count: e?.count ?? 0, reports: e?.reports ?? 0 };
      })
      .sort((a, b) => b.count - a.count || a.path.localeCompare(b.path));
  }, [query, index, fileIndex, byPath]);

  const shown = rows.slice(0, MAX_SHOWN);
  const selectedEntry = selected ? byPath.get(selected) : undefined;
  // Selection, clamping and scroll-into-view: useListSelection (shared with
  // the file picker).
  const { setSel, cSel, listRef, onArrow } = useListSelection(shown.length, query);

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog fmx-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="What reports say about a file"
        onClick={(e) => e.stopPropagation()}
      >
        {!selected ? (
          <>
            <div className="prompt-head">
              <h2>What do your reports say about a file?</h2>
              <button className="icon-btn" title="Close (Esc)" aria-label="Close" onClick={onClose}>
                <X size={14} />
              </button>
            </div>
            <p className="muted small-text">
              The files your reports cite, most-discussed first. Type to look up
              any tracked file — including ones nothing covers yet.
            </p>
            <div className="fmx-search-wrap">
              <Search size={14} className="fmx-search-icon" />
              <input
                className="fmx-search"
                autoFocus
                placeholder="Filter files…"
                value={q}
                // Same semantics as the palette and the file picker: focus
                // stays here while arrows move the selection, announced via
                // the input's activedescendant.
                role="combobox"
                aria-expanded={shown.length > 0}
                aria-controls="fmx-list"
                aria-autocomplete="list"
                aria-activedescendant={
                  shown.length > 0 ? `fmx-opt-${cSel}` : undefined
                }
                onChange={(e) => setQ(e.currentTarget.value)}
                onKeyDown={(e) => {
                  if (onArrow(e)) return;
                  if (e.key === "Enter" && shown[cSel]) {
                    e.preventDefault();
                    setSelected(shown[cSel].path);
                  }
                }}
              />
            </div>
            {/* Suppressed on error: a failed index has index=[] and would
                render "0 files referenced" right above the error line — the
                confident-empty claim the error state exists to prevent. */}
            {!loadError && (
              <div className="fmx-count small-text muted">
                {loading
                  ? "Loading…"
                  : query
                    ? rows.length > MAX_SHOWN
                      ? `first ${MAX_SHOWN} of ${rows.length} matches`
                      : `${rows.length} file${rows.length === 1 ? "" : "s"}`
                    : `${index.length} file${index.length === 1 ? "" : "s"} referenced`}
              </div>
            )}
            {/* The backend bounds how much report text one sweep reads. Say so:
                "no mentions" is a coverage gap worth acting on, and a report
                that was never fully read must not be able to manufacture one. */}
            {partialScan && (
              <div className="fmx-count muted small-text">
                Some reports weren’t fully scanned, so a file may be cited more
                often than shown.
              </div>
            )}
            {loadError && (
              <div className="fmx-count small-text" role="alert">
                Couldn’t build the citation index: {loadError}
              </div>
            )}
            <ul className="fmx-list" id="fmx-list" role="listbox" ref={listRef}>
              {shown.map((r, i) => (
                // presentation: a listbox may not own bare listitems — the
                // option role lives on the button one level down.
                <li key={r.path} role="presentation">
                  <button
                    id={`fmx-opt-${i}`}
                    role="option"
                    aria-selected={i === cSel}
                    data-i={i}
                    className={`fmx-file ${i === cSel ? "sel" : ""}`}
                    onMouseMove={() => setSel(i)}
                    onClick={() => setSelected(r.path)}
                  >
                    <FileText size={13} />
                    <span className="fmx-file-path">{r.path}</span>
                    {r.count > 0 ? (
                      <span
                        className="fmx-badge"
                        title={`${r.count} mention${r.count === 1 ? "" : "s"} across ${r.reports} report${r.reports === 1 ? "" : "s"}`}
                      >
                        {r.count} in {r.reports} report{r.reports === 1 ? "" : "s"}
                      </span>
                    ) : (
                      <span className="fmx-badge fmx-gap">no mentions</span>
                    )}
                  </button>
                </li>
              ))}
              {!loading && !loadError && shown.length === 0 && (
                <li className="fmx-empty muted small-text" role="presentation">
                  {query ? "No files match." : "No citations in any report yet."}
                </li>
              )}
            </ul>
            <div className="pal-foot muted small-text">
              <span>
                <kbd>↑</kbd>
                <kbd>↓</kbd> select
              </span>
              <span>
                <kbd>↵</kbd> view mentions
              </span>
              <span>
                <kbd>esc</kbd> close
              </span>
            </div>
          </>
        ) : (
          <>
            <div className="fmx-detail-head">
              {/* autoFocus: entering the detail view unmounts the search input,
                  and focus falling to <body> escapes the trap aria-modal
                  promises (the trap listens on the dialog element). */}
              <button
                className="fmx-back"
                autoFocus
                onClick={() => setSelected(null)}
              >
                <ChevronLeft size={15} /> All files
              </button>
              <button className="icon-btn fmx-close" title="Close (Esc)" aria-label="Close" onClick={onClose}>
                <X size={14} />
              </button>
            </div>
            <h2 className="fmx-path">{selected}</h2>
            {selectedEntry ? (
              <>
                <p className="muted small-text">
                  {selectedEntry.count} mention
                  {selectedEntry.count === 1 ? "" : "s"} across{" "}
                  {selectedEntry.reports} report
                  {selectedEntry.reports === 1 ? "" : "s"}.
                </p>
                <ul className="fmx-mentions">
                  {selectedEntry.mentions.map((m, i) => (
                    <li key={`${m.report_id}-${m.cite}-${i}`}>
                      <button
                        className="fmx-mention"
                        onClick={() => {
                          onOpen(m.report_id, m.cite);
                          onClose();
                        }}
                        title="Open this report at the citation"
                      >
                        <div className="fmx-mention-head">
                          <span className="fmx-mention-title">{m.title}</span>
                          <span className="fmx-mention-meta">
                            {m.cite} · {m.sha.slice(0, 7)} · {ago(m.created_at)}
                          </span>
                        </div>
                        <div className="fmx-snippet">
                          {highlightCite(m.snippet, m.cite)}
                        </div>
                      </button>
                    </li>
                  ))}
                </ul>
              </>
            ) : (
              <p className="muted small-text fmx-nogap">
                No reports mention this file yet. Any report that reads it will;
                a deep dive on the file is the direct route.
              </p>
            )}
          </>
        )}
      </div>
    </div>
  );
}
