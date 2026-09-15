import { describe, it, expect } from "vitest";
import { handbookCandidates } from "./handbookCandidates";
import type { ModuleSpec, ReportMeta } from "./types";

const meta = (over: Partial<ReportMeta>): ReportMeta => ({
  id: "",
  project_id: "p",
  module_id: "",
  report_id: "",
  title: "",
  kind: "markdown",
  sha: "abc1234",
  created_at: "2026-01-01T00:00:00Z",
  cost_usd: 0,
  file: "",
  ...over,
});

// Only id + category matter to handbookCandidates; cast a partial as ModuleSpec.
const mod = (id: string, category: string) => ({ id, category }) as ModuleSpec;

describe("handbookCandidates", () => {
  it("keeps the latest report per area, ordered by category (Start here first)", () => {
    const modules = [
      mod("security-map", "Risk & quality"),
      mod("overview", "Start here"),
    ];
    // As ListReports returns them: newest-first.
    const reports = [
      meta({ id: "r3", module_id: "security-map", report_id: "security-map", title: "Security" }),
      meta({ id: "r2", module_id: "overview", report_id: "overview", title: "Overview" }),
      meta({ id: "r1", module_id: "overview", report_id: "overview", title: "Overview" }), // older run, same area
    ];
    const got = handbookCandidates(reports, modules);
    // one per area — the older overview run (r1) is dropped
    expect(got.map((c) => c.meta.id)).toEqual(["r2", "r3"]);
    // Start here (overview) ordered before Risk & quality (security-map)
    expect(got.map((c) => c.category)).toEqual(["Start here", "Risk & quality"]);
  });

  it("treats c4's two diagrams (distinct report_id) as separate areas", () => {
    const modules = [mod("architecture", "Architecture")];
    const reports = [
      meta({ id: "ctx", module_id: "architecture", report_id: "architecture-context", title: "Context" }),
      meta({ id: "con", module_id: "architecture", report_id: "architecture-container", title: "Containers" }),
    ];
    expect(handbookCandidates(reports, modules)).toHaveLength(2);
  });

  it("labels a report whose module is unknown as 'Other'", () => {
    const reports = [meta({ id: "x", module_id: "gone", report_id: "gone", title: "Gone" })];
    expect(handbookCandidates(reports, [])[0].category).toBe("Other");
  });

  it("orders within a category by module position, not by title", () => {
    // `modules` arrives in the sidebar's order (backend sorts by weight, the
    // sidebar groups without re-sorting), so position IS the reading order the
    // specs declare. These titles sort the other way alphabetically, which is
    // exactly what this must not do.
    const modules = [
      mod("overview", "Start here"), // "Project overview" — weight 1
      mod("tour", "Start here"), // "Codebase tour"   — weight 2
    ];
    const reports = [
      meta({ id: "t", module_id: "tour", report_id: "tour", title: "Codebase tour" }),
      meta({ id: "o", module_id: "overview", report_id: "overview", title: "Project overview" }),
    ];
    expect(handbookCandidates(reports, modules).map((c) => c.meta.id)).toEqual([
      "o",
      "t",
    ]);
  });

  it("sorts an unplaceable module last within its category, not first", () => {
    // Both sides must land in the SAME category for this to test anything —
    // otherwise category rank decides and the position tiebreak never runs.
    // A module declaring no category also falls into "Other", so pit that
    // (placeable, position 0) against a report whose module is gone.
    // With `?? -1` the vanished one wins; with `?? Infinity` it goes last.
    const modules = [mod("uncategorized", "")];
    const reports = [
      meta({ id: "gone", module_id: "vanished", report_id: "v", title: "AAA sorts first" }),
      meta({ id: "placed", module_id: "uncategorized", report_id: "u", title: "ZZZ sorts last" }),
    ];
    const got = handbookCandidates(reports, modules);
    expect(got.map((c) => c.category)).toEqual(["Other", "Other"]);
    expect(got.map((c) => c.meta.id)).toEqual(["placed", "gone"]);
  });

  it("falls back to title for several subjects of one module", () => {
    // deep-dive topics share a module (one sidebar card, one position), so the
    // tiebreak has to keep them in a stable order of its own.
    const modules = [mod("deep-dive", "Concepts")];
    const reports = [
      meta({ id: "z", module_id: "deep-dive", report_id: "deep-dive", subject: "z.ts", title: "Deep dive: z.ts" }),
      meta({ id: "a", module_id: "deep-dive", report_id: "deep-dive", subject: "a.ts", title: "Deep dive: a.ts" }),
    ];
    expect(handbookCandidates(reports, modules).map((c) => c.meta.id)).toEqual([
      "a",
      "z",
    ]);
  });
});
