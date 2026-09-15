import { describe, expect, it } from "vitest";
import { prettyJson } from "./prettyJson";

describe("prettyJson", () => {
  it("indents a valid document with two spaces", () => {
    expect(prettyJson('{"a":1,"b":[true,null]}')).toEqual({
      text: '{\n  "a": 1,\n  "b": [\n    true,\n    null\n  ]\n}',
      parsed: true,
    });
  });
  it("returns the raw source, flagged, when the body is not JSON", () => {
    expect(prettyJson("{ not json")).toEqual({ text: "{ not json", parsed: false });
    expect(prettyJson("")).toEqual({ text: "", parsed: false });
  });
  it("keeps long string values intact (wrapping is the renderer's job)", () => {
    const long = "x".repeat(600);
    expect(prettyJson(`{"k":"${long}"}`).text).toContain(long);
  });
});
