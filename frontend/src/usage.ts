// Formatting and aggregation for what runs consumed (cost, tokens, elapsed
// time). Pure functions so the arithmetic — especially the duration rule below —
// is unit-tested rather than buried in JSX.
import type { ReportMeta } from "./types";

// Compact token counts: 1234 → "1.2k", 2_460_000 → "2.5M". Raw counts are
// unreadable at a glance and the exact number never matters in the summary
// (the tooltip carries the breakdown).
export function formatTokens(n: number): string {
  if (!n || n < 0) return "0";
  if (n < 1000) return String(Math.round(n));
  const trim = (v: number, unit: string) =>
    `${v.toFixed(1).replace(/\.0$/, "")}${unit}`;
  return n < 1_000_000 ? trim(n / 1000, "k") : trim(n / 1_000_000, "M");
}

// Elapsed time as a human would say it: "45s", "2m 17s", "1h 3m".
//
// Returns "" for a missing/zero value, deliberately UNLIKE formatTokens, which
// returns "0" — both are pinned by tests. The asymmetry is safe only because
// every caller gates on a positive value before rendering (0 means "not
// reported", never "free"); a caller that renders this unconditionally would
// show an empty gap where it expected "0s", so gate, or handle "" explicitly.
export function formatDuration(ms: number): string {
  if (!ms || ms < 0) return "";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m}m ${s % 60}s` : `${m}m`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
}

export interface UsageTotals {
  costUSD: number;
  tokensIn: number;
  tokensOut: number;
  tokensCached: number;
  tokensTotal: number; // in + out + cached, the headline figure
  durationMS: number;
  priced: number; // reports that reported a cost — 0 means the agent doesn't report money
  counted: number; // reports that reported tokens
}

// Aggregate usage across reports.
//
// Cost and tokens are each report's SHARE of its run, so they simply add up.
// Duration is NOT a share — it is the whole run's elapsed time stamped on every
// report of that run — so summing it per report would multiply an architecture run's time
// by two. Group by run_id first and take each run's duration once.
export function totalUsage(reports: ReportMeta[]): UsageTotals {
  const t: UsageTotals = {
    costUSD: 0,
    tokensIn: 0,
    tokensOut: 0,
    tokensCached: 0,
    tokensTotal: 0,
    durationMS: 0,
    priced: 0,
    counted: 0,
  };
  const seenRuns = new Set<string>();
  for (const r of reports) {
    t.costUSD += r.cost_usd || 0;
    t.tokensIn += r.tokens_in || 0;
    t.tokensOut += r.tokens_out || 0;
    t.tokensCached += r.tokens_cached || 0;
    if (r.cost_usd > 0) t.priced++;
    if (r.tokens_in || r.tokens_out || r.tokens_cached) t.counted++;
    const run = r.run_id ?? "";
    if (r.duration_ms && !seenRuns.has(run)) {
      seenRuns.add(run);
      t.durationMS += r.duration_ms;
    }
  }
  t.tokensTotal = t.tokensIn + t.tokensOut + t.tokensCached;
  return t;
}


// The session's headline token figure, from the engine's own totals.
//
// Extracted rather than summed inline in the panel because the rule — cached
// input COUNTS toward the headline — has to match totalUsage's tokensTotal, or
// the activity panel and the dashboard would answer "how many tokens?"
// differently for the same work. The tooltip is what draws the distinction.
export function sessionTokenTotal(s: {
  tokens_in: number;
  tokens_out: number;
  tokens_cached: number;
}): number {
  return (s.tokens_in || 0) + (s.tokens_out || 0) + (s.tokens_cached || 0);
}

// The tooltip breakdown behind a token figure. Cached input is called out
// because it is work that was skipped, not work that was done.
//
// Takes only the three token fields, so the session totals (SpendStatus) and a
// report aggregate (UsageTotals) render the identical breakdown wording.
export function tokensTooltip(
  t: Pick<UsageTotals, "tokensIn" | "tokensOut" | "tokensCached">,
): string {
  return [
    `${formatTokens(t.tokensIn)} input`,
    `${formatTokens(t.tokensOut)} output`,
    `${formatTokens(t.tokensCached)} cached (reused, not reprocessed)`,
  ].join(" · ");
}
