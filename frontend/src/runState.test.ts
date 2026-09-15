import { describe, it, expect } from "vitest";
import { runKey, projectSlice, runCounts } from "./runState";

describe("runKey", () => {
  it("composes project and module into one key", () => {
    expect(runKey("proj-abc123", "overview")).toBe("proj-abc123 overview");
  });
  it("distinguishes the same module across projects", () => {
    expect(runKey("a", "overview")).not.toBe(runKey("b", "overview"));
  });
});

describe("projectSlice", () => {
  const map = {
    [runKey("A", "overview")]: "run-1",
    [runKey("A", "architecture")]: "run-2",
    [runKey("B", "overview")]: "run-3",
  };

  it("returns only the given project's entries, unprefixed", () => {
    expect(projectSlice(map, "A")).toEqual({ overview: "run-1", architecture: "run-2" });
  });
  it("excludes other projects (no cross-project bleed)", () => {
    // B is running 'overview'; A's slice must not show it (the mis-cancel bug).
    expect(projectSlice(map, "A").overview).toBe("run-1");
    expect(projectSlice(map, "B")).toEqual({ overview: "run-3" });
  });
  it("is empty for a project with no runs", () => {
    expect(projectSlice(map, "C")).toEqual({});
  });
  it("does not match a project id that is a prefix of another", () => {
    // "proj" must not slurp "project"'s entries.
    const m = {
      [runKey("proj", "x")]: "1",
      [runKey("project", "y")]: "2",
    };
    expect(projectSlice(m, "proj")).toEqual({ x: "1" });
  });
});

describe("runCounts", () => {
  const k = runKey;
  it("splits executing, slot-queued, and user-parked into three counts", () => {
    const pending = { [k("A", "m1")]: "r1", [k("A", "m2")]: "r2", [k("B", "m3")]: "r3" };
    const runStart = { [k("A", "m1")]: 123 };
    const parked = [k("B", "m3")];
    expect(runCounts(pending, runStart, parked)).toEqual({
      running: 1,
      queued: 1,
      parked: 1,
    });
  });

  it("never counts a parked run as running, even with a stale runStart entry", () => {
    // The paused handler removes runStart, but a race that leaves one behind
    // must not resurrect the spinner count: parked wins.
    const key = k("A", "m1");
    expect(runCounts({ [key]: "r1" }, { [key]: 123 }, [key])).toEqual({
      running: 0,
      queued: 0,
      parked: 1,
    });
  });

  it("is all zeros when nothing is pending", () => {
    expect(runCounts({}, { [k("A", "m1")]: 1 }, [])).toEqual({
      running: 0,
      queued: 0,
      parked: 0,
    });
  });
});

describe("runCounts and restored parks", () => {
  it("counts a park that was never enqueued this session (restored from parked.json)", () => {
    // A restored park is offered as a chip via App.ParkedRuns but is not in
    // `pending` — the summary line must still say "1 parked", or it disagrees
    // with the chip row under it.
    const parked = [runKey("A", "m1")];
    expect(runCounts({}, {}, parked)).toEqual({ running: 0, queued: 0, parked: 1 });
  });
});
