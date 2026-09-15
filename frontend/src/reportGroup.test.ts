import { describe, expect, it } from "vitest";
import {
  DEFAULT_REPORT_GROUP_BY,
  NOT_STALE_LABEL,
  REPORT_GROUPINGS,
  STALE_LABEL,
  groupReportGroups,
  parseReportGroupBy,
} from "./reportGroup";
import type { ModuleSpec, ReportMeta } from "./types";

const mod = (id: string, category: string, name = id, enabled = true) =>
  ({ id, category, name, enabled }) as ModuleSpec;
const rep = (id: string, module_id: string, sha = "head000") =>
  ({ id, module_id, title: id, sha, created_at: "2026-01-01T00:00:00Z" }) as ReportMeta;
const group = (...runs: ReportMeta[]) => ({ runs });
const shape = <T extends { runs: ReportMeta[] }>(
  sections: { key: string; label: string; items: T[] }[],
) => sections.map((s) => [s.label, s.items.map((g) => g.runs[0].id)]);

const modules = [
  mod("security-map", "Risk & quality", "Security map"),
  mod("overview", "Start here", "Project overview"),
  mod("deep-dive", "Concepts", "Deep dive"),
];
const ov = group(rep("ov", "overview"));
const sec = group(rep("sec", "security-map", "old0000"));
const dd1 = group(rep("dd1", "deep-dive"));
const dd2 = group(rep("dd2", "deep-dive", "old0000"));
// Arrives in some sort order (say, oldest first); grouping must keep it.
const input = [sec, dd2, ov, dd1];

describe("parseReportGroupBy", () => {
  it("accepts every declared option and falls back otherwise", () => {
    for (const o of REPORT_GROUPINGS) expect(parseReportGroupBy(o.value)).toBe(o.value);
    expect(parseReportGroupBy("bogus")).toBe(DEFAULT_REPORT_GROUP_BY);
    expect(parseReportGroupBy(null)).toBe(DEFAULT_REPORT_GROUP_BY);
  });
});

describe("groupReportGroups", () => {
  it("'none' is one header-less section in the incoming order", () => {
    expect(shape(groupReportGroups(input, "none"))).toEqual([["", ["sec", "dd2", "ov", "dd1"]]]);
    expect(groupReportGroups([], "none")).toEqual([]);
  });

  it("'category' orders sections by categoryOrder and keeps item order within", () => {
    expect(shape(groupReportGroups(input, "category", { modules }))).toEqual([
      ["Start here", ["ov"]],
      ["Concepts", ["dd2", "dd1"]],
      ["Risk & quality", ["sec"]],
    ]);
  });

  it("'category' files a report whose module is unknown under Other, last", () => {
    const gone = group(rep("gone", "vanished"));
    expect(shape(groupReportGroups([gone, ov], "category", { modules }))).toEqual([
      ["Start here", ["ov"]],
      ["Other", ["gone"]],
    ]);
  });

  it("'module' orders sections in the sidebar's order and labels them by module name", () => {
    expect(shape(groupReportGroups(input, "module", { modules }))).toEqual([
      ["Project overview", ["ov"]],
      ["Deep dive", ["dd2", "dd1"]],
      ["Security map", ["sec"]],
    ]);
  });

  it("'module' falls back to the id when the spec is gone", () => {
    const gone = group(rep("gone", "vanished"));
    expect(shape(groupReportGroups([gone], "module", { modules }))).toEqual([["vanished", ["gone"]]]);
  });

  it("'staleness' puts flagged reports first and labels the rest as not flagged, never current", () => {
    const staleSHAs = new Set(["old0000"]);
    expect(shape(groupReportGroups(input, "staleness", { staleSHAs }))).toEqual([
      [STALE_LABEL, ["sec", "dd2"]],
      [NOT_STALE_LABEL, ["ov", "dd1"]],
    ]);
    expect(NOT_STALE_LABEL.toLowerCase()).not.toContain("current");
    expect(NOT_STALE_LABEL.toLowerCase()).not.toContain("up to date");
  });

  it("'staleness' with no stale set yields only the not-flagged section", () => {
    expect(shape(groupReportGroups(input, "staleness"))).toEqual([
      [NOT_STALE_LABEL, ["sec", "dd2", "ov", "dd1"]],
    ]);
  });

  it("section order does not depend on the incoming order", () => {
    const a = shape(groupReportGroups([ov, sec, dd1], "category", { modules })).map((s) => s[0]);
    const b = shape(groupReportGroups([dd1, sec, ov], "category", { modules })).map((s) => s[0]);
    expect(a).toEqual(b);
  });

  it("does not mutate its input and drops empty groups", () => {
    const empty = { runs: [] as ReportMeta[] };
    const arr = [ov, empty];
    const out = groupReportGroups(arr, "category", { modules });
    expect(arr).toEqual([ov, empty]);
    expect(out.flatMap((s) => s.items)).toHaveLength(1);
  });
});
