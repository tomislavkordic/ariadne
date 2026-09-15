import { useEffect, useState } from "react";
import { Check, Copy, Pencil, X } from "lucide-react";
import { useModal } from "../useModal";
import { ModulePrompt } from "../api";
import { originBadge } from "../moduleOrigin";
import { copyText } from "../copyText";
import type { ModuleSpec } from "../types";

// Read-only viewer for the prompt a module would run. This exists for the
// same reason the origin badges and the shadow gate do: the gate warns that a
// repo-supplied module's "report reflects the repository's instructions", and
// this is where those instructions become readable before any money is spent.
// The prompt is fetched on open through App.ModulePrompt — the project-aware
// resolver the ENGINE uses — so for a shadowed module this shows the repo's
// prompt, never the built-in it displaced.
export function PromptDialog({
  module: m,
  projectId,
  onEdit,
  onClose,
}: {
  module: ModuleSpec;
  projectId: string;
  // "Edit module…" — the card menu's own action, offered here because this is
  // where a reader decides the prompt needs changing (App.EditModule).
  onEdit: (m: ModuleSpec) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const [prompt, setPrompt] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState<"" | "ok" | "fail">("");

  // `live` guards a slow response: OverlayHost keys this dialog by module, but
  // a fetch that outlives its instance must still not set state on it.
  useEffect(() => {
    let live = true;
    setPrompt(null);
    setError("");
    ModulePrompt(projectId, m.id)
      .then((t) => live && setPrompt(t))
      .catch((e) => live && setError(String(e)));
    return () => {
      live = false;
    };
  }, [projectId, m.id]);

  const copyPrompt = () => {
    if (prompt === null) return;
    void copyText(prompt.trim()).then((ok) => {
      setCopied(ok ? "ok" : "fail");
      setTimeout(() => setCopied(""), 1500);
    });
  };

  const badge = originBadge(m);
  // The declared contract as the Dry run dialog lays it out — tools, outputs,
  // feeds, params — so the two read alike; here from the spec (declared),
  // there from the run (resolved).
  const tools = (m.allowed_tools ?? []).join(", ") || "Read, Grep, Glob";
  const outputs = m.reports?.length
    ? m.reports.map((r) => `${r.id} (${r.kind})`).join(", ")
    : `${m.id} (${m.kind})`;
  const params = (m.params ?? [])
    .map((p) => `${p.name}${p.required ? " (required)" : ""}`)
    .join(" · ");

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog prompt-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={`Prompt of ${m.name}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>{m.name}</h2>
          {badge && (
            <span
              className={`mod-origin${badge.warn ? " warn" : ""}`}
              title={badge.title}
            >
              {badge.label}
            </span>
          )}
          <button
            className="icon-btn"
            title={copied === "fail" ? "Couldn't copy — clipboard unavailable" : "Copy prompt"}
            aria-label="Copy prompt"
            disabled={prompt === null}
            onClick={copyPrompt}
          >
            {copied === "ok" ? <Check size={14} /> : <Copy size={14} />}
          </button>
          <button
            className="icon-btn"
            title="Edit module… (a built-in is copied to ~/.clew/modules first)"
            aria-label="Edit module"
            onClick={() => {
              onClose();
              onEdit(m);
            }}
          >
            <Pencil size={14} />
          </button>
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        {/* The contract around the prompt — what the agent may do while
            following it. Values come from the loaded spec, clamps applied. */}
        <dl className="fact-list mono small-text">
          <dt>Tools</dt>
          <dd>{tools}</dd>
          <dt>Outputs</dt>
          <dd>{outputs}</dd>
          <dt>Feeds</dt>
          <dd>{m.feeds?.length ? m.feeds.join(", ") : "none"}</dd>
          {params && (
            <>
              <dt>Params</dt>
              <dd>{params}</dd>
            </>
          )}
        </dl>
        {/* {{.Params.x}} / {{.Feeds.x}} placeholders are filled by the engine at
            run time; shown raw here on purpose — this is the template on disk.
            Focusable so the keyboard can scroll it: the Close button is not
            its scroll ancestor. */}
        {error ? (
          <p className="error">{error}</p>
        ) : prompt === null ? (
          <p className="muted small-text">Loading…</p>
        ) : (
          <pre className="prompt-pre" tabIndex={0} aria-label="Prompt template">
            {prompt.trim()}
          </pre>
        )}
        {/* Half of what the agent reads is not this file: the engine prepends
            the shared system prompt (the data-vs-instructions boundary and the
            grounding rules). Said here so this viewer never passes for the
            whole conversation; Dry run shows both, with the feeds filled in. */}
        <p className="muted small-text prompt-contract">
          The agent also receives Ariadne&rsquo;s shared system prompt and the
          feeds this template names. <strong>Dry run…</strong> on the card shows
          the complete, filled-in prompt a run would send.
        </p>
      </div>
    </div>
  );
}
