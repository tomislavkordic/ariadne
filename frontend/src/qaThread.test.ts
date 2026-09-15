import { describe, expect, it } from "vitest";
import {
  nextTurnUid,
  patchTurnByAskId,
  patchTurnByUid,
  type QaThreads,
  parseSavedTurns,
  askTerminalPatch,
  askTurnState,
  attachAskCiteStatus,
  lateAskPatch,
  rememberAskTerminal,
  RELAUNCH_INTERRUPTED,
  RECENT_ASK_TERMINALS,
  type RecentAskTerminal,
} from "./qaThread";
import type { QaTurn } from "./types";

const turn = (t: Partial<QaTurn> & { q: string }): QaTurn => ({
  uid: "u-" + t.q,
  askId: "",
  asking: false,
  ...t,
});

describe("patchTurnByAskId", () => {
  it("patches the turn the engine named", () => {
    const threads: QaThreads = {
      r1: [turn({ uid: "t1", askId: "a1", q: "first" }), turn({ uid: "t2", askId: "a2", q: "second" })],
    };
    const out = patchTurnByAskId(threads, "r1", "a2", { a: "answer" });
    expect(out.r1[1].a).toBe("answer");
    expect(out.r1[0].a).toBeUndefined();
  });

  it("is a no-op for an unknown thread or id, returning the same object", () => {
    const threads: QaThreads = { r1: [turn({ uid: "t1", askId: "a1", q: "q" })] };
    expect(patchTurnByAskId(threads, "nope", "a1", { a: "x" })).toBe(threads);
    expect(patchTurnByAskId(threads, "r1", "gone", { a: "x" })).toBe(threads);
  });

  it("never matches an in-flight turn, whose askId is empty", () => {
    // Two turns waiting for ids both carry "" — an event with no id must patch
    // NEITHER — patching the first would be wrong: an id-less event names no turn.
    const threads: QaThreads = {
      r1: [turn({ uid: "t1", asking: true, q: "a" }), turn({ uid: "t2", asking: true, q: "b" })],
    };
    expect(patchTurnByAskId(threads, "r1", "", { a: "x" })).toBe(threads);
  });
});

describe("patchTurnByUid", () => {
  it("finds its own turn even after an earlier one was deleted", () => {
    // A positional scan for "the last turn still asking with no askId" would
    // land on t9 — the newer question — and hand it the older ask's id.
    const threads: QaThreads = {
      r1: [
        turn({ uid: "t7", askId: "a7", q: "answered", a: "yes" }),
        turn({ uid: "t9", asking: true, q: "newest, still waiting" }),
      ],
    };
    const out = patchTurnByUid(threads, "r1", "t7", { a: "corrected" });
    expect(out.r1[0].a).toBe("corrected");
    expect(out.r1[1].a).toBeUndefined();
    expect(out.r1[1].askId).toBe("");
  });

  it("is a no-op when its turn was deleted mid-flight", () => {
    // The turn this ask belongs to is gone. Patching ANY other row here is what
    // would put one question's answer under a different question; the identity
    // match makes it nothing instead.
    const threads: QaThreads = {
      r1: [turn({ uid: "t9", asking: true, q: "asked after the delete" })],
    };
    expect(patchTurnByUid(threads, "r1", "t7", { askId: "a7" })).toBe(threads);
  });

  it("targets the fresh turn, not a rehydrated one that reused the number", () => {
    // uid IS persisted (persist() stringifies whole turns), and the counter
    // restarts at 0 each launch — so a thread saved last session comes back
    // holding "t1" and this session's first question would mint "t1" too.
    // findIndex takes the FIRST match, so under a bare counter the new askId
    // would land on the OLD turn, its stored answer would be overwritten on
    // ask:done, and the real turn would spin `asking` forever. The nonce keeps
    // the eras apart.
    const fresh = nextTurnUid();
    const threads: QaThreads = {
      r1: [
        turn({ uid: "t1", askId: "old-ask", q: "asked last session", a: "kept" }),
        turn({ uid: fresh, asking: true, q: "asked now" }),
      ],
    };
    const out = patchTurnByUid(threads, "r1", fresh, { askId: "a1" });
    expect(out.r1[0].askId).toBe("old-ask"); // untouched
    expect(out.r1[0].a).toBe("kept"); // answer not clobbered
    expect(out.r1[1].askId).toBe("a1");
  });

  it("also handles a restored turn that carries no uid", () => {
    // A .qa.json turn may carry no uid at all; undefined must never match.
    const fresh = nextTurnUid();
    const threads: QaThreads = {
      r1: [turn({ askId: "old", q: "from disk" }), turn({ uid: fresh, asking: true, q: "live" })],
    };
    const out = patchTurnByUid(threads, "r1", fresh, { askId: "a1" });
    expect(out.r1[0].askId).toBe("old");
    expect(out.r1[1].askId).toBe("a1");
  });
});

describe("nextTurnUid", () => {
  it("is unique within a session", () => {
    const ids = Array.from({ length: 100 }, nextTurnUid);
    expect(new Set(ids).size).toBe(100);
  });

  it("cannot equal a sequence number persisted by an earlier session", () => {
    // The whole point: another launch's counter also starts at 1, so the
    // sequence part WILL repeat. Only the nonce keeps the full id disjoint.
    const ids = Array.from({ length: 20 }, nextTurnUid);
    for (const id of ids) {
      expect(id).not.toMatch(/^t\d+$/); // the nonce is present, not a bare counter
      expect(ids.filter((x) => x === id)).toHaveLength(1);
    }
    // A different session's ids share the counter but not the nonce.
    const otherSession = ids.map((id) => id.replace(/^t[a-z0-9]+-/, "tzzzzzz-"));
    expect(ids.some((id) => otherSession.includes(id))).toBe(false);
  });
});

describe("parseSavedTurns", () => {
  it("keeps well-formed turns, drops the rest, and returns [] for a non-array or bad JSON", () => {
    const turns = parseSavedTurns(
      JSON.stringify([
        { uid: "u1", askId: "old", q: "why?", a: "because", asking: false, cost: 0.1 },
        { q: 5 },
        "junk",
        null,
      ]),
      () => "minted",
    );
    expect(turns).toHaveLength(1);
    expect(turns[0]).toMatchObject({ uid: "u1", askId: "", q: "why?", a: "because", asking: false, cost: 0.1 });
    expect(parseSavedTurns('{"q":"obj"}')).toEqual([]);
    expect(parseSavedTurns("not json")).toEqual([]);
  });

  it("settles a turn persisted mid-ask: not asking, with the relaunch error, askId dropped", () => {
    const [t] = parseSavedTurns(
      JSON.stringify([{ uid: "u2", askId: "ask-9", q: "pending?", asking: true, activity: "thinking…" }]),
    );
    expect(t.asking).toBe(false);
    expect(t.error).toBe(RELAUNCH_INTERRUPTED);
    expect(t.askId).toBe("");
    expect(t.activity).toBeUndefined();
  });

  it("mints a uid for a legacy turn saved without one", () => {
    const [t] = parseSavedTurns(JSON.stringify([{ q: "old", a: "answer" }]), () => "fresh");
    expect(t.uid).toBe("fresh");
  });
});

describe("askTerminalPatch / rememberAskTerminal", () => {
  const status = { ask_id: "a1", project_id: "p", report_id: "r", answer: "yes", tokens_in: 2, tokens_out: 3 };
  it("builds the done and error patches", () => {
    expect(askTerminalPatch(status, "done")).toMatchObject({ a: "yes", tokens: 5, asking: false });
    expect(askTerminalPatch({ ...status, error: "boom" }, "error")).toMatchObject({ error: "boom", asking: false });
    expect(askTerminalPatch({ ...status, error: undefined }, "error").error).toBe("failed");
  });
  it("keeps the newest RECENT_ASK_TERMINALS entries", () => {
    const m = new Map();
    for (let i = 0; i < RECENT_ASK_TERMINALS + 5; i++)
      rememberAskTerminal(m, "done", { ...status, ask_id: `a${i}` });
    expect(m.size).toBe(RECENT_ASK_TERMINALS);
    expect(m.has("a0")).toBe(false);
    expect(m.has(`a${RECENT_ASK_TERMINALS + 4}`)).toBe(true);
  });
});


describe("askTurnState / attachAskCiteStatus / lateAskPatch", () => {
  const status = { ask_id: "a1", project_id: "p", report_id: "r", answer: "see main.go:3" };
  const threads = {
    r: [
      { uid: "t1", askId: "a0", q: "old", a: "done", asking: false },
      { uid: "t2", askId: "", q: "new", asking: true },
    ],
  };
  it("names the turn that carries the askId as attached", () => {
    expect(askTurnState(threads, "r", "a0")).toBe("attached");
  });
  it("names a thread with an id-less asking turn as awaiting-id", () => {
    // The terminal outran beginAsk's attach: the turn exists, its id is "".
    expect(askTurnState(threads, "r", "a1")).toBe("awaiting-id");
  });
  it("names a turn no thread holds as gone", () => {
    expect(askTurnState(threads, "other", "a1")).toBe("gone");
    expect(askTurnState({ r: [threads.r[0]] }, "r", "a1")).toBe("gone");
    expect(askTurnState(threads, "r", "")).toBe("gone");
  });
  it("attaches the verification to a remembered terminal and reports a missing one", () => {
    const m = new Map<string, RecentAskTerminal>();
    rememberAskTerminal(m, "done", status);
    const cites = { "main.go:3": { status: "ok" } };
    expect(attachAskCiteStatus(m, "a1", cites)).toBe(true);
    expect(m.get("a1")?.citeStatus).toBe(cites);
    // Already replayed (deleted) or evicted: nothing to attach to.
    expect(attachAskCiteStatus(m, "a9", cites)).toBe(false);
  });
  it("replays the terminal patch with the stashed citations, or without when none landed", () => {
    const cites = { "main.go:3": { status: "broken" } };
    expect(lateAskPatch({ kind: "done", status, citeStatus: cites })).toMatchObject({
      a: "see main.go:3",
      asking: false,
      citeStatus: cites,
    });
    const bare = lateAskPatch({ kind: "done", status });
    expect(bare.a).toBe("see main.go:3");
    expect("citeStatus" in bare).toBe(false);
    expect(lateAskPatch({ kind: "error", status: { ...status, error: "boom" }, citeStatus: cites })).toMatchObject({
      error: "boom",
      citeStatus: cites,
    });
  });
});
