import type { ModuleSpec, ReportMeta } from "./types";
import { sidebarModuleOrder } from "./moduleOrder";

// Sort orders for the sidebar's Reports list. The list is GROUPED by report
// identity (reportIdentity.ts) and a group is ordered by its LATEST run — the
// same run the unread chip and the row dot key on — so sorting never disagrees
// with those about which run represents a group. Runs inside a group stay
// newest-first: that is the history order, not a preference.
//
// A pure module because the sidebar re-renders once a second while a run is in
// flight and has no component tests; the ordering rules below are the part
// worth pinning (reportSort.test.ts).
export type ReportSort =
  | "newest"
  | "oldest"
  | "title"
  | "title-desc"
  | "module"
  | "stale"
  | "stale-last";

export const DEFAULT_REPORT_SORT: ReportSort = "newest";

// Display order of the options. Labels are what the Select shows.
export const REPORT_SORTS: { value: ReportSort; label: string }[] = [
  { value: "newest", label: "Newest first" },
  { value: "oldest", label: "Oldest first" },
  { value: "title", label: "Title A–Z" },
  { value: "title-desc", label: "Title Z–A" },
  { value: "module", label: "Module" },
  { value: "stale", label: "Stale first" },
  // "Stale last", not "current first": a group that is not flagged stale is
  // one whose latest run does not predate HEAD — the same fact the row badge
  // states, never a verdict that the report is up to date (invariant 18).
  { value: "stale-last", label: "Stale last" },
];

// parseReportSort validates a persisted value — the pref is a localStorage
// string anyone can edit — and falls back to the default for anything unknown,
// so a stale or mistyped value can never leave the list unsorted.
export function parseReportSort(s: string | null | undefined): ReportSort {
  return REPORT_SORTS.some((o) => o.value === s)
    ? (s as ReportSort)
    : DEFAULT_REPORT_SORT;
}

const byTitle = (a: ReportMeta, b: ReportMeta) =>
  a.title.localeCompare(b.title, undefined, { sensitivity: "base" }) ||
  a.id.localeCompare(b.id);
const byNewest = (a: ReportMeta, b: ReportMeta) =>
  b.created_at.localeCompare(a.created_at) || byTitle(a, b);

// What the sort may consult beyond the reports themselves. `staleSHAs` is read
// only by "stale": a group is stale when its latest run's commit predates HEAD
// (the same set the row badge reads). `modules` is read only by "module": the
// order is THE SIDEBAR'S (moduleOrder.ts), not alphabetical ids — a user who
// picks "Module" expects the Reports list to line up with the Modules tab.
export interface SortContext {
  staleSHAs?: ReadonlySet<string>;
  modules?: readonly ModuleSpec[];
  // Pinned report IDENTITIES (reportIdentity.ts). Pinned groups come first
  // under EVERY sort, in the chosen order among themselves — that is what a pin
  // means, and it composes with grouping (pinned first within each section)
  // because sections keep item order. Keyed by identity, not report id, so a
  // pin survives regeneration.
  pinned?: ReadonlySet<string>;
  // How a group's identity is computed; injected so this module need not depend
  // on reportIdentity (the sidebar passes reportIdentity).
  identity?: (r: ReportMeta) => string;
}

// sortReportGroups returns a NEW array of the groups ordered by `sort`, keyed on
// each group's latest run (`runs[0]`, which the store already orders
// newest-first). Ties fall back to title, then id, so the order is total and
// stable across renders. Stale groups come first under "stale" and last under
// "stale-last", newest within each half; "title-desc" is "title" reversed.
export function sortReportGroups<T extends { runs: ReportMeta[] }>(
  groups: readonly T[],
  sort: ReportSort,
  ctx: SortContext = {},
): T[] {
  const latest = (g: T) => g.runs[0];
  const staleSHAs = ctx.staleSHAs ?? new Set<string>();
  const cmp: (a: ReportMeta, b: ReportMeta) => number = (() => {
    switch (sort) {
      case "oldest":
        return (a, b) => a.created_at.localeCompare(b.created_at) || byTitle(a, b);
      case "title":
        return byTitle;
      case "title-desc":
        return (a, b) => byTitle(b, a);
      case "module": {
        const byModule = sidebarModuleOrder(ctx.modules ?? []);
        return (a, b) => byModule(a, b) || byTitle(a, b);
      }
      case "stale":
        return (a, b) => {
          const sa = staleSHAs.has(a.sha) ? 0 : 1;
          const sb = staleSHAs.has(b.sha) ? 0 : 1;
          return sa - sb || byNewest(a, b);
        };
      case "stale-last":
        return (a, b) => {
          const sa = staleSHAs.has(a.sha) ? 0 : 1;
          const sb = staleSHAs.has(b.sha) ? 0 : 1;
          return sb - sa || byNewest(a, b);
        };
      default:
        return byNewest;
    }
  })();
  const pinned = ctx.pinned;
  const identity = ctx.identity;
  const pinRank = (r: ReportMeta) =>
    pinned && identity && pinned.has(identity(r)) ? 0 : 1;
  return [...groups]
    .filter((g) => g.runs.length > 0)
    .sort((a, b) => {
      const la = latest(a);
      const lb = latest(b);
      return pinRank(la) - pinRank(lb) || cmp(la, lb);
    });
}
