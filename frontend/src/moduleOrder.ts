import type { ModuleSpec, ReportMeta } from "./types";
import { orderCategories } from "./categoryOrder";

// THE sidebar's module order, as a comparator over reports: enabled modules
// before hidden ones (the Modules tab gathers hidden modules in a trailing
// "Hidden" section), categories by orderCategories, and within a category the
// position in `modules` — which the backend already sorted weight→name, so the
// `weight` a spec declares to mean "read this first" is honoured. A report whose
// module is gone (spec deleted, another project's) sorts after everything
// placed, never at -1. Same module, several subjects (deep-dive topics): the
// sidebar shows one card and has no opinion, so title keeps it deterministic.
//
// One definition, because three surfaces promise "the sidebar's own order" —
// the Modules tab, the handbook's reading path, and the Reports list's
// "Module" sort — and a second copy of this rule is how they start to differ.
export function sidebarModuleOrder(
  modules: readonly ModuleSpec[],
): (a: ReportMeta, b: ReportMeta) => number {
  // One pass over modules, then O(1) lookups from inside the comparator.
  const byId = new Map(modules.map((m, i) => [m.id, { spec: m, pos: i }]));
  const catRank = new Map(
    orderCategories(modules.map((m) => m.category || "Other")).map((c, i) => [c, i]),
  );
  const key = (r: ReportMeta) => {
    const e = byId.get(r.module_id);
    if (!e) return { hidden: 1, cat: Infinity, pos: Infinity };
    return {
      hidden: e.spec.enabled ? 0 : 1,
      cat: catRank.get(e.spec.category || "Other") ?? Infinity,
      pos: e.pos,
    };
  };
  return (a, b) => {
    const ka = key(a);
    const kb = key(b);
    return (
      ka.hidden - kb.hidden ||
      ka.cat - kb.cat ||
      ka.pos - kb.pos ||
      a.title.localeCompare(b.title)
    );
  };
}
