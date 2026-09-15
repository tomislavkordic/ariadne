import { describe, expect, it } from "vitest";
import { MAX_REPORT_ITEMS, buildPaletteItems } from "./paletteItems";
import type { Command } from "./components/CommandPalette";
import type { ReportMeta, SearchHit } from "./types";

const noop = () => {};
const cmd = (id: string, label: string, hint?: string): Command => ({ id, label, hint, run: noop });
const report = (over: Partial<ReportMeta>): ReportMeta =>
  ({
    id: "id",
    report_id: "overview",
    module_id: "overview",
    title: "Project overview",
    subject: "",
    sha: "0123456789abcdef",
    run_id: "run",
    kind: "markdown",
    ...over,
  }) as ReportMeta;
const hit = (report_id: string, line: number): SearchHit => ({
  report_id,
  title: "Project overview",
  module_id: "overview",
  line,
  snippet: "the needle",
});

const base = { commands: [] as Command[], reports: [] as ReportMeta[], hits: [] as SearchHit[], partialScan: false, query: "" };

describe("buildPaletteItems", () => {
  it("filters commands by a case-insensitive substring of the label", () => {
    const commands = [cmd("a", "Hide sidebar", "⌘B"), cmd("b", "Open settings")];
    const [sec] = buildPaletteItems({ ...base, commands, query: "side" });
    expect(sec.title).toBe("Commands");
    expect(sec.items.map((i) => i.action)).toEqual([{ kind: "command", id: "a" }]);
    expect(sec.items[0].hint).toBe("⌘B");
  });

  it("lists one row per report identity — the newest run — not every stored run", () => {
    const reports = [
      report({ id: "ov-3", run_id: "r3", sha: "ccccccc0000" }),
      report({ id: "tour-1", report_id: "codebase-tour", module_id: "codebase-tour", title: "Codebase tour" }),
      report({ id: "ov-2", run_id: "r2", sha: "bbbbbbb0000" }),
      report({ id: "ov-1", run_id: "r1", sha: "aaaaaaa0000" }),
    ];
    const [sec] = buildPaletteItems({ ...base, reports });
    expect(sec.title).toBe("Reports");
    expect(sec.items.map((i) => i.action)).toEqual([
      { kind: "report", id: "ov-3" },
      { kind: "report", id: "tour-1" },
    ]);
    expect(sec.items[0].sub).toBe("overview · ccccccc");
  });

  it("keeps subject-scoped reports apart", () => {
    const reports = [
      report({ id: "dd-a", report_id: "deep-dive", subject: "api.go", title: "Deep dive — api.go" }),
      report({ id: "dd-b", report_id: "deep-dive", subject: "cli.go", title: "Deep dive — cli.go" }),
    ];
    const [sec] = buildPaletteItems({ ...base, reports });
    expect(sec.items).toHaveLength(2);
  });

  it("applies the row cap AFTER deduplication", () => {
    const reports: ReportMeta[] = [];
    for (let i = 0; i < MAX_REPORT_ITEMS + 5; i++) {
      // two runs of each identity
      reports.push(report({ id: `m${i}-new`, report_id: `m${i}`, module_id: `m${i}`, title: `Module ${i}` }));
      reports.push(report({ id: `m${i}-old`, report_id: `m${i}`, module_id: `m${i}`, title: `Module ${i}` }));
    }
    const [sec] = buildPaletteItems({ ...base, reports });
    expect(sec.items).toHaveLength(MAX_REPORT_ITEMS);
    expect(sec.items.every((i) => i.key.endsWith("-new"))).toBe(true);
  });

  it("filters reports on title or module id", () => {
    const reports = [
      report({ id: "a", title: "Project overview", module_id: "overview" }),
      report({ id: "b", report_id: "api-surface", title: "API surface", module_id: "api-surface" }),
    ];
    expect(buildPaletteItems({ ...base, reports, query: "api" })[0].items.map((i) => i.key)).toEqual(["r:b"]);
    expect(buildPaletteItems({ ...base, reports, query: "over" })[0].items.map((i) => i.key)).toEqual(["r:a"]);
  });

  it("drops empty sections and names a partial scan in the hits title", () => {
    expect(buildPaletteItems(base)).toEqual([]);
    const hits = [hit("ov-3", 36)];
    const full = buildPaletteItems({ ...base, hits });
    expect(full.map((s) => s.title)).toEqual(["In reports"]);
    expect(full[0].items[0].sub).toBe("Project overview · line 36");
    expect(full[0].items[0].action).toEqual({ kind: "hit", hit: hits[0] });
    const partial = buildPaletteItems({ ...base, hits, partialScan: true });
    expect(partial[0].title).toBe("In reports (partial scan)");
  });
});
