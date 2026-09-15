import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Trash2, X } from "lucide-react";
import { useModal } from "../useModal";
import { ConfirmDialog } from "./ConfirmDialog";
import { ClearSpendLedger, SessionSpend, UsageReport as fetchUsage } from "../api";
import { formatTokens } from "../usage";
import { clampPage, pageSlice } from "../pagination";
import { Pager } from "./Pager";
import type { SpendStatus, UsageBucket, UsageReport } from "../types";

// Usage & spend: the one place every figure the app keeps about cost and tokens
// is laid out together — this session (what the session cap is enforced
// against), this calendar month (what the monthly cap is enforced against),
// all-time since the ledger's earliest surviving entry, and the ledger broken
// down by month, module, project, attempt kind and model.
//
// Every rule from docs/invariants/13 holds here: a cost is shown only when it
// was reported (0 renders as "—", never "$0.00"), tokens are shown beside it
// rather than folded into it, the all-time claim carries its since-date, and
// the dollar figures are named for what they are — API-rate equivalents.
// Rows per breakdown table; the by-module table (33 built-ins plus custom
// ones) is the usual one to exceed it.
const USAGE_PAGE = 20;

export function UsageDialog({
  onClose,
  currentProjectId,
}: {
  onClose: () => void;
  // Used only to label "this project" in the projects table.
  currentProjectId: string;
}) {
  const [spend, setSpend] = useState<SpendStatus | null>(null);
  const [report, setReport] = useState<UsageReport | null>(null);
  const [error, setError] = useState("");
  // The delete confirmation. Rendered as a SIBLING overlay (see below), and
  // while it is up this dialog's Escape stands down (`escape: !confirming`) —
  // both would otherwise listen on document, and this one mounted first
  // (SettingsDialog's discard prompt follows the same rule).
  const [confirming, setConfirming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  // One 0-based page per table, keyed by its title; reset on every (re)load.
  // The month and model tables grow with time, the project table with repos.
  const [pages, setPages] = useState<Record<string, number>>({});

  const load = useCallback(() => {
    setError("");
    setPages({});
    // A prompt is about the report it was raised over; a reload replaces it,
    // and a stale `confirming` would keep this dialog's Escape standing down
    // with no prompt on screen.
    setConfirming(false);
    Promise.all([SessionSpend(), fetchUsage()])
      .then(([s, r]) => {
        setSpend(s);
        setReport(r);
      })
      .catch((e) => setError(String(e)));
  }, []);
  // Wrapped, never `useEffect(load, …)`: React reads an effect's return value
  // as its cleanup (the one convention for every load-on-mount effect).
  useEffect(() => {
    load();
  }, [load]);

  const deleteLedger = () => {
    setConfirming(false);
    setDeleting(true);
    ClearSpendLedger()
      .then(load)
      .catch((e) => setError(String(e)))
      .finally(() => setDeleting(false));
  };

  const { ref, backdrop } = useModal({ onClose, escape: !confirming });
  const usd = (n: number) => (n > 0 ? `$${n.toFixed(2)}` : "—");
  const tok = (b: { tokens_in: number; tokens_out: number; tokens_cached: number }) => {
    const total = b.tokens_in + b.tokens_out + b.tokens_cached;
    return total > 0 ? formatTokens(total) : "—";
  };
  // LOCAL year-month, not toISOString (UTC): the ledger keys months with Go's
  // local-time Format("2006-01"), and the monthly cap counts the same way, so
  // around a month boundary a UTC key would show last month's card while the
  // cap counts this one's.
  const d = new Date();
  const monthKey = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}`;
  const thisMonth = report?.months.find((m) => m.key === monthKey);

  const table = (
    title: string,
    // The first column's header ("Month", "Module"…): the row label needs a
    // column name for assistive tech, not only the section title above it.
    keyHeader: string,
    rows: UsageBucket[],
    label: (b: UsageBucket) => string,
    note?: string,
  ) => {
    const page = clampPage(pages[title] ?? 0, rows.length, USAGE_PAGE);
    return rows.length > 0 && (
      <section className="usage-section">
        <h3>{title}</h3>
        {note && <p className="muted small-text usage-note">{note}</p>}
        <table className="usage-table">
          <thead>
            <tr>
              <th>{keyHeader}</th>
              <th className="num">Attempts</th>
              <th className="num">Cost</th>
              <th className="num">Tokens</th>
            </tr>
          </thead>
          <tbody>
            {pageSlice(rows, page, USAGE_PAGE).map((b) => (
              <tr key={b.key || "(none)"}>
                <td className="usage-key">{label(b)}</td>
                <td className="num mono">{b.attempts}</td>
                <td className="num mono">{usd(b.cost_usd)}</td>
                <td className="num mono" title={`${b.tokens_in.toLocaleString()} in · ${b.tokens_out.toLocaleString()} out · ${b.tokens_cached.toLocaleString()} cached`}>
                  {tok(b)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <Pager
          page={page}
          total={rows.length}
          size={USAGE_PAGE}
          onPage={(p) => setPages((m) => ({ ...m, [title]: p }))}
          label={title}
        />
      </section>
    );
  };

  const attempts = report?.total.attempts ?? 0;
  return (
    <>
    <div className="overlay" {...backdrop}>
      <div
        className="dialog prompt-dialog usage-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Usage and spend"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="prompt-head">
          <h2>Usage &amp; spend</h2>
          <button className="icon-btn" title="Refresh" onClick={load}>
            <RefreshCw size={13} />
          </button>
          <button className="icon-btn" title="Close (Esc)" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text prompt-contract">
          Dollar figures are the agent CLI&rsquo;s API-rate equivalents — on
          subscription auth nothing is billed per run, so read them as a
          consumption meter, not a bill. A dash means the agent reported no
          figure, never &ldquo;free&rdquo;. An attempt is one billed agent
          invocation — retries and failed runs included — so attempts can
          outnumber reports.
        </p>
        {error && <div className="error mcheck-error">{error}</div>}
        {!error && (!spend || !report) && (
          <div className="muted small-text">Loading…</div>
        )}
        {spend && report && (
          <div className="usage-body">
            <div className="usage-cards">
              <div className="usage-card">
                <div className="usage-card-title">This session</div>
                <div className="usage-card-main mono">
                  {usd(spend.spent_usd)}
                  {spend.cap_usd > 0 && (
                    <span className="muted"> of {usd(spend.cap_usd)}</span>
                  )}
                </div>
                <div className="muted small-text mono">
                  {tok(spend)} tokens
                </div>
                <div className="muted small-text">
                  Since launch or the last Reset. The session cap is measured
                  against this.
                </div>
              </div>
              <div className="usage-card">
                <div className="usage-card-title">This month</div>
                {/* Dollars from the engine's ledger mirror (SpendStatus) — the
                    number the monthly cap actually enforces — so "measured
                    against this" is true by construction; tokens and attempts
                    from the report, which is the only reader that keeps them. */}
                <div className="usage-card-main mono">
                  {usd(spend.ledger_month_usd ?? 0)}
                  {spend.month_cap_usd > 0 && (
                    <span className="muted"> of {usd(spend.month_cap_usd)}</span>
                  )}
                </div>
                <div className="muted small-text mono">
                  {thisMonth ? tok(thisMonth) : "—"} tokens
                </div>
                <div className="muted small-text">
                  From the ledger, so it survives a relaunch or a Reset.
                  {spend.month_cap_usd > 0
                    ? " The monthly cap is measured against this."
                    : " No monthly cap is set (Settings → Spend)."}
                </div>
              </div>
              <div className="usage-card">
                <div className="usage-card-title">All-time</div>
                <div className="usage-card-main mono">{usd(spend.ledger_all_usd ?? 0)}</div>
                <div className="muted small-text mono">
                  {tok(report.total)} tokens · {report.total.attempts} attempt
                  {report.total.attempts === 1 ? "" : "s"}
                </div>
                <div className="muted small-text">
                  {report.since
                    ? `Since ${report.since} — the ledger keeps two rotating files, and older history is dropped once both are full.`
                    : "Nothing recorded yet."}
                  {report.skipped > 0 &&
                    ` ${report.skipped} damaged line${report.skipped === 1 ? "" : "s"} skipped.`}
                  {report.partial && " One file was only partially read, so these undercount."}
                </div>
              </div>
            </div>
            {table("By month", "Month", report.months, (b) => b.key)}
            {table(
              "By module",
              "Module",
              report.modules,
              (b) => b.key || "Q&A (no module)",
            )}
            {table(
              "By project",
              "Project",
              report.projects,
              (b) =>
                (b.label || b.key || "(unknown)") +
                (b.key === currentProjectId ? " · this project" : ""),
              "Projects are named from the registry; one removed since shows its id.",
            )}
            {table("By kind", "Kind", report.kinds, (b) => (b.key === "ask" ? "Q&A" : b.key === "run" ? "Module runs" : b.key))}
            {table("By model", "Model", report.models, (b) => b.key || "(not reported)")}
            {/* Destructive, so disabled (with the reason) rather than hidden
                when there is nothing to delete, and gated by ConfirmDialog. */}
            <div className="usage-actions">
              <span
                title={
                  attempts === 0
                    ? "Nothing recorded in the ledger yet"
                    : "Delete the persistent usage history (spend.jsonl)"
                }
              >
                <button
                  className="danger"
                  disabled={attempts === 0 || deleting}
                  onClick={() => setConfirming(true)}
                >
                  <Trash2 size={13} />
                  {deleting ? "Deleting…" : "Delete usage & spend data…"}
                </button>
              </span>
            </div>
          </div>
        )}
      </div>
    </div>

    {/* A sibling of the usage overlay, not a child: both use .overlay at the
        same z-index, so DOM order puts this on top, and a nested overlay's
        backdrop click would bubble into the usage backdrop and close it. */}
    {confirming && report && (
      <ConfirmDialog
        title="Delete usage & spend data?"
        message={`This deletes the persistent ledger — ${attempts} recorded attempt${attempts === 1 ? "" : "s"}${
          report.since ? ` since ${report.since}` : ""
        }, ${usd(report.total.cost_usd) === "—" ? "no reported cost" : usd(report.total.cost_usd)} and ${tok(report.total)} tokens. The all-time and this-month figures start from zero, and so does the monthly spend cap's count. This session's total on the activity bar is separate and unaffected. The reports themselves are kept.`}
        confirmLabel="Delete"
        onConfirm={deleteLedger}
        onCancel={() => setConfirming(false)}
      />
    )}
    </>
  );
}
