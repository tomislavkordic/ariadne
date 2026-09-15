import { describe, expect, it } from "vitest";
import {
  latestWrites,
  patchTurnByAskId,
  qaThreadsReducer,
  type QaPendingWrite,
  type QaThreadsState,
} from "./qaThread";
import type { QaTurn } from "./types";

const turn = (t: Partial<QaTurn> & { q: string }): QaTurn => ({
  uid: "u-" + t.q,
  askId: "",
  asking: false,
  ...t,
});

describe("qaThreadsReducer", () => {
  const base: QaThreadsState = {
    threads: { r1: [turn({ uid: "t1", askId: "a1", q: "first" })] },
    pending: [],
  };

  it("set changes the threads and queues no write", () => {
    const out = qaThreadsReducer(base, {
      type: "set",
      updater: (t) => patchTurnByAskId(t, "r1", "a1", { activity: "thinking" }),
    });
    expect(out.threads.r1[0].activity).toBe("thinking");
    expect(out.pending).toEqual([]);
  });

  it("set with an unchanged result returns the same state object", () => {
    const out = qaThreadsReducer(base, {
      type: "set",
      updater: (t) => patchTurnByAskId(t, "r1", "nope", { a: "x" }),
    });
    expect(out).toBe(base);
  });

  it("set accepts a plain value like useState's setter", () => {
    const out = qaThreadsReducer(base, { type: "set", updater: {} });
    expect(out.threads).toEqual({});
    expect(out.pending).toEqual([]);
  });

  it("commit queues a snapshot of the changed thread with its reason", () => {
    const out = qaThreadsReducer(base, {
      type: "commit",
      projId: "p1",
      key: "r1",
      reason: "save",
      updater: (t) =>
        patchTurnByAskId(t, "r1", "a1", { a: "answer", asking: false }),
    });
    expect(out.pending).toHaveLength(1);
    expect(out.pending[0]).toMatchObject({ projId: "p1", key: "r1", reason: "save" });
    expect(out.pending[0].turns).toBe(out.threads.r1); // the exact array shown
    expect(out.pending[0].turns[0].a).toBe("answer");
  });

  it("commit that matches no turn queues nothing (the cross-project guard)", () => {
    // The "" thread was reset for a new project; an ask from the old project
    // resolves late. Persisting the CURRENT (empty) thread under the old
    // project's id would erase the old project's saved history.
    const reset: QaThreadsState = { threads: { "": [] }, pending: [] };
    const out = qaThreadsReducer(reset, {
      type: "commit",
      projId: "old",
      key: "",
      reason: "save",
      updater: (t) => patchTurnByAskId(t, "", "a-old", { a: "late answer" }),
    });
    expect(out).toBe(reset);
    expect(out.pending).toEqual([]);
  });

  it("commit snapshots a deleted-to-empty thread as [] so the file is emptied", () => {
    const out = qaThreadsReducer(base, {
      type: "commit",
      projId: "p1",
      key: "r1",
      reason: "delete",
      updater: (t) => ({ ...t, r1: [] }),
    });
    expect(out.pending[0]).toMatchObject({ reason: "delete", turns: [] });
  });

  it("commit appends, so a write queued between flushes is never lost", () => {
    const one = qaThreadsReducer(base, {
      type: "commit",
      projId: "p1",
      key: "r1",
      reason: "save",
      updater: (t) => patchTurnByAskId(t, "r1", "a1", { a: "first" }),
    });
    const two = qaThreadsReducer(one, {
      type: "commit",
      projId: "p1",
      key: "r2",
      reason: "save",
      updater: (t) => ({ ...t, r2: [turn({ q: "other" })] }),
    });
    expect(two.pending.map((p) => p.key)).toEqual(["r1", "r2"]);
  });

  it("flushed drops exactly the writes that were handed to the store", () => {
    const w = (key: string): QaPendingWrite => ({
      projId: "p",
      key,
      turns: [],
      reason: "save",
    });
    const state: QaThreadsState = {
      threads: {},
      pending: [w("a"), w("b"), w("c")],
    };
    // Two were flushed; a third landed in between and must survive.
    const out = qaThreadsReducer(state, { type: "flushed", count: 2 });
    expect(out.pending.map((p) => p.key)).toEqual(["c"]);
    expect(qaThreadsReducer(state, { type: "flushed", count: 0 })).toBe(state);
  });
});

describe("latestWrites", () => {
  it("keeps one write per (project, key), the last snapshot, and every distinct thread", () => {
    const w = (projId: string, key: string, q: string): QaPendingWrite => ({
      projId,
      key,
      turns: [turn({ q })],
      reason: "save",
    });
    const out = latestWrites([
      w("p1", "r1", "old"),
      w("p1", "", "ask"),
      w("p1", "r1", "new"),
      w("p2", "r1", "other"),
    ]);
    expect(out.map((o) => `${o.projId}/${o.key}:${o.turns[0].q}`)).toEqual([
      "p1/r1:new",
      "p1/:ask",
      "p2/r1:other",
    ]);
  });
});
