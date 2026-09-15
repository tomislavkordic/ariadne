import type { ReportMeta, RunOutcome, RunRecord } from "./types";

// The run history's one derived fact for the module card: "the last run of
// this module did not finish, and nothing newer has". Pure, because the rule
// has an edge worth pinning — a failure that a later successful run has
// superseded must NOT keep a warning on the card, and "later" is decided by
// the report's created_at against the record's finished_at, not by list order.

export const outcomeLabel = (o: RunOutcome): string =>
  o === "done"
    ? "finished"
    : o === "canceled"
      ? "canceled"
      : o === "timed_out"
        ? "timed out"
        : "failed";

/**
 * For every module whose NEWEST recorded run did not finish, the tooltip text
 * for a card marker — unless a report of that module was saved after that run
 * ended, in which case the failure is history, not state. `records` is newest
 * first (App.RunHistory's order).
 */
/**
 * The dialog's text filter over the recorded runs: a case-insensitive
 * substring match on module, agent, model, outcome (as the dialog labels it),
 * the error and the project's display name. Empty query = every record.
 */
export function filterRuns(
  records: readonly RunRecord[],
  query: string,
  projectLabel: (projectId: string) => string,
): RunRecord[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...records];
  return records.filter((r) =>
    [
      r.module_id,
      r.agent ?? "",
      r.model ?? "",
      outcomeLabel(r.outcome),
      r.error ?? "",
      projectLabel(r.project_id),
    ].some((f) => f.toLowerCase().includes(q)),
  );
}

export function failedRunMarks(
  records: RunRecord[],
  reports: ReportMeta[],
): Record<string, string> {
  const marks: Record<string, string> = {};
  const seen = new Set<string>();
  for (const r of records) {
    if (seen.has(r.module_id)) continue; // only the newest record per module counts
    seen.add(r.module_id);
    if (r.outcome === "done") continue;
    const ended = Date.parse(r.finished_at);
    const superseded = reports.some(
      (m) => m.module_id === r.module_id && Date.parse(m.created_at) > ended,
    );
    if (superseded) continue;
    const when = Number.isFinite(ended) ? new Date(ended).toLocaleString() : "";
    marks[r.module_id] =
      `Last run ${outcomeLabel(r.outcome)}${when ? ` (${when})` : ""}` +
      (r.error ? `: ${r.error}` : "") +
      "\nSee Run history for details.";
  }
  return marks;
}
