import { beforeEach, describe, expect, it, vi } from "vitest";

// The two bridge calls are stubbed with hand-settled promises so the test can
// hold one write open and watch whether the next one for the SAME thread
// waits for it.
const saveQA = vi.fn<(p: string, r: string, d: string) => Promise<void>>();
const saveProjectQA = vi.fn<(p: string, d: string) => Promise<void>>();
vi.mock("./api", () => ({
  SaveQA: (...a: [string, string, string]) => saveQA(...a),
  SaveProjectQA: (...a: [string, string]) => saveProjectQA(...a),
}));

const { persist } = await import("./qaPersist");
type Deferred = { promise: Promise<void>; resolve: () => void; reject: (e: unknown) => void };
const deferred = (): Deferred => {
  let resolve!: () => void, reject!: (e: unknown) => void;
  const promise = new Promise<void>((res, rej) => ((resolve = res), (reject = rej)));
  return { promise, resolve, reject };
};
const tick = () => new Promise((r) => setTimeout(r, 0));

describe("persist", () => {
  beforeEach(() => {
    saveQA.mockReset();
    saveProjectQA.mockReset();
  });

  it("serialises writes to one thread so an older snapshot cannot land last", async () => {
    const first = deferred(), second = deferred();
    saveQA.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    persist("p", "r", [], () => {});
    persist("p", "r", [], () => {});
    await tick();
    expect(saveQA).toHaveBeenCalledTimes(1); // the second waits
    first.resolve();
    await tick();
    expect(saveQA).toHaveBeenCalledTimes(2);
    second.resolve();
  });

  it("lets different threads write concurrently", async () => {
    saveQA.mockReturnValue(deferred().promise);
    saveProjectQA.mockReturnValue(deferred().promise);
    persist("p", "a", [], () => {});
    persist("p", "b", [], () => {});
    persist("p", "", [], () => {});
    await tick();
    expect(saveQA).toHaveBeenCalledTimes(2);
    expect(saveProjectQA).toHaveBeenCalledTimes(1);
  });

  it("reports a failed write and still runs the next one", async () => {
    const first = deferred(), second = deferred();
    saveQA.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const errs: string[] = [];
    persist("p", "r", [], (m) => errs.push(m));
    persist("p", "r", [], (m) => errs.push(m));
    first.reject(new Error("disk full"));
    await tick();
    expect(errs).toEqual(["Error: disk full"]);
    expect(saveQA).toHaveBeenCalledTimes(2);
    second.resolve();
  });

  it("keeps only the newest 200 turns on disk", async () => {
    saveQA.mockReturnValue(Promise.resolve());
    const turns = Array.from({ length: 250 }, (_, i) => ({ uid: String(i) }));
    persist("p", "r", turns as never, () => {});
    await tick();
    const saved = JSON.parse(saveQA.mock.calls[0][2]) as { uid: string }[];
    expect(saved).toHaveLength(200);
    expect(saved[0].uid).toBe("50");
  });
});
