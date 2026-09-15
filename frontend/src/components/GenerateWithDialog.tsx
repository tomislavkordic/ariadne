import { isExperimentalAgent } from "../experimental";
import { useEffect, useRef, useState } from "react";
import { Play, X } from "lucide-react";
import { useModal } from "../useModal";
import { menuKeyNav } from "../menuKeyNav";
import { AgentAvailability, GetSettings } from "../api";
import type { ModuleSpec } from "../types";

// "Generate with…" (the card menu; the card's own action is "Generate"): pick
// the agent for ONE run of a module. A dialog rather than a menu entry per
// agent so the card menu stays the same length however many adapters a build
// registers. Picking the default is allowed and is simply a normal run — the
// reserved `agent` option is only sent for a non-default pick (app.tsx decides
// that, not this view).
//
// Each row says what the pick would do: the model pinned for that agent (or
// the CLI's default), and whether its CLI resolves on this machine — an
// unavailable agent is disabled with the reason, instead of the pick failing
// after the dialog has closed. Both facts are fetched on open; while they are
// loading the rows stay enabled, because the enqueue path re-checks
// availability and refuses audibly, so this check is a courtesy, not the gate.
export function GenerateWithDialog({
  module: m,
  agents,
  defaultAgent,
  onPick,
  onClose,
}: {
  module: ModuleSpec;
  agents: string[];
  defaultAgent: string;
  onPick: (agentId: string) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const [models, setModels] = useState<Record<string, string> | null>(null);
  // Initial focus lands on the default row through `autoFocus` (below): the
  // focus trap leaves a dialog alone when focus is already inside it, so the
  // arrow keys have a row to move from (menuKeyNav listens on the list). Then
  // availability lands: if the focused row just became disabled (the default
  // agent's CLI is missing), or no row had autoFocus (default unknown or
  // already known-off), focus goes to the first ENABLED row — a disabled
  // focused element drops focus to <body>, outside the trap.
  const listRef = useRef<HTMLDivElement>(null);
  const [available, setAvailable] = useState<Record<string, boolean> | null>(null);
  useEffect(() => {
    const list = listRef.current;
    if (!list) return;
    const active = document.activeElement as HTMLElement | null;
    const onEnabledRow =
      !!active && list.contains(active) && active.matches('[role="menuitem"]:not(:disabled)');
    if (onEnabledRow) return;
    list.querySelector<HTMLButtonElement>('[role="menuitem"]:not(:disabled)')?.focus();
  }, [available]);
  useEffect(() => {
    let live = true;
    GetSettings()
      .then((s) => live && setModels(s.agent_models ?? {}))
      .catch(() => live && setModels({}));
    // Resolver-only (App.AgentAvailability): the Settings tab's DetectAgents
    // also probes versions under a 3s ceiling, too slow for a click.
    AgentAvailability()
      .then((a) => live && setAvailable(a))
      .catch(() => live && setAvailable(null));
    return () => {
      live = false;
    };
  }, []);

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog generatewith-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={`Generate ${m.name} with an agent`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>Generate {m.name} with…</h2>
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text prompt-contract">
          One paid run on the agent you pick; the default (Settings → Agents)
          stays as it is. Each agent runs the model pinned for it under
          Settings → Agents, or its CLI&rsquo;s default.
        </p>
        {/* role="menu" + menuKeyNav: Up/Down move between rows like the
            shell's other menus; Tab still works. */}
        <div className="generatewith-list" role="menu" onKeyDown={menuKeyNav} ref={listRef}>
          {agents.map((id) => {
            const off = available !== null && available[id] === false;
            const model = models === null ? "" : models[id] || "CLI default model";
            return (
              <button
                key={id}
                className="generatewith-row"
                role="menuitem"
                data-default={id === defaultAgent ? "1" : undefined}
                autoFocus={id === defaultAgent && !off}
                disabled={off}
                title={
                  off
                    ? `The ${id} CLI was not found on this machine — Settings → Agents shows what detection found`
                    : undefined
                }
                onClick={() => onPick(id)}
              >
                <Play size={13} aria-hidden />
                <span className="generatewith-agent">
                  <span className="mono">
                    {id}
                    {isExperimentalAgent(id) && (
                      <span
                        className="experimental-tag"
                        title="Experimental adapter — exercised far less than Claude Code; no turn ceiling, tokens but no dollars"
                      >
                        experimental
                      </span>
                    )}
                  </span>
                  <span className="muted small-text">
                    {off ? "CLI not found" : model}
                  </span>
                </span>
                {id === defaultAgent && (
                  <span className="generatewith-default" title="The default agent (Settings → Agents)">
                    default
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
