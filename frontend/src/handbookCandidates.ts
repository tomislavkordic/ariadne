import type { ModuleSpec, ReportMeta } from "./types";
import { reportIdentity } from "./reportIdentity";
import { sidebarModuleOrder } from "./moduleOrder";
import type { HandbookCandidate } from "./components/ExportHandbookDialog";

// The handbook's candidate sections: the latest report per area (reportIdentity;
// reports arrive newest-first), in THE SIDEBAR'S ORDER (moduleOrder.ts — the
// one definition the Modules tab, this reading path and the Reports list's
// "Module" sort all share). Shared by the curation dialog (what to offer) and
// the export (filter by the user's picks), so the two never drift.
//
// Matching the sidebar is what makes this a reading path rather than just a
// grouping. Specs declare a `weight` precisely to say what to read first —
// overview before codebase tour, C4 before import graph — and the backend sorts
// ListModules by it, which the sidebar then groups without re-sorting. Ordering
// sections by TITLE instead would silently discard that: it would put "API
// surface" ahead of "Architecture (C4)" and "Deep dive" ahead of "Domain
// glossary", so the handbook would open on whichever section sorts first
// alphabetically.
export function handbookCandidates(
  reports: ReportMeta[],
  modules: ModuleSpec[],
): HandbookCandidate[] {
  const latest = new Map<string, ReportMeta>();
  for (const r of reports) {
    const k = reportIdentity(r);
    if (!latest.has(k)) latest.set(k, r);
  }
  const catById = new Map(modules.map((m) => [m.id, m.category || "Other"]));
  const catOf = (r: ReportMeta) => catById.get(r.module_id) ?? "Other";
  const metas = [...latest.values()].sort(sidebarModuleOrder(modules));
  return metas.map((m) => ({ meta: m, category: catOf(m) }));
}
