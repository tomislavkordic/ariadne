import type { ModuleSpec, ReportMeta } from "./types";
import { orderCategories } from "./categoryOrder";
import { sidebarModuleOrder } from "./moduleOrder";

// Grouping for the sidebar's Reports list: sections over the (already sorted)
// report groups, the way the Modules tab sections its cards. Grouping composes
// with the sort — items keep the order they arrive in, only the section
// boundaries are added — so "group by module, sort by oldest" reads exactly as
// it says. Like the sort, a report group is placed by its LATEST run.
//
// A pure module for the same reason as reportSort.ts: the section rules are the
// testable part, and the sidebar has no component tests (reportGroup.test.ts).
export type ReportGroupBy = "none" | "category" | "module" | "staleness";

export const DEFAULT_REPORT_GROUP_BY: ReportGroupBy = "none";

export const REPORT_GROUPINGS: { value: ReportGroupBy; label: string }[] = [
  { value: "none", label: "No grouping" },
  { value: "category", label: "By category" },
  { value: "module", label: "By module" },
  { value: "staleness", label: "By staleness" },
];

// parseReportGroupBy validates a persisted value — a hand-editable localStorage
// string — and falls back to no grouping for anything unknown.
export function parseReportGroupBy(s: string | null | undefined): ReportGroupBy {
  return REPORT_GROUPINGS.some((o) => o.value === s)
    ? (s as ReportGroupBy)
    : DEFAULT_REPORT_GROUP_BY;
}

export interface ReportSection<T> {
  // Stable identity for React keys and collapse state; unique within one grouping.
  key: string;
  // Section header text. Empty for the single section "none" produces, which
  // the sidebar renders header-less (the list looks exactly as it did before).
  label: string;
  items: T[];
}

export interface GroupContext {
  modules?: readonly ModuleSpec[];
  // The stale set the row badge reads. Only "staleness" consults it, and its
  // absence must not read as "everything is current": the second section is
  // labelled as the ABSENCE of a stale flag, never as an up-to-date verdict
  // (see docs/invariants/18-staleness-and-refresh.md).
  staleSHAs?: ReadonlySet<string>;
}

export const STALE_LABEL = "Predates HEAD";
export const NOT_STALE_LABEL = "Not flagged stale";

// groupReportGroups splits `groups` into labelled sections. Section ORDER is the
// natural one for the axis — categories by orderCategories (an unknown module's
// report lands in "Other"), modules in the sidebar's order (moduleOrder.ts),
// stale before not-flagged — and never the order the sections were first met
// in, so the sections cannot depend on the sort. Empty sections are not
// produced; "none" yields one section whose label is "".
export function groupReportGroups<T extends { runs: ReportMeta[] }>(
  groups: readonly T[],
  by: ReportGroupBy,
  ctx: GroupContext = {},
): ReportSection<T>[] {
  const latest = (g: T) => g.runs[0];
  const live = groups.filter((g) => g.runs.length > 0);
  if (by === "none") return live.length ? [{ key: "", label: "", items: [...live] }] : [];

  const modules = ctx.modules ?? [];
  const specById = new Map(modules.map((m) => [m.id, m]));
  const bucket = new Map<string, T[]>();
  const put = (k: string, g: T) => bucket.set(k, [...(bucket.get(k) ?? []), g]);

  switch (by) {
    case "category": {
      for (const g of live)
        put(specById.get(latest(g).module_id)?.category || "Other", g);
      return orderCategories(bucket.keys()).map((c) => ({
        key: c,
        label: c,
        items: bucket.get(c)!,
      }));
    }
    case "module": {
      for (const g of live) put(latest(g).module_id, g);
      const cmp = sidebarModuleOrder(modules);
      return [...bucket.entries()]
        .sort(([, a], [, b]) => cmp(latest(a[0]), latest(b[0])))
        .map(([id, items]) => ({
          key: id,
          label: specById.get(id)?.name || id,
          items,
        }));
    }
    case "staleness": {
      const stale = ctx.staleSHAs ?? new Set<string>();
      for (const g of live) put(stale.has(latest(g).sha) ? "stale" : "fresh", g);
      return (
        [
          ["stale", STALE_LABEL],
          ["fresh", NOT_STALE_LABEL],
        ] as const
      )
        .filter(([k]) => bucket.has(k))
        .map(([k, label]) => ({ key: k, label, items: bucket.get(k)! }));
    }
  }
}
