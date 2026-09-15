import { describe, expect, it } from "vitest";
import {
  DEFAULT_LOG_LINES,
  MAX_LOG_LINES,
  MIN_LOG_LINES,
  firstLiveIndex,
  parseLogLimit,
  parseStoredLog,
  serializeLog,
  trimLog,
} from "./activityLog";
import type { LogLine } from "./components/BottomPanel";

const line = (key: number, over: Partial<LogLine> = {}): LogLine => ({
  key,
  time: "10:00:00",
  kind: "info",
  project: "express",
  projId: "p1",
  module: "overview",
  text: `line ${key}`,
  ...over,
});

describe("activity log persistence", () => {
  it("round-trips lines, marking every restored one and numbering above them", () => {
    const stored = serializeLog([line(3), line(4, { kind: "done", reportId: "r1" })]);
    const { lines, nextKey } = parseStoredLog(stored);
    expect(lines.map((l) => l.key)).toEqual([3, 4]);
    expect(lines.every((l) => l.restored)).toBe(true);
    expect(lines[1].reportId).toBe("r1");
    expect(nextKey).toBe(5);
  });

  it("keeps the ISO timestamp so a restored line can be dated, and tolerates its absence", () => {
    const stored = serializeLog([line(1, { at: "2026-09-04T12:05:28.000Z" }), line(2)]);
    const { lines } = parseStoredLog(stored);
    expect(lines[0].at).toBe("2026-09-04T12:05:28.000Z");
    expect(lines[1].at).toBeUndefined();
  });

  it("finds where live lines begin, or -1 when everything is restored", () => {
    const r = (k: number) => line(k, { restored: true });
    expect(firstLiveIndex([r(1), r(2), line(3), line(4)])).toBe(2);
    expect(firstLiveIndex([r(1), r(2)])).toBe(-1);
    expect(firstLiveIndex([line(1)])).toBe(0);
    expect(firstLiveIndex([])).toBe(-1);
  });

  it("does not persist the restored flag, so a line restored twice is still just restored", () => {
    const once = parseStoredLog(serializeLog([line(1)])).lines;
    const twice = parseStoredLog(serializeLog(once)).lines;
    expect(serializeLog(once)).not.toContain("restored");
    expect(twice[0].restored).toBe(true);
  });

  it("keeps only the newest DEFAULT_LOG_LINES unless told otherwise", () => {
    const many = Array.from({ length: DEFAULT_LOG_LINES + 20 }, (_, i) => line(i));
    const { lines } = parseStoredLog(serializeLog(many));
    expect(lines.length).toBe(DEFAULT_LOG_LINES);
    expect(lines[0].key).toBe(20);
    // A configured window applies on the way out AND on the way back in: a
    // limit lowered after a long session trims the restore too.
    expect(parseStoredLog(serializeLog(many, 1000), 1000).lines.length).toBe(many.length);
    expect(parseStoredLog(serializeLog(many, 1000), 60).lines.length).toBe(60);
    expect(trimLog([1, 2, 3], 5)).toEqual([1, 2, 3]);
    expect(trimLog([1, 2, 3], 2)).toEqual([2, 3]);
  });

  it("bounds the persisted copy in UTF-16 code units (the quota's unit), dropping the oldest lines first", () => {
    const long = Array.from({ length: 40 }, (_, i) => line(i, { text: "x".repeat(1000) }));
    const json = serializeLog(long, 1000, 5000);
    expect(json.length).toBeLessThanOrEqual(5000);
    const { lines } = parseStoredLog(json);
    expect(lines.length).toBeGreaterThan(0);
    expect(lines.length).toBeLessThan(40);
    expect(lines[lines.length - 1].key).toBe(39); // the newest survives
    expect(lines[0].key).toBe(40 - lines.length); // a contiguous tail
    // Under the budget nothing is cut, and the output is plain JSON.
    expect(JSON.parse(serializeLog(long.slice(0, 2), 1000, 5000))).toHaveLength(2);
    expect(serializeLog([], 1000)).toBe("[]");
  });

  it("clamps the configured limit and falls back to the default for junk", () => {
    expect(parseLogLimit("")).toBe(DEFAULT_LOG_LINES);
    expect(parseLogLimit("abc")).toBe(DEFAULT_LOG_LINES);
    expect(parseLogLimit("1000")).toBe(1000);
    expect(parseLogLimit("1000.9")).toBe(1000);
    expect(parseLogLimit("1")).toBe(MIN_LOG_LINES);
    expect(parseLogLimit("999999")).toBe(MAX_LOG_LINES);
  });

  it("yields nothing for malformed storage and skips bad lines", () => {
    expect(parseStoredLog("")).toEqual({ lines: [], nextKey: 0 });
    expect(parseStoredLog("{not json")).toEqual({ lines: [], nextKey: 0 });
    expect(parseStoredLog('{"a":1}')).toEqual({ lines: [], nextKey: 0 });
    const mixed = JSON.stringify([
      { key: 1, time: "t", kind: "info", text: "ok" },
      { key: "x", time: "t", kind: "info", text: "bad key" },
      { key: 2, time: "t", kind: "shout", text: "bad kind" },
      null,
    ]);
    const { lines, nextKey } = parseStoredLog(mixed);
    expect(lines.map((l) => l.text)).toEqual(["ok"]);
    expect(nextKey).toBe(2);
  });
});
