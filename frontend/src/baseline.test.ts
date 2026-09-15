import { describe, expect, it } from "vitest";
import { baselineConsumers } from "./baseline";
import type { ModuleSpec } from "./types";

const mod = (over: Partial<ModuleSpec>): ModuleSpec =>
  ({
    id: "m",
    name: "M",
    enabled: true,
    feeds: [],
    params: [],
    ...over,
  }) as ModuleSpec;

describe("baselineConsumers", () => {
  const modules = [
    mod({ id: "architecture", name: "Architecture (C4)" }),
    mod({
      id: "arch-drift",
      name: "Architecture drift",
      feeds: ["prior:architecture", "sinceprior:architecture"],
    }),
    mod({
      id: "schema-drift",
      name: "Schema drift",
      feeds: ["prior:data-model", "sinceprior:data-model"],
    }),
    mod({ id: "overview", name: "Project overview", feeds: ["gitlog"] }),
  ];

  it("returns exactly the modules that baseline on the source", () => {
    expect(baselineConsumers(modules, "architecture").map((m) => m.id)).toEqual(
      ["arch-drift"],
    );
    expect(baselineConsumers(modules, "data-model").map((m) => m.id)).toEqual([
      "schema-drift",
    ]);
  });

  it("is empty for a module nothing baselines on", () => {
    expect(baselineConsumers(modules, "overview")).toEqual([]);
  });

  it("matches a sinceprior-only declaration too", () => {
    const only = [mod({ id: "x", feeds: ["sinceprior:architecture"] })];
    expect(baselineConsumers(only, "architecture").map((m) => m.id)).toEqual([
      "x",
    ]);
  });

  it("excludes hidden modules — the eye toggle must not be bypassed by a side door", () => {
    const hidden = modules.map((m) =>
      m.id === "arch-drift" ? { ...m, enabled: false } : m,
    );
    expect(baselineConsumers(hidden, "architecture")).toEqual([]);
  });

  it("tolerates a spec with no feeds field", () => {
    const bare = [mod({ id: "y", feeds: null as unknown as string[] })];
    expect(baselineConsumers(bare, "architecture")).toEqual([]);
  });
});
