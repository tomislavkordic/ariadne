import { useMemo, useState } from "react";
import {
  ArrowRight,
  ChevronDown,
  ChevronRight,
  CircleCheck,
  CircleDashed,
  CircleHelp,
  Pause,
  Download,
  Gauge,
  LoaderCircle,
  Play,
  RefreshCw,
  TriangleAlert,
  X,
  type LucideIcon,
} from "lucide-react";
import type { ModuleSpec, ReportMeta } from "../types";
import { ago } from "../ago";
import {
  formatDuration,
  formatTokens,
  tokensTooltip,
  totalUsage,
} from "../usage";
import {
  bulkStaleIds,
  healthRows,
  rowActions,
  type Health,
  type HealthRowData,
} from "../dashboardHealth";

// One parked run of a module, as the shell lists them (myParked in app.tsx —
// the same shape the sidebar card and the activity panel's chips consume).
export interface ParkedRun {
  runId: string;
  budget: number;
  message: string;
}

const STATUS: Record<Health, { label: string; Icon: LucideIcon }> = {
  current: { label: "Current", Icon: CircleCheck },
  stale: { label: "Predates HEAD", Icon: TriangleAlert },
  missing: { label: "Not run", Icon: CircleDashed },
  running: { label: "Running", Icon: LoaderCircle },
  // Parked at the turn ceiling: nothing is executing until Resume is clicked
  // (docs/invariants/14), so this must never read as "Running".
  parked: { label: "Parked — Resume to continue", Icon: Pause },
  // The staleness check failed or has not answered: neither current nor stale,
  // and never rendered as the reassuring one (docs/invariants/18).
  unknown: { label: "Freshness unverified", Icon: CircleHelp },
};

// Project knowledge-health dashboard: one row per enabled module, grouped by
// STATUS (see the note above the sections), showing whether each has a report, whether that report predates HEAD
// (stale), when it last ran, and its cost — with per-row generate/open/regenerate
// and a "regenerate all stale" bulk action. Rendered as the project home when no
// report is open (after the first-run guide). Pure view over state app.tsx
// already holds (modules, reports, staleness, read marks, pending runs).
export function HealthDashboard({
  modules,
  reports,
  showCost,
  staleShas,
  unverifiedShas,
  behind,
  readReports,
  pending,
  parked,
  onOpen,
  onRun,
  onCancel,
  onResumeParked,
  onCancelParked,
  onRunStale,
  onExportHandbook,
  reportsError = "",
  onRetry,
}: {
  modules: ModuleSpec[];
  reports: ReportMeta[];
  // Set when the report listing FAILED. The dashboard then shows the failure
  // and a Retry instead of rows: with `reports` empty every module would read
  // "not run" and the head would offer to generate all of them — an unreadable
  // store is unknown, not empty (docs/invariants/18).
  reportsError?: string;
  onRetry?: () => void;
  // Whether dollar figures render (Settings → Activity); tokens always do.
  showCost: boolean;
  // null while staleness is unknown (check failed / not yet answered) — the
  // dashboard then says "freshness unverified", never "current".
  staleShas: string[] | null;
  // Runs git could not date (a failure, not a verdict): their rows read
  // "Freshness unverified" and stay out of the bulk regenerate.
  unverifiedShas: string[];
  behind: number;
  readReports: Set<string>;
  pending: Record<string, string>;
  // module id → its parked runs; a pending module with a park is "parked", not
  // "running", and its row offers the park's Resume/Cancel (rowActions).
  parked: Record<string, ParkedRun[] | undefined>;
  onOpen: (reportId: string) => void;
  onRun: (moduleId: string) => void;
  // Cancel the module's executing run (the sidebar card's own Cancel).
  onCancel: (m: ModuleSpec) => void;
  // The park's two ways out — the same handler pair the card and the panel use.
  onResumeParked: (runId: string) => void;
  onCancelParked: (runId: string) => void;
  onRunStale: (moduleIds: string[]) => void;
  onExportHandbook: () => void;
}) {
  const rows = useMemo<HealthRowData[]>(
    () => healthRows(modules, reports, staleShas, pending, readReports, parked, unverifiedShas),
    [modules, reports, staleShas, pending, readReports, parked, unverifiedShas],
  );

  const [showCurrent, setShowCurrent] = useState(false);

  // Organize by STATUS (what needs doing), not by category: the sidebar Modules
  // tab already groups the full catalog by category, so re-listing every module
  // here would just read as a confusing duplicate. The dashboard's job is triage —
  // surface stale + not-yet-generated modules and summarize the healthy majority
  // rather than enumerate it (up-to-date rows collapse behind a toggle).
  const runningRows = rows.filter((r) => r.health === "running");
  const parkedRows = rows.filter((r) => r.health === "parked");
  const staleRows = rows.filter((r) => r.health === "stale");
  const missingRows = rows.filter((r) => r.health === "missing");
  const currentRows = rows.filter((r) => r.health === "current");
  const unknownRows = rows.filter((r) => r.health === "unknown");

  const generated = rows.filter((r) => r.latest).length;
  // Memoized for the same reason the sidebar memoizes it: totalUsage is a full
  // pass over every stored report, and this component re-renders on every
  // run event and pref change — an inline call would re-sum the whole
  // knowledge base each time for a figure that only changes when `reports` does.
  const usage = useMemo(() => totalUsage(reports), [reports]);
  // Modules the "Regenerate stale" button can auto-run (stale + no form); ones
  // with params (change-digest, deep-dive) are excluded — see bulkStaleIds.
  // Memoized for a stable array identity rather than for cost (this one is a pass
  // over the module rows, not the reports), so the tick doesn't hand the confirm
  // callback a fresh list each second.
  const bulkStale = useMemo(() => bulkStaleIds(rows), [rows]);
  // Stale modules the bulk action cannot run for you: they open an inputs form.
  const manualStale = staleRows.filter((r) => r.opensForm).map((r) => r.module.name);
  // "All current" is a claim, so it needs the staleness check to have ANSWERED:
  // with unknown rows present the honest summary is the unverified section.
  const allClear =
    rows.length > 0 &&
    !staleRows.length &&
    !missingRows.length &&
    !runningRows.length &&
    !parkedRows.length &&
    !unknownRows.length;

  const rowEl = (r: HealthRowData) => (
    <HealthRow
      showCost={showCost}
      key={r.module.id}
      row={r}
      parkedRuns={parked[r.module.id] ?? []}
      onOpen={onOpen}
      onRun={onRun}
      onCancel={onCancel}
      onResumeParked={onResumeParked}
      onCancelParked={onCancelParked}
    />
  );
  const section = (title: string, secRows: HealthRowData[]) => (
    <section className="health-group">
      <h3 className="health-cat">{title}</h3>
      <div className="health-rows">{secRows.map(rowEl)}</div>
    </section>
  );

  if (reportsError) {
    return (
      <div className="health">
        <div className="health-head">
          <div className="health-head-main">
            <span className="health-icon" aria-hidden>
              <Gauge size={20} />
            </span>
            <div className="health-head-text">
              <h2>Knowledge health</h2>
              <p className="muted small-text" role="status">
                Stored reports couldn't be read, so nothing here can be counted or offered — the
                knowledge base is unknown, not empty.
              </p>
            </div>
          </div>
          {onRetry && (
            <div className="health-head-actions">
              <button onClick={onRetry} title="Read the report store again">
                Retry
              </button>
            </div>
          )}
        </div>
        <p className="health-empty" title={reportsError}>
          {reportsError}
        </p>
      </div>
    );
  }
  return (
    <div className="health">
      <div className="health-head">
        {/* Icon + text are one flex item, so a wrap moves the ACTIONS under
            them rather than stranding the icon on a line of its own. */}
        <div className="health-head-main">
        <span className="health-icon" aria-hidden>
          <Gauge size={20} />
        </span>
        <div className="health-head-text">
          <h2>Knowledge health</h2>
          <p className="muted small-text">
            {generated} of {rows.length} modules generated
            {staleRows.length > 0 && (
              <>
                {" · "}
                <strong>{staleRows.length} predate HEAD</strong>
              </>
            )}
            {missingRows.length > 0 && (
              <>
                {" · "}
                {missingRows.length} not run
              </>
            )}
            {behind > 0 && (
              <>
                {" · "}
                {behind} commit{behind === 1 ? "" : "s"} behind
              </>
            )}
            {/* Totals cover the reports still stored: retention prunes old runs,
                and their spend goes with them — so this is what the knowledge
                you have cost, not an all-time bill. Each figure is hidden when
                unreported (an agent that reports no money leaves cost at 0)
                rather than shown as $0.00. */}
            {showCost && usage.costUSD > 0 && (
              <span title={`Across the ${usage.priced} stored report(s) that reported a cost. Pruned runs are not included. API-rate equivalent — on subscription auth, a consumption meter, not a bill.`}>
                {" · "}${usage.costUSD.toFixed(2)} spent
              </span>
            )}
            {usage.tokensTotal > 0 && (
              <span title={tokensTooltip(usage)}>
                {" · "}
                {formatTokens(usage.tokensTotal)} tokens
              </span>
            )}
            {usage.durationMS > 0 && (
              <span title="Total agent time across the stored runs">
                {" · "}
                {formatDuration(usage.durationMS)} of agent time
              </span>
            )}
          </p>
        </div>
        </div>
        <div className="health-head-actions">
          {generated > 0 && (
            <button
              className="health-export"
              onClick={onExportHandbook}
              title="Bundle the latest run of each report into one handbook (HTML or PDF)"
            >
              <Download size={14} />
              Export handbook
            </button>
          )}
          {bulkStale.length > 0 && (
            <button
              className="primary health-regen-all"
              onClick={() => onRunStale(bulkStale)}
              title={
                manualStale.length > 0
                  ? `${bulkStale.length} paid agent runs. Also stale but needing inputs — regenerate individually: ${manualStale.join(", ")}`
                  : `Regenerate every report that predates HEAD — ${bulkStale.length} paid agent runs`
              }
            >
              <RefreshCw size={14} />
              Regenerate stale ({bulkStale.length})
            </button>
          )}
        </div>
      </div>

      {rows.length === 0 && (
        <p className="muted health-empty">
          Every module is hidden. Un-hide some from the <strong>Modules</strong>{" "}
          tab (the eye toggle) to see and generate reports.
        </p>
      )}

      {allClear && (
        <p className="health-allclear">
          <CircleCheck size={15} />
          All {currentRows.length} generated report
          {currentRows.length === 1 ? " is" : "s are"} current with HEAD.
        </p>
      )}

      {runningRows.length > 0 &&
        section(`In progress (${runningRows.length})`, runningRows)}
      {parkedRows.length > 0 &&
        section(`Parked at the turn limit — Resume to continue (${parkedRows.length})`, parkedRows)}
      {unknownRows.length > 0 && (
        <>
          <p className="muted small-text health-unknown-note">
            The staleness check has not answered for this HEAD (see the
            activity log if it failed), so whether these reports predate it is
            not known. They are listed rather than called current.
          </p>
          {section(`Freshness unverified (${unknownRows.length})`, unknownRows)}
        </>
      )}
      {staleRows.length > 0 &&
        section(`Predates HEAD — regenerate (${staleRows.length})`, staleRows)}
      {missingRows.length > 0 &&
        section(`Not generated yet (${missingRows.length})`, missingRows)}

      {currentRows.length > 0 && (
        <section className="health-group">
          <button
            className="health-cat health-toggle"
            onClick={() => setShowCurrent((v) => !v)}
            aria-expanded={showCurrent}
          >
            {showCurrent ? (
              <ChevronDown size={13} />
            ) : (
              <ChevronRight size={13} />
            )}
            {currentRows.length} current with HEAD
          </button>
          {showCurrent && <div className="health-rows">{currentRows.map(rowEl)}</div>}
        </section>
      )}
    </div>
  );
}

function HealthRow({
  showCost,
  row,
  parkedRuns,
  onOpen,
  onRun,
  onCancel,
  onResumeParked,
  onCancelParked,
}: {
  showCost: boolean;
  row: HealthRowData;
  parkedRuns: ParkedRun[];
  onOpen: (reportId: string) => void;
  onRun: (moduleId: string) => void;
  onCancel: (m: ModuleSpec) => void;
  onResumeParked: (runId: string) => void;
  onCancelParked: (runId: string) => void;
}) {
  const { module: m, latest, count, health, unread, opensForm } = row;
  const { label, Icon } = STATUS[health];
  const actions = rowActions(row);
  return (
    <div className={`health-row is-${health}`}>
      <span className={`health-status s-${health}`} title={label} aria-hidden>
        <Icon size={15} className={health === "running" ? "health-spin" : ""} />
      </span>
      <div className="health-row-text">
        <span className="health-row-name">
          {m.name}
          {unread && <span className="health-unread" title="Unread" />}
        </span>
        <span className="health-row-desc muted small-text">{m.description}</span>
      </div>
      <div className="health-meta">
        <span className={`health-badge b-${health}`}>{label}</span>
        {latest && (
          <span
            className="health-sub mono small-text"
            title={new Date(latest.created_at).toLocaleString()}
          >
            {latest.sha.slice(0, 7)} · {ago(latest.created_at)}
            {showCost && latest.cost_usd > 0 && <> · ${latest.cost_usd.toFixed(2)}</>}
            {count > 1 && <> · {count} reports</>}
          </span>
        )}
      </div>
      <div className="health-actions">
        {actions.open && latest && (
          <button className="health-open" onClick={() => onOpen(latest.id)}>
            Open <ArrowRight size={13} />
          </button>
        )}
        {actions.cancel && (
          <button
            className="health-run"
            onClick={() => onCancel(m)}
            title="Cancel this run"
          >
            <X size={12} /> Cancel
          </button>
        )}
        {actions.resume &&
          parkedRuns.map((p) => (
            <span className="health-park" key={p.runId} title={p.message}>
              <button
                className="health-run primary"
                onClick={() => onResumeParked(p.runId)}
                title="Continue the same session with a fresh turn budget — a paid agent run"
              >
                <Play size={12} /> {p.budget ? `Resume (+${p.budget})` : "Resume"}
              </button>
              <button
                className="health-run"
                onClick={() => onCancelParked(p.runId)}
                title="Abandon the parked session"
              >
                <X size={12} /> Cancel
              </button>
            </span>
          ))}
        {actions.run && (
          <button
            className={`health-run${health === "stale" ? " primary" : ""}`}
            onClick={() => onRun(m.id)}
            title={
              (opensForm
                ? "Opens the inputs form (has parameters)"
                : actions.run === "generate"
                  ? "Generate this report"
                  : "Regenerate at the current commit") + " — a paid agent run"
            }
          >
            {actions.run === "generate" ? (
              <>
                <Play size={12} /> Generate{opensForm ? "…" : ""}
              </>
            ) : (
              <>
                <RefreshCw size={12} /> Regenerate{opensForm ? "…" : ""}
              </>
            )}
          </button>
        )}
      </div>
    </div>
  );
}
