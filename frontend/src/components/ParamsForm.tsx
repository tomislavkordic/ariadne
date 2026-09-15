import { useState } from "react";
import { X } from "lucide-react";
import type { ModuleSpec } from "../types";
import { useModal } from "../useModal";
import { Select } from "./Select";

// The inputs form for any module that declares params. `initial` prefills the
// last-used values for this module (plus a just-picked file path, which wins);
// `recent` offers a datalist of prior values. The form says what submitting
// will do — a paid run, a paid run on another agent, or a free preview —
// because the three entry points (Generate, Generate with…, Dry run…) all
// pass through it and the button is the last thing pressed before money.
export function ParamsForm({
  module: m,
  initial,
  recent,
  intent = "run",
  agent,
  onSubmit,
  onCancel,
}: {
  module: ModuleSpec;
  initial?: Record<string, string>;
  recent?: Record<string, string[]>;
  // "dryRun": the submit assembles a preview instead of enqueueing.
  intent?: "run" | "dryRun";
  // The reserved per-run agent choice, when the form was opened from
  // Generate with… — named on the button so the pick is visible at the click.
  agent?: string;
  onSubmit: (vals: Record<string, string>) => void;
  onCancel: () => void;
}) {
  const params = m.params ?? [];
  const [vals, setVals] = useState<Record<string, string>>(
    Object.fromEntries(
      params.map((p) => {
        const remembered = initial?.[p.name];
        // A remembered select value the spec no longer offers (a custom module
        // edited, a built-in updated) must not be seeded: the engine refuses
        // it at run time anyway, and the form should not offer a run it knows
        // will be refused. Fall back to the default, else empty.
        const usable =
          p.type === "select" && remembered && !(p.options ?? []).includes(remembered)
            ? undefined
            : remembered;
        return [p.name, usable ?? p.default ?? ""];
      }),
    ),
  );
  const set = (k: string, v: string) => setVals((x) => ({ ...x, [k]: v }));
  const missing = params
    .filter((p) => p.required && !vals[p.name]?.trim())
    .map((p) => p.label || p.name);
  const ready = missing.length === 0;
  // Escape cancels, like every other dialog. The app-shell's bare-Escape
  // handler deliberately bails while an .overlay is up (it would close the
  // report *behind* this form), so without the hook's Escape listener the key
  // would do nothing here.
  const { ref: dialogRef, backdrop } = useModal({ onClose: onCancel });

  const submit = () => ready && onSubmit(vals);
  const title = intent === "dryRun" ? `Dry run — ${m.name}` : m.name;
  const action =
    intent === "dryRun" ? "Preview" : agent ? `Generate with ${agent}` : "Generate";
  const placeholderFor = (name: string, type: string | undefined) =>
    m.file_param === name
      ? "a path in the repository, e.g. src/main.go"
      : type === "ref"
        ? "branch, tag, SHA, @last-report…"
        : "";

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={`${title} options`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>{title}</h2>
          <button className="icon-btn" title="Close (Esc)" aria-label="Cancel" onClick={onCancel}>
            <X size={14} />
          </button>
        </div>
        {params.map((p, i) => {
          const listId = `recent-${m.id}-${p.name}`;
          const opts = recent?.[p.name] ?? [];
          return (
            <label key={p.name} className="field">
              <span id={`param-lbl-${m.id}-${p.name}`}>
                {p.label || p.name}
                {p.required && (
                  <span className="req" title="Required" aria-hidden>
                    {" "}*
                  </span>
                )}
              </span>
              {p.type === "select" ? (
                <Select
                  autoFocus={i === 0}
                  ariaLabelledBy={`param-lbl-${m.id}-${p.name}`}
                  value={vals[p.name]}
                  options={(p.options ?? []).map((o) => ({ value: o }))}
                  onChange={(v) => set(p.name, v)}
                />
              ) : (
                <>
                  <input
                    autoFocus={i === 0}
                    value={vals[p.name]}
                    aria-required={p.required || undefined}
                    list={opts.length ? listId : undefined}
                    placeholder={placeholderFor(p.name, p.type)}
                    onChange={(e) => set(p.name, e.currentTarget.value)}
                    // Enter submits — but not on a field with a recents
                    // datalist: committing a datalist suggestion delivers the
                    // same Enter keydown to the input, and a run is PAID, so
                    // picking a remembered value must never double as firing
                    // the run. Those fields submit via the action button.
                    onKeyDown={
                      opts.length
                        ? undefined
                        : (e) => {
                            if (e.key === "Enter") submit();
                          }
                    }
                  />
                  {opts.length > 0 && (
                    <datalist id={listId}>
                      {opts.map((o) => (
                        <option key={o} value={o} />
                      ))}
                    </datalist>
                  )}
                </>
              )}
            </label>
          );
        })}
        {/* One hint for all ref fields (change-digest has two — repeating it per
            field would double the noise for zero information). This is the only
            user-facing home the sentinel list has: resolveParams is where the
            truth lives, and a module user can't be sent to read that. */}
        {params.some((p) => p.type === "ref") && (
          <p className="muted small-text param-hint">
            Ref fields take any git ref — a branch, tag, SHA, or{" "}
            <code>HEAD~3</code> — plus <code>@last-report</code> (the commit
            your newest stored report was generated at; the repo&apos;s first
            commit if none) and <code>@worktree</code> (your uncommitted
            changes — meaningful as &ldquo;To&rdquo; only).
          </p>
        )}
        {intent === "run" && (
          <p className="muted small-text param-hint">
            {agent
              ? `Starts one paid run on ${agent}; the default agent stays as it is.`
              : "Starts a paid run."}
          </p>
        )}
        <div className="dialog-actions">
          <button onClick={onCancel}>Cancel</button>
          {/* Wrapper carries the "why disabled" tooltip: a native title on a
              disabled button doesn't fire hover (esp. WKWebView), so the
              disabled button is pointer-events:none and hover falls through
              to this span — the same pattern the sidebar's review button uses. */}
          <span
            className="gen-wrap"
            title={
              ready
                ? undefined
                : `Required: ${missing.join(" · ")}`
            }
          >
            <button className="primary" disabled={!ready} onClick={submit}>
              {action}
            </button>
          </span>
        </div>
      </div>
    </div>
  );
}
