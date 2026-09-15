import { describe, expect, it } from "vitest";
import { startupProject } from "./startupProject";
import type { ProjectInfo } from "./types";

const p = (id: string): ProjectInfo =>
  ({ id, name: id, path: `/r/${id}`, added_at: "", head_sha: "" }) as ProjectInfo;

describe("startupProject", () => {
  it("keeps the remembered project when the registry still lists it", () => {
    expect(startupProject("b", [p("a"), p("b")])).toBe("b");
  });
  it("falls back to the first registered project for a stale or empty pref", () => {
    expect(startupProject("gone", [p("a"), p("b")])).toBe("a");
    expect(startupProject("", [p("a")])).toBe("a");
  });
  it("opens on nothing when no project is registered", () => {
    expect(startupProject("gone", [])).toBe("");
    expect(startupProject("", [])).toBe("");
  });
});
