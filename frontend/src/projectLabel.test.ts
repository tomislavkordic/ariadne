import { describe, expect, it } from "vitest";
import { pickerLabel, shortPath } from "./projectLabel";
import type { ProjectInfo } from "./types";

const proj = (id: string, path: string): ProjectInfo => ({
  id,
  name: path.split(/[\\/]/).pop()!,
  path,
  added_at: "",
  head_sha: "",
});

describe("shortPath", () => {
  it("abbreviates the home directory on all three platforms", () => {
    expect(shortPath("/Users/t/Desktop/api")).toBe("~/Desktop/api");
    expect(shortPath("/home/t/src/api")).toBe("~/src/api");
    expect(shortPath("C:\\Users\\t\\src\\api")).toBe("~\\src\\api");
  });
  it("leaves paths outside a home directory alone", () => {
    expect(shortPath("/srv/repos/api")).toBe("/srv/repos/api");
    expect(shortPath("/Users")).toBe("/Users");
  });
});

describe("pickerLabel", () => {
  const work = proj("a", "/Users/t/work/api");
  const play = proj("b", "/Users/t/play/api");
  const zed = proj("c", "/Users/t/zed");
  it("shows a unique name bare", () => {
    expect(pickerLabel([work, play, zed], zed)).toBe("zed");
    expect(pickerLabel([work], work)).toBe("api");
  });
  it("prefixes the parent folder only when names collide", () => {
    expect(pickerLabel([work, play, zed], work)).toBe("work/api");
    expect(pickerLabel([work, play, zed], play)).toBe("play/api");
  });
  it("falls back to the bare name when there is no parent to show", () => {
    const root = proj("r", "/api");
    expect(pickerLabel([root, work], root)).toBe("api");
  });
});
