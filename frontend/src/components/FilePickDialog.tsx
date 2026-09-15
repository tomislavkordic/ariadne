import { useEffect, useMemo, useState } from "react";
import { FileText, X } from "lucide-react";
import { useModal } from "../useModal";
import { indexFiles, matchIndexed } from "../fileMatch";
import { ListRepoFiles } from "../api";
import { useListSelection } from "../useListSelection";

const MAX_SHOWN = 60;

// Pick a tracked file, then run a file-scoped module on it. The file list comes
// from `git ls-files`; the input filters it (ranked — see fileMatch.ts) and
// Enter runs the SELECTED match, which is highlighted and arrow-navigable.
// Activation is a PAID agent run, so the row Enter will fire must be visible
// before the key is pressed — an invisible "top match" is a price on a guess —
// and the dialog says so in words, like the inputs form does.
//
// Deliberately says nothing about WHICH module runs: `file_param` is a capability
// any module can declare, so the caller supplies both the heading (`label`) and
// what to do with the path. Hardcoding "deep dive" here is how a card's picker
// would come to run deep-dive no matter whose card it is on. (Named for the
// overlay kind, filePick, for the same reason.)
export function FilePickDialog({
  projectId,
  label,
  hint,
  onPick,
  onClose,
}: {
  projectId: string;
  label: string;
  hint: string;
  onPick: (path: string) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const [files, setFiles] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  // A failed listing must not render as "No files match." — an empty picker is
  // a claim about the repository, and a rejection would fabricate it (the same
  // rule FileMentionsDialog and the palette's content search follow).
  const [loadError, setLoadError] = useState("");
  const [q, setQ] = useState("");

  useEffect(() => {
    let live = true;
    setLoading(true);
    setLoadError("");
    ListRepoFiles(projectId)
      .then((f) => live && setFiles(f ?? []))
      .catch((e) => live && setLoadError(String(e)))
      .finally(() => live && setLoading(false));
    return () => {
      live = false;
    };
  }, [projectId]);

  // Lowercased once per load, not once per keystroke (fileMatch.ts).
  const index = useMemo(() => indexFiles(files), [files]);
  const query = q.trim();
  const filtered = matchIndexed(index, query);
  const shown = filtered.slice(0, MAX_SHOWN);
  // Selection, clamping and scroll-into-view: useListSelection (shared with
  // the file-mentions dialog).
  const { setSel, cSel, listRef, onArrow } = useListSelection(shown.length, query);

  const pick = (path: string) => {
    onPick(path);
    onClose();
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog filepick-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={label}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>{label}</h2>
          <button className="icon-btn" title="Close (Esc)" aria-label="Close" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text">{hint}</p>

        <input
          className="explain-search"
          autoFocus
          placeholder="Filter files…"
          value={q}
          // Same semantics as the palette: focus stays here while arrows move
          // the selection, so the moving row is announced from the input's
          // activedescendant.
          role="combobox"
          aria-expanded={shown.length > 0}
          aria-controls="explain-list"
          aria-autocomplete="list"
          aria-activedescendant={
            shown.length > 0 ? `explain-opt-${cSel}` : undefined
          }
          onChange={(e) => setQ(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (onArrow(e)) return;
            if (e.key === "Enter" && shown[cSel]) {
              e.preventDefault();
              pick(shown[cSel]);
            }
          }}
        />
        {loadError ? (
          <div className="explain-count small-text error" role="alert">
            Couldn’t list the repository’s files: {loadError}
          </div>
        ) : (
          <div className="explain-count small-text muted">
            {loading
              ? "Loading…"
              : filtered.length > MAX_SHOWN
                ? `first ${MAX_SHOWN} of ${filtered.length} ${query ? "matching " : ""}tracked files`
                : `${filtered.length} tracked file${filtered.length === 1 ? "" : "s"}${query ? " match" : ""}`}
            {" · "}
            untracked files are not listed
          </div>
        )}

        <ul className="explain-list" id="explain-list" role="listbox" ref={listRef}>
          {shown.map((f, i) => (
            // presentation: a listbox may not own bare listitems — the option
            // role lives on the button one level down.
            <li key={f} role="presentation">
              <button
                id={`explain-opt-${i}`}
                role="option"
                aria-selected={i === cSel}
                data-i={i}
                className={`explain-file ${i === cSel ? "sel" : ""}`}
                onMouseMove={() => setSel(i)}
                onClick={() => pick(f)}
              >
                <FileText size={13} />
                <span className="explain-file-path">{f}</span>
              </button>
            </li>
          ))}
          {!loading && !loadError && shown.length === 0 && (
            <li className="explain-empty muted small-text" role="presentation">
              No files match.
            </li>
          )}
        </ul>
        <div className="pal-foot muted small-text">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> select
          </span>
          <span>
            <kbd>↵</kbd> run on the selected file — a paid agent run
          </span>
          <span>
            <kbd>esc</kbd> close
          </span>
        </div>
      </div>
    </div>
  );
}
