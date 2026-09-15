import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Copy, FileCode, ExternalLink, X } from "lucide-react";
import { useModal } from "../useModal";
import { ViewFile } from "../api";
import type { FileView } from "../types";
import { highlight, langFor } from "../render/highlight";
import { beyondFile, centerOffset, windowBounds } from "../codeWindow";
import { copyText } from "../copyText";

// The row height the virtualizer positions by. It is READ from the stylesheet
// (`--cv-row-h` on .cv-body, which .cv-row's height uses too), so the two can
// never disagree; this is only the value used before the first measurement.
const DEFAULT_ROW_H = 19;

// Byte budget as a reader would say it. Only used for the truncation footer, whose
// value arrives from the backend (FileView.max_bytes) rather than being restated
// here; a 0 (an older backend that didn't send it) reads as an unknown size, so
// the sentence degrades to "the first part" instead of claiming "0 KB".
const kb = (bytes: number) => (bytes > 0 ? `${Math.round(bytes / 1024)} KB` : "part");

// Read-only source peek. Clicking a file:line citation opens this instead of an
// external editor: the cited line is reliably scrolled to and highlighted
// (editors vary in whether they honor file:line), and the file is shown at the
// *citation's* commit — a report's own SHA, or HEAD for a Q&A answer — the only
// revision where the line number means what the citation meant. "Open in
// editor" is the escape hatch to the current, editable working-tree file; its
// failure is shown HERE, in the footer — the app's error banner sits under the
// overlay, where a modal's reader never sees it.
//
// Rows are syntax-highlighted (a tiny dependency-free tokenizer) and virtualized
// (only the visible window is mounted; the arithmetic is codeWindow.ts), so even
// a large file scrolls smoothly in the webview. The code pane is focusable so
// the keyboard can scroll it — the header buttons are not its scroll ancestor.
export function CodeViewer({
  projectId,
  target,
  onClose,
  onOpenExternal,
}: {
  projectId: string;
  target: { file: string; line: number; sha: string };
  onClose: () => void;
  /** Rejects when the editor could not be opened; the viewer shows why. */
  onOpenExternal: (file: string, line: number) => Promise<void>;
}) {
  // Armed-at-mousedown backdrop close (shared): a drag that starts inside —
  // selecting code, the thing people do in a source viewer — must not close
  // the viewer when it releases past the dialog's edge.
  const { ref, backdrop } = useModal({ onClose });
  const bodyRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const [view, setView] = useState<FileView | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [editorErr, setEditorErr] = useState("");
  const [copied, setCopied] = useState(false);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewH, setViewH] = useState(600);
  const [rowH, setRowH] = useState(DEFAULT_ROW_H);

  useEffect(() => {
    let live = true;
    setLoading(true);
    setError("");
    setEditorErr("");
    setView(null);
    ViewFile(projectId, target.sha, target.file)
      .then((v) => live && setView(v))
      .catch((e) => live && setError(String(e)))
      .finally(() => live && setLoading(false));
    return () => {
      live = false;
    };
  }, [projectId, target.sha, target.file]);

  // Focus the close button on open. The focus trap (useModal above) would
  // otherwise focus the first control ("Open in editor"), where a stray Enter
  // shells out to the editor — defeating the point of an in-app viewer. Declared
  // after useModal so this effect runs after (and overrides) the trap's initial
  // focus.
  useEffect(() => {
    closeRef.current?.focus();
  }, []);

  // Track the scroll viewport height so the window covers it exactly, and read
  // the row height the stylesheet actually applies (UI scale is CSS zoom, so
  // the computed value stays in the pane's own px like scrollTop does).
  useEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    const measure = () => {
      setViewH(el.clientHeight);
      const h = parseFloat(getComputedStyle(el).getPropertyValue("--cv-row-h"));
      if (h > 0) setRowH(h);
    };
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    measure();
    return () => ro.disconnect();
  }, []);

  // Lex the file into per-line tokens (stateful across lines, so multi-line
  // comments/strings are correct even though we only mount a window of rows).
  const rows = useMemo(() => {
    if (!view?.exists) return [];
    // Normalize CRLF so a Windows-checkout file doesn't render a stray \r per line.
    // view.path is always set by the backend (FileView echoes the request path
    // before any exists check), so no target.file fallback is needed here.
    const r = highlight(view.content.replace(/\r\n/g, "\n"), langFor(view.path));
    // drop the empty final row a trailing newline leaves behind
    if (r.length > 1 && r[r.length - 1].length === 1 && r[r.length - 1][0].text === "") r.pop();
    return r;
  }, [view]);

  const total = rows.length;

  // Scroll so the cited line sits mid-viewport; also the header's ":N" action,
  // for a reader who scrolled away and wants back.
  const recenter = () => {
    const el = bodyRef.current;
    if (!el) return;
    el.scrollTop = centerOffset(target.line, el.clientHeight, rowH);
    setScrollTop(el.scrollTop); // read back the browser-clamped value (beyond-EOF safe)
  };
  // Center the cited line once the content is in (must run after the spacer's
  // height is laid out, so useLayoutEffect — and set scrollTop so the first
  // render already windows the right rows, avoiding a flash at the top).
  useLayoutEffect(() => {
    if (view?.exists) recenter();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view, target.line, rowH]);

  const { first, last } = windowBounds(scrollTop, viewH, total, rowH);
  const slice = rows.slice(first, last);

  const path = view?.path || target.file;
  const short = (s: string) => s.slice(0, 7);
  const beyond = !!view?.exists && beyondFile(target.line, total, !!view.truncated);
  const activeMounted = target.line > first && target.line <= last;

  const openExternal = () => {
    setEditorErr("");
    onOpenExternal(path, target.line).catch((e) => setEditorErr(String(e)));
  };
  // The shared clipboard path (copyText.ts); a refused copy shows in the
  // footer like an editor failure, since the app banner is under the overlay.
  const copyPath = () => {
    void copyText(path).then((ok) => {
      if (!ok) {
        setEditorErr("Could not copy the path to the clipboard.");
        return;
      }
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    });
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog codeview"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={`Source: ${path}`}
        onClick={(e) => e.stopPropagation()}
      >
        <header className="cv-head">
          <div className="cv-title">
            <FileCode size={14} />
            <span className="cv-path mono">{path}</span>
            <button
              className="cv-lineno mono"
              onClick={recenter}
              disabled={!view?.exists}
              title={
                activeMounted
                  ? `Line ${target.line}`
                  : `Scroll back to line ${target.line}`
              }
            >
              :{target.line}
            </button>
            {view?.exists && total > 0 && (
              <span className="cv-count mono muted">
                {view.truncated ? `${total}+ lines` : `${total} lines`}
              </span>
            )}
            <button
              className="cv-copy"
              onClick={copyPath}
              aria-label={copied ? "Path copied" : "Copy path"}
              title={copied ? "Copied" : "Copy path"}
            >
              {copied ? <span className="small-text">copied</span> : <Copy size={12} />}
            </button>
          </div>
          <div className="cv-head-actions">
            {view?.sha && (
              <span
                className="cv-sha mono muted"
                title={target.sha ? "the commit this citation was generated at" : "current HEAD"}
              >
                as of {short(view.sha)}
              </span>
            )}
            <button
              className="cv-open"
              onClick={openExternal}
              title="Open the current working-tree file in your editor"
            >
              <ExternalLink size={13} /> Open in editor
            </button>
            <button ref={closeRef} className="cv-close" onClick={onClose} title="Close (Esc)">
              <X size={15} />
            </button>
          </div>
        </header>

        <div
          className="cv-body"
          ref={bodyRef}
          tabIndex={0}
          aria-label={`Source of ${path}, read-only`}
          onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
        >
          {loading && (
            <div className="cv-msg">
              <span className="spinner" />
              <span className="muted small-text">Loading source…</span>
            </div>
          )}
          {!loading && error && <div className="cv-msg cv-err small-text">{error}</div>}
          {!loading && !error && view && !view.exists && (
            <div className="cv-msg muted small-text">
              {/* Two different facts, worded apart: the backend says whether the
                  COMMIT is still in this clone (commit_known); only when it is
                  can "the file isn't there at that commit" be claimed. */}
              {!view.commit_known
                ? `Commit ${short(view.sha)} is no longer in this clone's history, so ${path} cannot be shown as the report saw it. Open the current file in your editor.`
                : target.sha
                  ? `${path} isn't in the repository at ${short(view.sha)} — it may have been added, moved, or renamed since. Open the current file in your editor.`
                  : `${path} isn't a tracked file at HEAD.`}
            </div>
          )}
          {!loading && !error && view?.exists && (
            <div className="cv-scroll" style={{ height: total * rowH }}>
              <div className="cv-rows" style={{ transform: `translateY(${first * rowH}px)` }}>
                {slice.map((toks, i) => {
                  const n = first + i + 1;
                  const active = n === target.line;
                  return (
                    <div key={n} className={active ? "cv-row cv-row-active" : "cv-row"}>
                      <span className="cv-ln">{n}</span>
                      <span className="cv-src">
                        {toks.map((t, j) =>
                          t.cls ? (
                            <span key={j} className={`hl-${t.cls}`}>
                              {t.text}
                            </span>
                          ) : (
                            t.text
                          ),
                        )}
                      </span>
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </div>

        {(beyond || view?.truncated || editorErr) && (
          <footer className="cv-foot muted small-text">
            {editorErr && (
              <div className="cv-err" role="alert">
                Couldn't open the editor: {editorErr}
              </div>
            )}
            {/* "Beyond this file" is claimed only when the WHOLE file is shown
                (codeWindow.ts beyondFile): for a truncated one `total` counts
                only the shown portion and the cited line may exist past the
                cut. The truncation sentence already says what is missing. */}
            {beyond && `Line ${target.line} is beyond this file at ${short(view!.sha)}. `}
            {/* The limit comes from the response (FileView.max_bytes), never a
                copy of the number here: a literal in this footer is a claim about
                a backend constant the UI cannot see, and goes stale silently the
                moment either side changes. */}
            {view?.truncated &&
              `Large file — showing the first ${kb(view.max_bytes)}; open in your editor for the whole file.`}
          </footer>
        )}
      </div>
    </div>
  );
}
