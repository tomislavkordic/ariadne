import { describe, expect, it } from "vitest";
import { stepReport } from "./reportNav";

describe("stepReport", () => {
  const order = ["a", "b", "c"];
  it("steps within the list and stops at the ends", () => {
    expect(stepReport(order, "a", 1)).toBe("b");
    expect(stepReport(order, "b", -1)).toBe("a");
    expect(stepReport(order, "c", 1)).toBeNull();
    expect(stepReport(order, "a", -1)).toBeNull();
  });
  it("enters from either end when nothing (or something hidden) is open", () => {
    expect(stepReport(order, "", 1)).toBe("a");
    expect(stepReport(order, "", -1)).toBe("c");
    expect(stepReport(order, "filtered-out", 1)).toBe("a");
  });
  it("has nowhere to go on an empty list", () => {
    expect(stepReport([], "", 1)).toBeNull();
    expect(stepReport([], "a", -1)).toBeNull();
  });
});
