import type { ModuleSpec, ReportMeta } from "./types";
import { orderCategories } from "./categoryOrder";

// Pure derivations behind the knowledge-health dashboard, kept out of the
// component so they're unit-testable without React (the component just renders
// these). Keeping the eligibility rules here also keeps them from drifting from
// run()'s actual behavior in useRunActions.tsx.

// "unknown" is the honest state when the staleness check itself failed or has
// not answered yet: a report is then neither current nor stale, and rendering
// it "current" would present "didn't look" as a verdict (docs/invariants/18).
export type Health =
  | "running"
  | "parked" // at the turn ceiling, waiting for a Resume click — NOT running
  | "missing"
  | "current"
  | "stale"
  | "unknown";

export interface HealthRowData {
  module: ModuleSpec;
  latest?: ReportMeta;
  count: number;
  health: Health;
  unread: boolean;
  opensForm: boolean;
}

// opensForm mirrors run()'s form-gate in app.tsx: run() opens the inputs form for
// a module with ANY params (not only required ones). Bulk regen must therefore
// exclude these — they can't be auto-run, they'd pop a modal mid-batch. Any
// params, not only required ones: an optional-only module still opens the form.
export function opensForm(m: Pick<ModuleSpec, "params">): boolean {
  return (m.params?.length ?? 0) > 0;
}

// healthRows derives one row per ENABLED module: its latest run (reports arrive
// newest-first from the backend, so the first seen per module is its latest),
// report count, status, unread mark, and whether it opens a form.
//
// Rows come back in the SIDEBAR's order — canonical category order
// (orderCategories, the same function Sidebar groups by), keeping the registry's
// weight→name order within each category. The registry's own order is a flat
// weight sort that interleaves categories, so without this re-sort the
// dashboard's sections list "all the weight-1 modules from every category"
// first — a different order from the launcher the user just came from, for no
// reason a reader can see. The dashboard's PRIMARY organization stays status
// (its sections); this only orders rows inside each section.
//
// `staleShas` is null while staleness is UNKNOWN (the check failed, or has not
// answered since the project was opened) — every generated row is then
// "unknown", never "current". An empty array means the check ran and found
// nothing stale, which is a real all-clear.
export function healthRows(
  modules: ModuleSpec[],
  reports: ReportMeta[],
  staleShas: string[] | null,
  pending: Record<string, unknown>,
  readReports: Set<string>,
  // Modules whose pending run is PARKED (module id → parked runs). A park keeps
  // the module in `pending` (the run is not terminal) but nothing is executing,
  // so it must not render as "Running" — docs/invariants/14.
  parked: Record<string, unknown[] | undefined> = {},
  // Runs git could not date at all (Staleness.unverified_shas): "unknown" for
  // that row alone, while the rest of the project keeps its verdicts.
  unverifiedShas: readonly string[] = [],
): HealthRowData[] {
  const staleSet = new Set(staleShas ?? []);
  const unverifiedSet = new Set(unverifiedShas);
  const staleKnown = staleShas !== null;
  const latest = new Map<string, ReportMeta>();
  const counts = new Map<string, number>();
  for (const r of reports) {
    counts.set(r.module_id, (counts.get(r.module_id) ?? 0) + 1);
    if (!latest.has(r.module_id)) latest.set(r.module_id, r);
  }
  const rows = modules
    .filter((m) => m.enabled)
    .map((m) => {
      const rep = latest.get(m.id);
      const health: Health = pending[m.id]
        ? (parked[m.id]?.length ?? 0) > 0
          ? "parked"
          : "running"
        : !rep
          ? "missing"
          : !staleKnown || unverifiedSet.has(rep.sha)
            ? "unknown"
            : staleSet.has(rep.sha)
              ? "stale"
              : "current";
      return {
        module: m,
        latest: rep,
        count: counts.get(m.id) ?? 0,
        health,
        unread: !!rep && !readReports.has(rep.id),
        opensForm: opensForm(m),
      };
    });
  // Same fallback the sidebar uses for a spec with no category. Sort is stable,
  // so within a category the registry's weight→name order survives.
  const cat = (r: HealthRowData) => r.module.category || "Other";
  const rank = new Map(orderCategories(rows.map(cat)).map((c, i) => [c, i]));
  return rows.sort((a, b) => rank.get(cat(a))! - rank.get(cat(b))!);
}

// bulkStaleIds is the set the header "Regenerate stale" button acts on: stale
// modules that run WITHOUT opening a form, so they can be auto-run in a batch.
export function bulkStaleIds(rows: HealthRowData[]): string[] {
  return rows
    .filter((r) => r.health === "stale" && !r.opensForm)
    .map((r) => r.module.id);
}

// Which controls a dashboard row offers, by status. Pure so the rule is
// testable: a parked row must NOT fall into the generic branch and offer
// "Regenerate" — a click the run gate swallows as a duplicate (the parked run
// is still pending), a dead button beside a section title saying "Resume to
// continue". A parked row offers Resume/Cancel, a running one Cancel, and only
// a settled row a (re)generate.
export interface RowActions {
  open: boolean; // "Open" the latest report
  run: "generate" | "regenerate" | null; // the paid (re)generate, or none
  cancel: boolean; // cancel the executing run
  resume: boolean; // the park's Resume/Cancel pair (one per parked run)
}

export function rowActions(row: Pick<HealthRowData, "health" | "latest">): RowActions {
  const open = !!row.latest;
  switch (row.health) {
    case "running":
      return { open, run: null, cancel: true, resume: false };
    case "parked":
      return { open, run: null, cancel: false, resume: true };
    case "missing":
      return { open: false, run: "generate", cancel: false, resume: false };
    default:
      return { open, run: "regenerate", cancel: false, resume: false };
  }
}
