import { useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronUp, History, Pause, Trash2 } from "lucide-react";
import type { QueueState, SpendStatus } from "../types";
import { dragPointer } from "../dragPointer";
import { uiZoom } from "../uiScale";
import { load, save } from "../prefs";
import { formatTokens, sessionTokenTotal, tokensTooltip } from "../usage";
import { firstLiveIndex } from "../activityLog";

const DEFAULT_H = 190;
const clampH = (h: number) => Math.min(560, Math.max(96, h));

export interface LogLine {
  key: number;
  time: string;
  kind: "info" | "event" | "done" | "warn" | "error";
  project: string; // display name
  projId?: string; // registry id, for navigation
  module: string;
  text: string;
  reportId?: string; // set on run:done — makes the line click-to-open
  // ISO timestamp. `time` is the clock reading shown in the row; this is what
  // dates a RESTORED line, whose 12:05 may be from another day. Optional: lines
  // persisted before it existed have none.
  at?: string;
  // Carried over from a previous session (activityLog.ts): rendered as
  // history, since its clock reading is from another day's launch.
  restored?: boolean;
}

// A restored line's tooltip: the full date when the line carries one.
const restoredTitle = (l: LogLine) => {
  const when = l.at ? new Date(l.at) : null;
  return when && !Number.isNaN(when.getTime())
    ? `From a previous session — ${when.toLocaleString()}`
    : "From a previous session";
};

// Bottom tool window: a unified, timestamped tail of run lifecycle,
// agent activity, and git events across all projects.
export function BottomPanel({
  lines,
  showCost,
  running,
  queued,
  spend,
  onResetSpend,
  onOpenUsage,
  onOpenHistory,
  queuePaused,
  onResume,
  parked,
  parkedCount,
  onResumeRun,
  onCancelRun,
  open,
  onToggle,
  onClear,
  onOpenReport,
}: {
  lines: LogLine[];
  running: number; // runs actually executing (bounded by the concurrency semaphore)
  queued: number; // runs enqueued but waiting for a slot
  // Whether dollar figures are shown at all (Settings → Activity). The
  // token chip is gated separately and stays either way.
  showCost: boolean;
  // Agent spend this process against the configured ceiling — straight from the
  // engine, so it is the same total that refuses a run at the cap.
  spend: SpendStatus;
  // Opens the Usage & spend dialog — the full breakdown behind these two chips.
  onOpenUsage: () => void;
  // Opens the run history — the persistent record behind this transient log.
  onOpenHistory: () => void;
  // Clears the running total the cap is measured against. Offered here rather
  // than only in Settings because this is where the number that stopped you is
  // displayed — the cap and its reset should be one glance apart.
  onResetSpend: () => void;
  // Non-null while the engine holds the queue on a provider usage limit.
  queuePaused: QueueState | null;
  onResume: () => void;
  // Runs parked at the turn ceiling — per-run chips beside the queue-wide
  // pause, each holding the two ways out (Resume grants a fresh budget;
  // Cancel abandons the session).
  // Precomputed by the shell: label carries the project name for a run from
  // another project, budget drives the "+N" on Resume, message the tooltip.
  parked: { runId: string; label: string; budget: number; message: string }[];
  parkedCount: number;
  onResumeRun: (runId: string) => void;
  onCancelRun: (runId: string) => void;
  open: boolean;
  onToggle: () => void;
  onClear: () => void;
  onOpenReport: (l: LogLine) => void;
}) {
  // Three different truths: executing, waiting for a slot, waiting for the
  // USER. A parked run must not read as either of the others — the chip below
  // is its actionable surface; this is its honest count.
  const live = running + queued + parkedCount;
  const parts = [
    running ? `${running} running` : "",
    queued ? `${queued} queued` : "",
    parkedCount ? `${parkedCount} parked` : "",
  ].filter(Boolean);
  const status = live === 0 ? "" : ` — ${parts.join(", ")}`;
  // in + out + cached, the same rule totalUsage applies to stored reports — one
  // shared helper so the two surfaces cannot answer "how many tokens?"
  // differently for the same work.
  const sessionTokens = sessionTokenTotal(spend);
  const bodyRef = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const [height, setHeight] = useState(() =>
    clampH(Number(load("panelheight", "")) || DEFAULT_H),
  );
  const [dragging, setDragging] = useState(false);
  // The "previous session" divider goes before this line; -1 when there is
  // no restored/live boundary to mark.
  const liveFrom = firstLiveIndex(lines);
  const showDivider = liveFrom > 0;

  useEffect(() => {
    const el = bodyRef.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [lines, open, height]);

  const onScroll = () => {
    const el = bodyRef.current;
    if (!el) return;
    stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
  };

  // Drag the top edge to resize; height grows as the pointer moves up. The
  // pointer mechanics (capture, window listeners, body cursor) live in
  // dragPointer — this owns only the drag's meaning: clamp and persistence.
  const startResize = (e: React.PointerEvent<HTMLDivElement>) => {
    e.stopPropagation();
    const startY = e.clientY;
    const startH = height;
    let last = startH;
    setDragging(true);
    dragPointer(e, {
      cursor: "row-resize",
      onMove: (ev) => {
        last = clampH(startH + (startY - ev.clientY) / uiZoom()); // zoomed delta → layout px
        setHeight(last);
      },
      onEnd: () => {
        setDragging(false);
        save("panelheight", String(last));
      },
    });
  };

  return (
    <div className={`bottompanel ${open ? "open" : ""} ${live ? "live" : ""}`}>
      {open && (
        <div
          className={`panel-resize ${dragging ? "dragging" : ""}`}
          title="Drag to resize"
          onPointerDown={startResize}
        />
      )}
      <div className="panel-bar" onClick={onToggle}>
        {/* The announced surface for run state. role="status" is polite, and it
            is on the SUMMARY rather than the log below for a reason: every agent
            tool-use becomes a log line (see run:event in useEngineEvents.ts), so a live
            region there would read out hundreds of "Read internal/api/api.go"
            lines per run — unusable, and worse than saying nothing. "2 running,
            1 queued" is the same information at a rate a person can follow. */}
        <span className="side-title" role="status">
          Activity{status}
        </span>
        <span className="panel-count">{lines.length} lines</span>
        <span className="panel-bar-spacer" />
        {/* Gated on a positive value like every other usage readout: 0 means the
            agent reported no cost, never "free". The ceiling is shown alongside
            when one is configured — a session cap you can only discover by
            hitting it is not a limit the user can pace themselves against. */}
        {showCost && spend.spent_usd > 0 && (
          <button
            className="panel-cost mono"
            onClick={(e) => {
              e.stopPropagation(); // the bar itself toggles the panel
              onOpenUsage();
            }}
            title={
              (spend.cap_usd > 0
                ? `Agent spend this session (since the app launched or the total was last reset), against the $${spend.cap_usd.toFixed(2)} ceiling in Settings → Spend. Counts every billed attempt, including retries, failed runs and Q&A. Dollar figures are the agent CLI's API-rate equivalents — on subscription auth nothing is billed per run, so read them as a consumption meter, not a bill.`
                : "Agent spend this session (since the app launched or the total was last reset). Counts every billed attempt, including retries, failed runs and Q&A. No ceiling is set (Settings → Spend, 0 = no limit). Dollar figures are the agent CLI's API-rate equivalents — on subscription auth nothing is billed per run, so read them as a consumption meter, not a bill.") +
              // The persistent ledger, gated like every usage figure: absent
              // means "nothing recorded", never "$0.00 all-time". Gated on the
              // date too — the claim is "since <date>", so a total without one
              // (a damaged ledger line) must not render "since undefined".
              ((spend.ledger_all_usd ?? 0) > 0 && spend.ledger_since
                ? ` All-time (ledger since ${spend.ledger_since}): $${spend.ledger_all_usd!.toFixed(2)}, this month $${(spend.ledger_month_usd ?? 0).toFixed(2)}${spend.month_cap_usd > 0 ? ` of the $${spend.month_cap_usd.toFixed(2)} monthly cap` : ""}.`
                : spend.month_cap_usd > 0
                  ? ` A $${spend.month_cap_usd.toFixed(2)} monthly cap is set; nothing is recorded in the ledger yet.`
                  : "") +
              " Click for the full breakdown."
            }
          >
            ${spend.spent_usd.toFixed(2)}
            {spend.cap_usd > 0 ? ` of $${spend.cap_usd.toFixed(2)}` : ""} this
            session
          </button>
        )}
        {/* Gated SEPARATELY from the cost, not folded into it: an agent that
            reports tokens but not dollars (Codex) has a real figure to
            show here while spent_usd stays 0, and the money chip must not be
            the thing that decides whether it appears. */}
        {sessionTokens > 0 && (
          <button
            className="panel-tokens mono"
            onClick={(e) => {
              e.stopPropagation();
              onOpenUsage();
            }}
            title={`${tokensTooltip({
              tokensIn: spend.tokens_in,
              tokensOut: spend.tokens_out,
              tokensCached: spend.tokens_cached,
            })} — this session, counting every billed attempt. Click for the full breakdown.`}
          >
            {formatTokens(sessionTokens)} tok
          </button>
        )}
        {(spend.spent_usd > 0 || sessionTokens > 0) && (
          <button
            className="panel-reset-spend"
            title="Reset the session totals to zero. The spend cap is measured against this figure, so resetting lets a capped session continue without relaunching."
            onClick={(e) => {
              e.stopPropagation(); // the bar itself toggles the panel
              onResetSpend();
            }}
          >
            Reset
          </button>
        )}
        <button
          className="icon-btn"
          title="Run history — every run that ended, failures included"
          onClick={(e) => {
            e.stopPropagation();
            onOpenHistory();
          }}
        >
          <History size={14} />
        </button>
        {open && (
          <button
            className="icon-btn"
            title="Clear log — these lines are gone for good; the run history keeps every run's outcome"
            onClick={(e) => {
              e.stopPropagation();
              onClear();
            }}
          >
            <Trash2 size={14} />
          </button>
        )}
        {/* The bar is a clickable div; this button is the keyboard's way to
            toggle it, so it carries the expanded state and names the region. */}
        <button
          className="icon-btn"
          title={open ? "Collapse" : "Expand"}
          aria-expanded={open}
          aria-controls="activity-log"
        >
          {open ? <ChevronDown size={14} /> : <ChevronUp size={14} />}
        </button>
      </div>
      {/* The holds — the queue-wide usage-limit pause and the per-run parks —
          live in a WRAP row of their own, not in the single-line bar: chips
          are ~500px each and the bar clips from the right, so in a single-line
          bar three parks would clip every Resume/Cancel button to zero visible
          pixels while the prose survives — controls sacrificed first, exactly
          backwards. Here N holds cost vertical space instead; the label
          ellipsizes, the buttons never shrink (flex: none). Outside the
          clickable bar on purpose, so the buttons need no stopPropagation
          and a stray click on the row doesn't toggle the panel. */}
      {(queuePaused || parked.length > 0) && (
        <div className="panel-holds">
          {/* The usage-limit hold. Queued runs are kept, not failed; Resume is
              a click on purpose — nothing here runs, or re-runs, without one.
              role="status": the queue stopped and will not restart without a
              click, so it must not be discoverable by sight alone. */}
          {queuePaused && (
            <span
              className="panel-paused mono"
              role="status"
              title={queuePaused.reason ?? "Agent usage limit reached"}
            >
              <Pause size={12} />
              <span className="panel-hold-label">
                paused — {queuePaused.reason ?? "agent usage limit"}
              </span>
              <button className="panel-resume" onClick={onResume}>
                Resume
              </button>
            </span>
          )}
          {/* Per-run parks: same posture as the queue-wide hold. The module
              card carries the same controls for the OPEN project; these chips
              stay the only surface for parks in other projects and for
              modules hidden or off-tab. */}
          {parked.map((p) => (
            <span
              key={p.runId}
              className="panel-paused mono"
              role="status"
              title={p.message}
            >
              <Pause size={12} />
              <span className="panel-hold-label">
                {p.label} parked — out of turns
              </span>
              <button
                className="panel-resume"
                onClick={() => onResumeRun(p.runId)}
              >
                {p.budget ? `Resume (+${p.budget})` : "Resume"}
              </button>
              <button
                className="panel-resume"
                onClick={() => onCancelRun(p.runId)}
              >
                Cancel
              </button>
            </span>
          ))}
        </div>
      )}
      {open && (
        <div
          className="panel-body"
          id="activity-log"
          aria-label="Activity log"
          ref={bodyRef}
          // role="log" makes this a recognisable region to navigate to and read;
          // aria-live="off" overrides that role's implicit "polite" on purpose —
          // see the summary above for why announcing every line is the wrong
          // trade. The two together say "this is the log, read it when you want
          // it", which is what a high-frequency stream actually needs.
          role="log"
          aria-live="off"
          onScroll={onScroll}
          style={{ height }}
        >
          {!lines.length && (
            <div className="muted small-text">No activity yet — generate a report from the sidebar.</div>
          )}
          {lines.map((l, i) => (
            <div key={l.key} className="log-entry">
              {showDivider && i === liveFrom && (
                <div className="log-divider muted small-text" role="separator">
                  previous session above · this session below
                </div>
              )}
              <div className={`log-line ${l.kind}${l.restored ? " restored" : ""}`}>
                <span
                  className="mono log-time"
                  title={l.restored ? restoredTitle(l) : undefined}
                >
                  {l.time}
                </span>
                <span className="mono log-proj">{l.project}</span>
                <span className="mono log-mod">{l.module}</span>
                {/* The full text rides on the tooltip: info/event lines are
                    single-line and ellipsize (a tool-use stream must stay one
                    line per event), while warn/error lines WRAP — the message
                    a reader opened the panel for must not lose its tail. */}
                {l.reportId ? (
                  <button
                    className="log-text log-link"
                    title={`${l.text} — open this report`}
                    onClick={() => onOpenReport(l)}
                  >
                    {l.text} — open
                  </button>
                ) : (
                  <span className="log-text" title={l.text}>
                    {l.text}
                  </span>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
