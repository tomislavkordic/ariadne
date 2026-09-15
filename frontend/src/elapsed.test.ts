import { describe, expect, it } from "vitest";
import { fmtElapsed } from "./elapsed";

describe("fmtElapsed", () => {
  it("shows seconds under a minute, never negative", () => {
    expect(fmtElapsed(0)).toBe("0s");
    expect(fmtElapsed(42_400)).toBe("42s");
    expect(fmtElapsed(-5000)).toBe("0s");
    expect(fmtElapsed(59_999)).toBe("59s");
  });
  it("switches to m:ss at a minute, zero-padding the seconds", () => {
    expect(fmtElapsed(60_000)).toBe("1:00");
    expect(fmtElapsed(83_000)).toBe("1:23");
    expect(fmtElapsed(605_000)).toBe("10:05");
  });
  it("switches to h:mm:ss at an hour instead of running the minutes up", () => {
    expect(fmtElapsed(3_600_000)).toBe("1:00:00");
    expect(fmtElapsed(3_665_000)).toBe("1:01:05");
    expect(fmtElapsed(7_200_000 + 15 * 60_000 + 9_000)).toBe("2:15:09");
  });
});
