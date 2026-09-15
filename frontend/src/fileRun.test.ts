import { describe, expect, it } from "vitest";
import { fileRunPlan } from "./fileRun";
import type { ModuleSpec } from "./types";

const mod = (over: Partial<ModuleSpec>): ModuleSpec =>
  ({
    id: "m",
    name: "M",
    description: "",
    kind: "markdown",
    category: "Custom",
    weight: 1,
    enabled: true,
    params: [],
    feeds: [],
    allowed_tools: [],
    reports: [],
    subject_param: "",
    file_param: "",
    ...over,
  }) as ModuleSpec;

describe("fileRunPlan", () => {
  // The picked path must land on the param the MODULE names, never on a
  // hardcoded "topic". Routing a picker through ExplainFile hardcodes deep-dive
  // + "topic", which reduces a custom module's own file_param to a "show the
  // button" flag and runs deep-dive from that module's card.
  it("binds the path to the module's own file_param", () => {
    const deepDive = mod({
      id: "deep-dive",
      file_param: "topic",
      params: [{ name: "topic", label: "", type: "string", default: "", required: true }],
    });
    expect(fileRunPlan(deepDive, "internal/api/api.go")?.params).toEqual({
      topic: "internal/api/api.go",
    });

    // A different module, a differently-named param: nothing about "topic" is
    // special, which is the whole point of the capability being spec data.
    const custom = mod({
      id: "audit",
      file_param: "target",
      params: [{ name: "target", label: "", type: "string", default: "", required: true }],
    });
    expect(fileRunPlan(custom, "src/x.ts")?.params).toEqual({ target: "src/x.ts" });
  });

  it("has nothing to plan for a module without the affordance", () => {
    expect(fileRunPlan(mod({}), "a.go")).toBeNull();
  });

  // deep-dive's shape: the file param is the only required one, so the run fires
  // straight away — picking a file is the whole interaction.
  it("runs directly when the file supplies every required param", () => {
    const m = mod({
      file_param: "topic",
      params: [
        { name: "topic", label: "", type: "string", default: "", required: true },
        // Optional, and defaulted by the spec — not a reason to stop and ask.
        { name: "depth", label: "", type: "select", default: "normal", options: ["normal", "deep"], required: false },
      ],
    });
    expect(fileRunPlan(m, "a.go")?.needsForm).toBe(false);
  });

  // A module needing a second input must not fail AFTER the user picked a file:
  // resolveParams would refuse the run for the missing required value.
  it("opens the form when another required param is unsupplied", () => {
    const m = mod({
      file_param: "target",
      params: [
        { name: "target", label: "", type: "string", default: "", required: true },
        { name: "audience", label: "", type: "string", default: "", required: true },
      ],
    });
    const plan = fileRunPlan(m, "a.go");
    expect(plan?.needsForm).toBe(true);
    // The picked path still rides along, so the form opens prefilled rather than
    // making the user type the path they just chose.
    expect(plan?.params).toEqual({ target: "a.go" });
  });
});
