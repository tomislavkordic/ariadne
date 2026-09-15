import {
  ArrowRight,
  Check,
  Circle,
  LoaderCircle,
  Pause,
  Sparkles,
  TriangleAlert,
} from "lucide-react";
import { Elapsed } from "./Elapsed";

// "failed": the newest recorded run did not finish and no report exists —
// the card's failure marker, shown here too so a step does not silently fall
// back to "pending". "parked": at the turn ceiling, waiting for Resume, which
// lives on the module card and in the activity panel (docs/invariants/14).
export type StarterStatus =
  | "pending"
  | "running"
  | "parked"
  | "failed"
  | "ready"
  | "read";

export interface StarterStep {
  id: string; // module id
  name: string;
  description: string;
  status: StarterStatus;
  reportId?: string; // set once generated (the latest report for this module)
  startedAt?: number; // run:started epoch ms while running
  failure?: string; // the failure marker's tooltip while failed
}

const STATUS_TEXT: Record<StarterStatus, string> = {
  pending: "Not generated yet",
  running: "Generating",
  parked: "Parked at the turn limit — waiting for Resume",
  failed: "Last run did not finish",
  ready: "Generated — not read yet",
  read: "Read",
};

// The guided first run: one click generates the "Start here" starter set
// (overview, tour, run/debug) for a fresh project, and a lightweight checklist
// tracks how far through reading it you are. Shown in place of the empty state
// until every starter report has been opened (or the guide is dismissed).
export function FirstRunGuide({
  steps,
  onGenerate,
  onOpen,
  onCancel,
  onDismiss,
}: {
  steps: StarterStep[];
  onGenerate: () => void;
  onOpen: (reportId: string) => void;
  // Cancel a running step's run — the card's own Cancel.
  onCancel: (moduleId: string) => void;
  onDismiss: () => void;
}) {
  const total = steps.length;
  const readCount = steps.filter((s) => s.status === "read").length;
  // A failed step is generated again by the same button as a pending one.
  const anyPending = steps.some((s) => s.status === "pending" || s.status === "failed");
  const pendingCount = steps.filter((s) => s.status === "pending" || s.status === "failed").length;
  const anyRunning = steps.some((s) => s.status === "running");
  const anyStarted = steps.some((s) => s.status !== "pending");
  const pct = total ? Math.round((readCount / total) * 100) : 0;

  return (
    <div className="firstrun">
      <div className="firstrun-card">
        <div className="firstrun-head">
          <span className="firstrun-spark" aria-hidden>
            <Sparkles size={20} />
          </span>
          <div className="firstrun-head-text">
            <h2>Getting started</h2>
            <p className="muted small-text">
              Generate the starter set — a high-level overview, a guided tour of
              the code, and how to run, debug &amp; test it — then read through
              them in order. Each is a paid agent run, read-only against the
              repository.
            </p>
          </div>
        </div>

        <div
          className="firstrun-progress"
          role="progressbar"
          aria-label="Starter reports read"
          aria-valuenow={readCount}
          aria-valuemin={0}
          aria-valuemax={total}
          aria-valuetext={`${readCount} of ${total} read`}
        >
          <div className="firstrun-bar">
            <div className="firstrun-bar-fill" style={{ width: `${pct}%` }} />
          </div>
          <span className="firstrun-count">
            {readCount} of {total} read
          </span>
        </div>

        <ol className="firstrun-steps">
          {steps.map((s, i) => (
            <li key={s.id} className={`firstrun-step is-${s.status}`}>
              {/* The icon names its state for assistive tech; the visible
                  text below carries the same word where it matters. */}
              <span
                className="firstrun-icon"
                role="img"
                aria-label={STATUS_TEXT[s.status]}
                title={s.status === "failed" ? s.failure ?? STATUS_TEXT.failed : STATUS_TEXT[s.status]}
              >
                {s.status === "read" ? (
                  <Check size={15} />
                ) : s.status === "running" ? (
                  <LoaderCircle size={15} className="firstrun-spin" />
                ) : s.status === "parked" ? (
                  <Pause size={15} />
                ) : s.status === "failed" ? (
                  <TriangleAlert size={15} />
                ) : s.status === "ready" ? (
                  <Circle size={15} />
                ) : (
                  <span className="firstrun-num">{i + 1}</span>
                )}
              </span>
              <span className="firstrun-step-text">
                <span className="firstrun-step-name">{s.name}</span>
                <span className="firstrun-step-desc muted small-text">
                  {s.status === "failed"
                    ? "Last run did not finish — see the activity log; Generate runs it again."
                    : s.status === "parked"
                      ? "Parked at the turn limit — Resume or Cancel on its module card or in the activity panel."
                      : s.description}
                </span>
              </span>
              {(s.status === "ready" || s.status === "read") && s.reportId ? (
                <button
                  className="firstrun-open"
                  onClick={() => onOpen(s.reportId!)}
                >
                  {s.status === "read" ? "Re-open" : "Read"}
                  <ArrowRight size={13} />
                </button>
              ) : s.status === "running" ? (
                <span className="firstrun-generating muted small-text mono">
                  {s.startedAt != null ? <Elapsed since={s.startedAt} /> : "queued"}
                  <button
                    className="link firstrun-cancel"
                    onClick={() => onCancel(s.id)}
                    title="Cancel this run"
                  >
                    Cancel
                  </button>
                </span>
              ) : null}
            </li>
          ))}
        </ol>

        <div className="firstrun-actions">
          {anyPending ? (
            <button
              className="primary"
              onClick={onGenerate}
              title={`${pendingCount} paid agent run${pendingCount === 1 ? "" : "s"}, read-only against the repository`}
            >
              <Sparkles size={14} />
              {anyStarted ? "Generate the rest" : "Generate starter set"}
            </button>
          ) : anyRunning ? (
            <span className="muted small-text">
              Generating — each step gets a Read button as its report lands.
            </span>
          ) : null}
          <button className="firstrun-dismiss" onClick={onDismiss}>
            Dismiss
          </button>
        </div>
      </div>
    </div>
  );
}
