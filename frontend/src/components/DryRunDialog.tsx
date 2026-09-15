import { isExperimentalAgent } from "../experimental";
import { useEffect, useState } from "react";
import { Copy, FlaskConical, Play, X } from "lucide-react";
import { useModal } from "../useModal";
import { DryRunModule } from "../api";
import { originBadge } from "../moduleOrigin";
import { copyText } from "../copyText";
import { Select } from "./Select";
import type { DryRun, ModuleSpec } from "../types";

// Dry run: what a run of this module WOULD send, assembled by the engine's own
// prepare step (prepare.go) and stopped before the agent — HEAD, the resolved
// params, every feed with its size, the exact prompt. It costs git work only:
// no agent, no money, no report. This is where a custom module's author sees
// the feeds actually land in the template, and where anyone can see how much
// the agent is about to read before paying for it.
//
// The facts up top are the run's own, not a re-derivation: agent, model and
// tools are what Enqueue would use right now, so the preview can only drift
// from a run if the engine drifts from itself. (The turn budget is a global
// setting, so the preview does not repeat it; DryRun.MaxTurns still arrives
// and is deliberately not shown.)
export function DryRunDialog({
  projectId,
  module: m,
  params,
  agent,
  agents,
  defaultAgent,
  onAgent,
  onRun,
  onClose,
}: {
  projectId: string;
  module: ModuleSpec;
  // The run options exactly as the run would receive them (a filled inputs
  // form, or nothing for a param-free module) — plus the reserved per-run
  // agent choice, carried separately so the reserved key never lands in the
  // remembered params.
  params: Record<string, string>;
  agent?: string;
  // "Generate with…" inside the preview: every registered agent and the default.
  // Changing the pick re-assembles the preview for that agent (its model
  // pin shows in the Agent row) and is what Run it then uses.
  agents: string[];
  defaultAgent: string;
  onAgent: (agentId: string) => void;
  onRun: (m: ModuleSpec, params: Record<string, string>, agent?: string) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const [dry, setDry] = useState<DryRun | null>(null);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let live = true;
    setDry(null);
    setError("");
    DryRunModule(projectId, m.id, agent ? { ...params, agent } : params)
      .then((d) => live && setDry(d))
      .catch((e) => live && setError(String(e)));
    return () => {
      live = false;
    };
  }, [projectId, m.id, params, agent]);

  const badge = originBadge(m);
  const kb = (n: number) =>
    n >= 1024 * 1024
      ? `${(n / 1024 / 1024).toFixed(2)} MiB`
      : n >= 1024
        ? `${(n / 1024).toFixed(1)} KiB`
        : `${n} B`;
  // The shared clipboard path (copyText.ts): the async API, then the
  // selection route where it is absent or refused.
  const copy = () => {
    if (!dry) return;
    void copyText(dry.prompt).then((ok) => {
      if (!ok) {
        setError("Couldn't copy to the clipboard.");
        return;
      }
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    });
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog prompt-dialog dry-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={`Dry run of ${m.name}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <FlaskConical size={16} aria-hidden />
          <h2>Dry run — {m.name}</h2>
          {badge && (
            <span
              className={`mod-origin${badge.warn ? " warn" : ""}`}
              title={badge.title}
            >
              {badge.label}
            </span>
          )}
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text prompt-contract">
          Assembled exactly as a run would — HEAD, params, feeds and the rendered
          prompt — then stopped. Nothing was sent to an agent; this cost only git
          work.
        </p>
        {error && <p className="error small-text">{error}</p>}
        {!error && dry === null && (
          <p className="muted small-text">
            Assembling… Feeds are read from git, so a wide <code>diff</code>{" "}
            range on a large repository can take a moment (up to two minutes
            before it gives up). Esc closes this; the assembly finishes on its
            own and is discarded.
          </p>
        )}
        {dry && (
          <>
            <dl className="fact-list mono small-text">
              <dt id="dry-agent-label">Agent</dt>
              <dd>
                {agents.length > 1 ? (
                  <Select
                    value={agent || defaultAgent}
                    ariaLabelledBy="dry-agent-label"
                    options={agents.map((id) => ({
                      value: id,
                      label:
                        id +
                        (id === defaultAgent ? " (default)" : "") +
                        (isExperimentalAgent(id) ? " — experimental" : ""),
                    }))}
                    onChange={onAgent}
                    title="Generate with…"
                  />
                ) : (
                  <span className="dry-agent-name">{dry.agent}</span>
                )}
                {dry.model ? `· ${dry.model}` : "· CLI default model"}
              </dd>
              <dt>Tools</dt>
              <dd>{dry.tools.join(", ")}</dd>
              <dt>HEAD</dt>
              <dd>
                {dry.head_sha.slice(0, 7)}
                {dry.dirty && (
                  <span className="warn"> · working tree not confirmed clean</span>
                )}
              </dd>
              <dt>Outputs</dt>
              <dd>{dry.reports.join(", ")}</dd>
              {Object.keys(dry.params).length > 0 && (
                <>
                  <dt>Params</dt>
                  <dd>
                    {Object.entries(dry.params)
                      .map(([k, v]) =>
                        dry.refs[k] && dry.refs[k] !== v
                          ? `${k} = ${dry.refs[k]} (${v.slice(0, 7)})`
                          : `${k} = ${v}`,
                      )
                      .join(" · ")}
                  </dd>
                </>
              )}
              <dt>Feeds</dt>
              <dd>
                {dry.feeds.length === 0
                  ? "none"
                  : dry.feeds.map((f) => `${f.name} ${kb(f.bytes)}`).join(" · ")}
              </dd>
              <dt>Prompt</dt>
              <dd>
                {kb(dry.prompt_bytes)} · assembled in {dry.elapsed_ms} ms
              </dd>
            </dl>
            <details className="dry-system small-text">
              <summary className="muted">System prompt (shared by every module)</summary>
              <pre className="prompt-pre dry-system-pre">{dry.system_prompt.trim()}</pre>
            </details>
            <pre className="prompt-pre">{dry.prompt.trim()}</pre>
            <div className="set-actions dry-actions">
              <button className="small" onClick={copy}>
                <Copy size={12} /> {copied ? "Copied" : "Copy prompt"}
              </button>
              <button
                className="primary small"
                title="Start the real run — a paid agent run — with exactly these inputs, on the agent shown above"
                onClick={() => onRun(m, params, agent)}
              >
                <Play size={12} /> Run it
              </button>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
