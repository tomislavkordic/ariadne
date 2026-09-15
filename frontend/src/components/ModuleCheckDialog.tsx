import { useCallback, useEffect, useState } from "react";
import { CircleAlert, CircleCheck, ExternalLink, Info, RefreshCw, RotateCw, X } from "lucide-react";
import { useModal } from "../useModal";
import { OpenModuleFile, ValidateModules } from "../api";
import type { ModuleCheck } from "../types";

// Validation results for the custom module files (~/.clew/modules + this
// project's .clew/modules). The loader's honest response to a malformed custom
// spec is to skip it and log — so its author sees no card and no error. This
// dialog runs the same checks the loader and the engine apply (App.ValidateModules)
// and shows them per file: Problems are why a file will NOT load, Notes are true
// facts about a file that loads but may not do what the author expects.
export function ModuleCheckDialog({
  projectId,
  onReloadModules,
  onClose,
}: {
  projectId: string; // "" validates the global layer alone
  // ⌘K → Reload modules, offered here because a GLOBAL file that now parses
  // still needs the registry re-read before its card appears.
  onReloadModules?: () => void;
  onClose: () => void;
}) {
  const [checks, setChecks] = useState<ModuleCheck[] | null>(null);
  const [error, setError] = useState("");

  const run = useCallback(() => {
    setError("");
    ValidateModules(projectId)
      .then(setChecks)
      .catch((e) => setError(String(e)));
  }, [projectId]);
  // Wrapped, never `useEffect(run, …)`: React reads an effect's return value
  // as its cleanup (the one convention for every load-on-mount effect).
  useEffect(() => {
    run();
  }, [run]);

  const { ref, backdrop } = useModal({ onClose });
  const failing = checks?.filter((c) => !c.ok).length ?? 0;
  const hasGlobal = checks?.some((c) => c.layer === "global") ?? false;
  const base = (p: string) => p.split(/[\\/]/).pop() ?? p;
  // "Open" on a row: the backend accepts only a path the checker listed.
  const open = (path: string) => {
    setError("");
    OpenModuleFile(projectId, path).catch((e) => setError(String(e)));
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog prompt-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Custom module validation"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>Custom modules</h2>
          <button className="icon-btn" title="Re-check" onClick={run}>
            <RefreshCw size={13} />
          </button>
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text prompt-contract">
          Every TOML in <code>~/.clew/modules</code>
          {projectId && (
            <>
              {" "}
              and this repository&rsquo;s <code>.clew/modules</code>
            </>
          )}
          , checked the way the loader and the engine will read it: bounded read,
          parse, and a render of the prompt against placeholder data. A file with a
          problem is skipped by the app; notes are facts about a file that loads.
        </p>
        {error && <div className="error mcheck-error">{error}</div>}
        {checks === null && !error && (
          <div className="muted small-text">Checking…</div>
        )}
        {checks !== null && checks.length === 0 && (
          <div className="muted small-text side-empty">
            No custom module files found. ⌘K → <em>New custom module…</em>{" "}
            scaffolds one; <em>Edit module…</em> on any card copies a built-in
            into <code>~/.clew/modules</code> for you to change.
          </div>
        )}
        {checks !== null && checks.length > 0 && (
          <>
            <div className="muted small-text mono mcheck-summary">
              {checks.length} file{checks.length === 1 ? "" : "s"}
              {failing > 0 ? ` · ${failing} with problems` : " · all load"}
            </div>
            {/* What a fix needs after Re-check: the global layer is read at
                startup and on Reload modules; a repo file follows the next
                refresh on its own. */}
            <p className="muted small-text mcheck-note-line">
              After a fix, <strong>Re-check</strong> confirms the file parses.
              {hasGlobal
                ? " A file under ~/.clew/modules then needs Reload modules before its card appears; "
                : " "}
              a repository file shows on the next refresh.
              {hasGlobal && onReloadModules && (
                <>
                  {" "}
                  <button
                    className="link"
                    onClick={() => {
                      onReloadModules();
                      run();
                    }}
                  >
                    <RotateCw size={11} aria-hidden /> Reload modules now
                  </button>
                </>
              )}
            </p>
            <div className="mcheck-list">
              {checks.map((c) => (
                <div
                  key={c.file}
                  className={`mcheck-row${c.ok ? "" : " bad"}`}
                >
                  <div className="mcheck-head">
                    {c.ok ? (
                      <CircleCheck size={14} className="mcheck-ok" aria-label="Loads" />
                    ) : (
                      <CircleAlert size={14} className="mcheck-bad" aria-label="Skipped" />
                    )}
                    <span className="mcheck-file mono" title={c.file}>
                      {base(c.file)}
                    </span>
                    <span className={`mod-origin${c.layer === "project" ? " warn" : ""}`}>
                      {c.layer === "project" ? "from this repo" : "yours"}
                    </span>
                    {c.id && (
                      <span className="muted small-text mcheck-id">
                        {c.name ? `${c.name} · ` : ""}
                        <span className="mono">{c.id}</span>
                      </span>
                    )}
                    {/* A directory-level refusal has no file to open. */}
                    {c.file.endsWith(".toml") && (
                      <button
                        className="icon-btn mcheck-open"
                        title="Open this file in the editor"
                        aria-label={`Open ${base(c.file)} in the editor`}
                        onClick={() => open(c.file)}
                      >
                        <ExternalLink size={12} />
                      </button>
                    )}
                  </div>
                  {(c.problems ?? []).map((p, i) => (
                    <div key={`p${i}`} className="mcheck-item mcheck-problem">
                      <CircleAlert size={11} aria-hidden /> {p}
                    </div>
                  ))}
                  {(c.notes ?? []).map((n, i) => (
                    <div key={`n${i}`} className="mcheck-item mcheck-note muted">
                      <Info size={11} aria-hidden /> {n}
                    </div>
                  ))}
                </div>
              ))}
            </div>
          </>
        )}
      </div>
    </div>
  );
}
