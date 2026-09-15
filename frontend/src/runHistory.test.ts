import { describe, expect, it } from "vitest";
import { failedRunMarks, filterRuns, outcomeLabel } from "./runHistory";
import type { ReportMeta, RunRecord } from "./types";

const rec = (over: Partial<RunRecord> & { module_id: string; outcome: RunRecord["outcome"] }): RunRecord => ({
  run_id: `run-${over.module_id}-${over.finished_at ?? "x"}`,
  project_id: "p1",
  started_at: "2026-09-03T10:00:00Z",
  finished_at: "2026-09-03T10:05:00Z",
  duration_ms: 0,
  wall_ms: 0,
  cost_usd: 0,
  tokens_in: 0,
  tokens_out: 0,
  tokens_cached: 0,
  ...over,
});

const report = (module_id: string, created_at: string): ReportMeta =>
  ({ id: `r-${module_id}-${created_at}`, module_id, created_at } as unknown as ReportMeta);

describe("failedRunMarks", () => {
  it("marks a module whose newest run failed, with the error in the tooltip", () => {
    const marks = failedRunMarks(
      [rec({ module_id: "overview", outcome: "failed", error: "boom" })],
      [],
    );
    expect(Object.keys(marks)).toEqual(["overview"]);
    expect(marks.overview).toContain("Last run failed");
    expect(marks.overview).toContain("boom");
  });

  it("uses only the FIRST record per module — RunHistory is newest-first, and array order is the contract", () => {
    // The timestamps deliberately DISAGREE with the array order: the failed
    // record carries the later finished_at. Array order wins, so no mark —
    // pinning that the function trusts the backend's newest-first ordering
    // rather than re-sorting (a fixture where both orders agree cannot tell
    // the two rules apart).
    const marks = failedRunMarks(
      [
        rec({ module_id: "overview", outcome: "done", finished_at: "2026-09-03T10:05:00Z" }),
        rec({ module_id: "overview", outcome: "failed", finished_at: "2026-09-03T12:00:00Z" }),
      ],
      [],
    );
    expect(marks).toEqual({});
  });

  it("drops the mark once a report of that module was saved AFTER the failure", () => {
    const records = [rec({ module_id: "tour", outcome: "timed_out", finished_at: "2026-09-03T10:05:00Z" })];
    expect(failedRunMarks(records, [report("tour", "2026-09-03T09:00:00Z")])).toHaveProperty("tour");
    expect(failedRunMarks(records, [report("tour", "2026-09-03T11:00:00Z")])).toEqual({});
    // Another module's newer report says nothing about this one.
    expect(failedRunMarks(records, [report("overview", "2026-09-03T11:00:00Z")])).toHaveProperty("tour");
  });

  it("names the outcome the way the UI does", () => {
    expect(outcomeLabel("timed_out")).toBe("timed out");
    expect(outcomeLabel("canceled")).toBe("canceled");
    expect(outcomeLabel("done")).toBe("finished");
    const marks = failedRunMarks([rec({ module_id: "x", outcome: "canceled" })], []);
    expect(marks.x.startsWith("Last run canceled")).toBe(true);
  });
});

describe("filterRuns", () => {
  const rec = (over: Partial<RunRecord>): RunRecord =>
    ({
      run_id: "r", project_id: "p1", module_id: "overview", agent: "claude-code", model: "opus",
      outcome: "done", started_at: "2026-01-01T00:00:00Z", finished_at: "2026-01-01T00:01:00Z",
      duration_ms: 0, wall_ms: 0, cost_usd: 0, tokens_in: 0, tokens_out: 0, tokens_cached: 0,
      ...over,
    }) as RunRecord;
  const recs = [
    rec({ run_id: "a", module_id: "overview" }),
    rec({ run_id: "b", module_id: "deep-dive", outcome: "timed_out", error: "timed out after 30m" }),
    rec({ run_id: "c", module_id: "api-surface", agent: "codex", model: "gpt-5", project_id: "p2" }),
  ];
  const name = (id: string) => (id === "p2" ? "masterfb-api" : "express");
  it("matches module, agent, model, outcome label, error and project name, case-insensitively", () => {
    expect(filterRuns(recs, "", name).map((r) => r.run_id)).toEqual(["a", "b", "c"]);
    expect(filterRuns(recs, "DEEP", name).map((r) => r.run_id)).toEqual(["b"]);
    expect(filterRuns(recs, "timed out", name).map((r) => r.run_id)).toEqual(["b"]); // the label, not "timed_out"
    expect(filterRuns(recs, "codex", name).map((r) => r.run_id)).toEqual(["c"]);
    expect(filterRuns(recs, "gpt", name).map((r) => r.run_id)).toEqual(["c"]);
    expect(filterRuns(recs, "masterfb", name).map((r) => r.run_id)).toEqual(["c"]);
    expect(filterRuns(recs, "30m", name).map((r) => r.run_id)).toEqual(["b"]);
    expect(filterRuns(recs, "nothing", name)).toEqual([]);
  });
  it("does not mutate its input", () => {
    const copy = [...recs];
    filterRuns(recs, "x", name);
    expect(recs).toEqual(copy);
  });
});
