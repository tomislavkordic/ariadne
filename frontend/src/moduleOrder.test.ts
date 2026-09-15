import { describe, expect, it } from "vitest";
import { sidebarModuleOrder } from "./moduleOrder";
import type { ModuleSpec, ReportMeta } from "./types";

const mod = (id: string, category: string, enabled = true) =>
  ({ id, category, enabled }) as ModuleSpec;
const rep = (id: string, module_id: string, title = id) =>
  ({ id, module_id, title }) as ReportMeta;
const order = (mods: ModuleSpec[], reps: ReportMeta[]) =>
  [...reps].sort(sidebarModuleOrder(mods)).map((r) => r.id);

describe("sidebarModuleOrder", () => {
  // As ListModules returns them: weight→name within a category, categories
  // interleaved (the sidebar groups without re-sorting).
  const modules = [
    mod("security-map", "Risk & quality"),
    mod("overview", "Start here"),
    mod("tour", "Start here"),
    mod("architecture", "Architecture"),
  ];

  it("orders by category (categoryOrder), then by position within it", () => {
    const reps = [
      rep("sec", "security-map"),
      rep("tour", "tour"),
      rep("arch", "architecture"),
      rep("ov", "overview"),
    ];
    // Start here (overview before tour, by position) → Architecture → Risk & quality.
    expect(order(modules, reps)).toEqual(["ov", "tour", "arch", "sec"]);
  });

  it("puts hidden modules after every enabled one, keeping category order among them", () => {
    const mods = [
      mod("overview", "Start here", false), // hidden, but "first" category
      mod("security-map", "Risk & quality"),
      mod("architecture", "Architecture", false),
    ];
    const reps = [rep("arch", "architecture"), rep("sec", "security-map"), rep("ov", "overview")];
    // Enabled first (sec); then the hidden ones in category order — Start here
    // (overview) before Architecture — exactly as the Hidden section lists them.
    expect(order(mods, reps)).toEqual(["sec", "ov", "arch"]);
  });

  it("sorts a report whose module is gone last, never first", () => {
    const reps = [rep("gone", "vanished"), rep("sec", "security-map"), rep("ov", "overview")];
    expect(order(modules, reps)).toEqual(["ov", "sec", "gone"]);
  });

  it("breaks a same-module tie (deep-dive topics) by title", () => {
    const mods = [mod("deep-dive", "Concepts")];
    const reps = [
      rep("b", "deep-dive", "Deep dive: zeta.go"),
      rep("a", "deep-dive", "Deep dive: alpha.go"),
    ];
    expect(order(mods, reps)).toEqual(["a", "b"]);
  });

  it("treats an empty category as Other, sorted after the known ones", () => {
    const mods = [mod("misc", ""), mod("overview", "Start here")];
    const reps = [rep("m", "misc"), rep("ov", "overview")];
    expect(order(mods, reps)).toEqual(["ov", "m"]);
  });
});
