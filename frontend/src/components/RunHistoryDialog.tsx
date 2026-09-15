import { useCallback, useEffect, useState } from "react";
import { History, RefreshCw, X } from "lucide-react";
import { useModal } from "../useModal";
import { RunHistory as fetchRunHistory } from "../api";
import { filterRuns, outcomeLabel } from "../runHistory";
import { formatTokens } from "../usage";
import { pageSlice } from "../pagination";
import { Pager } from "./Pager";
import type { ProjectInfo, ReportMeta, RunHistory, RunRecord } from "../types";

// Run history: every run that reached a terminal event — done, failed,
// canceled, timed out — newest first, from ~/.clew/runs.jsonl. The reports
// list can only show what succeeded and the activity log dies with the
// process, so this is the one place a failure is still visible the next
// morning, with its error and what it cost. Usage rules apply (invariant 13):
// a cost or token figure shows only when it was reported.
// Rows per page. The backend caps a read at 2000 records; a page is what a
// reader takes in at once, and Prev/Next (Pager) walks the rest.
const RUNS_PAGE = 25;

export function RunHistoryDialog({
  projectId,
  projects,
  reports,
  showCost,
  onOpenReport,
  onClose,
}: {
  projectId: string;
  projects: ProjectInfo[];
  // The CURRENT project's stored reports: a done row links to its report only
  // while that report still exists (retention prunes, users delete). Other
  // projects' reports are not loaded here, so their links stay and a pruned
  // one surfaces as "not found" when clicked.
  reports: ReportMeta[];
  // Whether the Cost column renders (Settings → Activity).
  showCost: boolean;
  // Opens a report — possibly in another project, hence both ids.
  onOpenReport: (reportId: string, projectId: string) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const [all, setAll] = useState(!projectId);
  const [data, setData] = useState<RunHistory | null>(null);
  const [error, setError] = useState("");
  // 0-based page, reset on every (re)load; pageSlice clamps it if the data
  // shrank, so a Refresh never strands the reader on an empty page.
  const [page, setPage] = useState(0);
  // Text filter over module / agent / model / outcome / error / project
  // (filterRuns). Applied before paging; a change resets the page.
  const [query, setQuery] = useState("");

  const load = useCallback(() => {
    setError("");
    setPage(0);
    // 0 = the engine's ceiling (maxRunHistory): the dialog pages, so it can
    // afford the whole readable history rather than the newest 300.
    fetchRunHistory(all ? "" : projectId, 0)
      .then(setData)
      .catch((e) => setError(String(e)));
  }, [all, projectId]);
  // Wrapped, never `useEffect(load, …)`: React reads an effect's return value
  // as its cleanup (the one convention for every load-on-mount effect).
  useEffect(() => {
    load();
  }, [load]);

  const projName = (id: string) => projects.find((p) => p.id === id)?.name ?? id;
  const visible = data ? filterRuns(data.records, query, projName) : [];
  const stored = new Set(reports.map((m) => m.id));
  // Date and time as two short lines: a single toLocaleString() runs to
  // ~180px and squeezes the Agent column into a five-line wrap.
  const when = (iso: string) => {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return { date: "—", time: "" };
    return {
      date: d.toLocaleDateString(),
      time: d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }),
    };
  };
  const dur = (r: RunRecord) => {
    const ms = r.duration_ms || r.wall_ms;
    if (!ms) return "—";
    const s = Math.round(ms / 1000);
    return s >= 60 ? `${Math.floor(s / 60)}m ${s % 60}s` : `${s}s`;
  };
  const usd = (n: number) => (n > 0 ? `$${n.toFixed(2)}` : "—");
  const tok = (r: RunRecord) => {
    const t = r.tokens_in + r.tokens_out + r.tokens_cached;
    return t > 0 ? formatTokens(t) : "—";
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog prompt-dialog runs-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Run history"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <History size={16} aria-hidden />
          <h2>Run history</h2>
          <input
            className="runs-filter"
            type="search"
            placeholder="Filter runs…"
            aria-label="Filter runs by module, agent, model, outcome, error or project"
            value={query}
            onChange={(e) => {
              setQuery(e.currentTarget.value);
              setPage(0);
            }}
          />
          <label className="small-text runs-scope">
            <input
              type="checkbox"
              checked={all}
              disabled={!projectId}
              onChange={(e) => setAll(e.currentTarget.checked)}
            />{" "}
            All projects
          </label>
          <button className="icon-btn" title="Refresh" onClick={load}>
            <RefreshCw size={13} />
          </button>
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text prompt-contract">
          Every run that ended — including the ones that failed, timed out or
          were canceled and so left no report. Duration is agent time where the
          agent reported it, otherwise wall clock. A dash means the agent
          reported no figure, never &ldquo;free&rdquo;.
        </p>
        {error && <div className="error mcheck-error">{error}</div>}
        {!error && data === null && (
          <div className="muted small-text">Loading…</div>
        )}
        {data && (data.skipped > 0 || data.partial) && (
          <p className="muted small-text">
            {data.partial ? "The history file was only partially readable. " : ""}
            {data.skipped > 0 ? `${data.skipped} malformed line${data.skipped === 1 ? "" : "s"} skipped.` : ""}
          </p>
        )}
        {data && data.records.length === 0 && (
          <div className="muted small-text side-empty">
            No runs recorded yet{all ? "" : " for this project"}.
          </div>
        )}
        {data && data.records.length > 0 && visible.length === 0 && (
          <div className="muted small-text side-empty">
            No runs match “{query}”.
          </div>
        )}
        {visible.length > 0 && (
          <div className="runs-scroll">
            <table className="usage-table runs-table">
              <thead>
                <tr>
                  <th>When</th>
                  {all && <th>Project</th>}
                  <th>Module</th>
                  <th>Agent</th>
                  <th>Outcome</th>
                  <th className="num">Time</th>
                  {showCost && <th className="num">Cost</th>}
                  <th className="num">Tokens</th>
                </tr>
              </thead>
              <tbody>
                {pageSlice(visible, page, RUNS_PAGE).map((r) => {
                  const first = r.reports?.[0];
                  const n = r.reports?.length ?? 0;
                  // Link only while the report can still be opened: for the
                  // current project that is a stored-report check; another
                  // project's store is not loaded here, so its link stands.
                  const pruned = r.project_id === projectId && !!first && !stored.has(first);
                  const w = when(r.finished_at);
                  return (
                    <tr key={r.run_id} title={r.error || undefined}>
                      <td className="mono nowrap">
                        <div>{w.date}</div>
                        <div className="muted">{w.time}</div>
                      </td>
                      {all && <td className="usage-key">{projName(r.project_id)}</td>}
                      <td className="usage-key">
                        {first && r.outcome === "done" && !pruned ? (
                          <button
                            className="link"
                            title={n > 1 ? `Open the first of the ${n} reports from this run` : "Open the report this run produced"}
                            onClick={() => {
                              onOpenReport(first, r.project_id);
                              onClose();
                            }}
                          >
                            {r.module_id}
                          </button>
                        ) : (
                          <span title={pruned ? "The report this run produced has since been deleted or pruned by retention" : undefined}>
                            {r.module_id}
                          </span>
                        )}
                      </td>
                      <td className="mono nowrap">
                        <div>{r.agent || "—"}</div>
                        {r.model ? <div className="muted small-text">{r.model}</div> : null}
                      </td>
                      <td>
                        <span className={`run-outcome ${r.outcome}`}>
                          {outcomeLabel(r.outcome)}
                        </span>
                        {r.error && (
                          <span className="muted small-text run-error"> {r.error}</span>
                        )}
                      </td>
                      <td className="num mono">{dur(r)}</td>
                      {showCost && <td className="num mono">{usd(r.cost_usd)}</td>}
                      <td className="num mono">{tok(r)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {/* Outside .runs-scroll: that box scrolls horizontally with the wide
            table, and a pager inside it would carry Prev off-screen. */}
        {visible.length > 0 && (
          <Pager
            page={page}
            total={visible.length}
            size={RUNS_PAGE}
            onPage={setPage}
            label="Run history"
          />
        )}
      </div>
    </div>
  );
}
