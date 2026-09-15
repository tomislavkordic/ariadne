import { describe, expect, it } from "vitest";
import {
  isProjectScoped,
  keptAcrossProjectSwitch,
  type Overlay,
  type OverlayKind,
} from "./overlay";

// A RECORD over OverlayKind, not an array: `satisfies Record<OverlayKind, …>`
// makes TypeScript refuse to compile when a kind is added to the union and not
// classified here — the failure the classification test below exists for, and
// one an array could never produce (an array of the type's members is never
// checked for completeness). The value says where each kind belongs, so the
// test asserts the partition explicitly rather than counting.
const SCOPE = {
  settings: "app",
  palette: "app",
  usage: "app",
  help: "app",
  review: "project",
  fileMentions: "project",
  handbook: "project",
  moduleCheck: "project",
  prompt: "project",
  generateWith: "project",
  params: "project",
  code: "project",
  filePick: "project",
  dryRun: "project",
  runs: "app",
} satisfies Record<OverlayKind, "app" | "project">;
const ALL = Object.keys(SCOPE) as OverlayKind[];

describe("isProjectScoped", () => {
  // All seven, not just the obvious three — a hand-maintained list at the switch
  // is what misses the rest. `params` is the one that matters most: run() reads
  // the CURRENT projectId, so a ParamsForm left open across a switch would run
  // against the new project.
  it("covers every overlay whose contents belong to one project", () => {
    for (const k of ["review", "fileMentions", "handbook", "moduleCheck", "prompt", "generateWith", "params", "dryRun", "code", "filePick"] as OverlayKind[])
      expect(isProjectScoped(k), k).toBe(true);
  });

  // Closing someone's Settings because they switched projects would be its own
  // small rudeness — these are app-level, not project-level.
  it("leaves the app-level overlays alone", () => {
    for (const k of ["settings", "palette", "help", "usage"] as OverlayKind[])
      expect(isProjectScoped(k), k).toBe(false);
  });

  // A new overlay kind must be classified deliberately. This fails on an
  // unlisted kind rather than letting it default to "survives a switch", which
  // is the direction that leaks a stale project's modal.
  it("classifies every kind in the union exactly as SCOPE says", () => {
    // SCOPE is exhaustive by construction (satisfies Record<OverlayKind, …>):
    // adding a kind to the union without a row here is a compile error, and a
    // row that disagrees with PROJECT_SCOPED fails below — so a new kind can
    // neither be forgotten nor silently default to "survives a switch".
    for (const k of ALL)
      expect(isProjectScoped(k), k).toBe(SCOPE[k] === "project");
  });
});

describe("keptAcrossProjectSwitch", () => {
  it("drops a project-scoped overlay", () => {
    const o: Overlay = { kind: "code", file: "a.go", line: 3, sha: "abc" };
    expect(keptAcrossProjectSwitch(o)).toBeNull();
  });

  it("keeps an app-level overlay", () => {
    const o: Overlay = { kind: "settings" };
    expect(keptAcrossProjectSwitch(o)).toBe(o);
  });

  it("is a no-op when nothing is open", () => {
    expect(keptAcrossProjectSwitch(null)).toBeNull();
  });
});
