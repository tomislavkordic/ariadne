import { describe, expect, it } from "vitest";
import { parseLastParams, parseRecentParams, rememberRecent } from "./paramMemory";

describe("paramMemory", () => {
  it("keeps only string values from the last-used store", () => {
    expect(parseLastParams('{"from":"main","to":5,"x":null,"y":{"a":1}}')).toEqual({
      from: "main",
    });
  });

  it("treats a missing, malformed or non-object store as empty", () => {
    expect(parseLastParams("")).toEqual({});
    expect(parseLastParams("{not json")).toEqual({});
    expect(parseLastParams("null")).toEqual({});
    expect(parseLastParams("[1,2]")).toEqual({});
    expect(parseLastParams('"main"')).toEqual({});
    expect(parseRecentParams("42")).toEqual({});
  });

  it("keeps only string lists, and only their string members, from the recents store", () => {
    expect(parseRecentParams('{"from":["a",1,"b"],"to":"main","x":[]}')).toEqual({
      from: ["a", "b"],
      x: [],
    });
  });

  it("moves a submitted value to the front, dedupes, skips blanks and caps the list", () => {
    const recent = { from: ["b", "a", "c", "d", "e", "f"] };
    const next = rememberRecent(recent, { from: "a", to: "   " });
    expect(next.from).toEqual(["a", "b", "c", "d", "e", "f"]);
    expect(next.to).toBeUndefined();
    expect(rememberRecent(next, { from: "g" }).from).toEqual(["g", "a", "b", "c", "d", "e"]);
    expect(recent.from[0]).toBe("b"); // input untouched
  });
});
