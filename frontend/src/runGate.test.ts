import { describe, expect, it } from "vitest";
import { startRunDecision } from "./runGate";
import type { ModuleSpec } from "./types";

const mod = (over: Partial<ModuleSpec> & { id: string }): ModuleSpec =>
  ({ name: over.id, enabled: true, origin: "builtin", ...over }) as ModuleSpec;

const builtin = mod({ id: "overview" });
// A repo module that REPLACES the built-in: same id, project origin, overrides set.
const shadow = mod({ id: "overview", origin: "project", overrides: "builtin" });
// A repo's own NEW module shadows nothing.
const repoNew = mod({ id: "team-checks", origin: "project" });

describe("startRunDecision", () => {
  it("skips when a run of the module is already pending or in flight — whatever else is true", () => {
    expect(startRunDecision("overview", [shadow], true, false).kind).toBe("skip-duplicate");
    expect(startRunDecision("missing", [], true, true).kind).toBe("skip-duplicate");
  });

  it("fails CLOSED on an unknown module id", () => {
    expect(startRunDecision("deep-dive", [builtin], false, false).kind).toBe("refuse-unknown");
    // Even an acknowledged caller cannot run what the list does not contain.
    expect(startRunDecision("deep-dive", [builtin], false, true).kind).toBe("refuse-unknown");
    expect(startRunDecision("deep-dive", [], false, true).kind).toBe("refuse-unknown");
  });

  it("asks before running a repo module that replaces an existing one", () => {
    const d = startRunDecision("overview", [shadow], false, false);
    expect(d.kind).toBe("confirm-shadow");
    if (d.kind === "confirm-shadow") expect(d.spec).toBe(shadow);
  });

  it("runs a shadowing module once acknowledged (per-module ack or bulk disclosure)", () => {
    expect(startRunDecision("overview", [shadow], false, true).kind).toBe("run");
  });

  it("runs a built-in and a repo's own new module without asking", () => {
    expect(startRunDecision("overview", [builtin], false, false).kind).toBe("run");
    expect(startRunDecision("team-checks", [repoNew], false, false).kind).toBe("run");
  });
});
