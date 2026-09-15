import { describe, expect, it } from "vitest";
import { originBadge, reportOriginBadge, shadowsExisting } from "./moduleOrigin";

describe("originBadge", () => {
  it("says nothing for a built-in — the common case must stay unadorned", () => {
    expect(originBadge({ origin: "builtin" })).toBeNull();
  });

  it("treats a missing origin as built-in rather than as unknown", () => {
    // A backend too old to report an origin only ever had built-ins and the
    // user's own global specs, so silence is the accurate answer.
    expect(originBadge({})).toBeNull();
  });

  // An EXPLICIT "" has to mean built-in too. Under `??` it slips past every
  // branch and lands on the trailing "custom" one, labelling built-ins as the
  // user's own modules — in the surface whose only job is saying whose prompt
  // ran. Go's omitempty keeps "" off the wire today, so nothing but this test
  // would catch a tag change that puts it back.
  it("treats an explicit empty origin as built-in, not as custom", () => {
    expect(originBadge({ origin: "" as never })).toBeNull();
  });

  it("flags a repo-supplied module, and warns only when it REPLACED a built-in", () => {
    const own = originBadge({ origin: "project" });
    expect(own?.label).toBe("from repo");
    expect(own?.warn).toBe(false);

    const shadow = originBadge({ origin: "project", overrides: "builtin" });
    expect(shadow?.label).toMatch(/replaces built-in/);
    expect(shadow?.warn).toBe(true);
    expect(shadow?.title).toMatch(/read-only/); // the bound on the harm is stated, not implied
  });

  // Precedence is built-in < global < project, so a repo spec can displace the
  // user's OWN module. Saying "replaces the built-in" there is simply false, in
  // the one surface whose entire job is telling the user what they are running.
  it("names the layer it actually replaced, not always the built-in", () => {
    const overGlobal = originBadge({ origin: "project", overrides: "global" });
    expect(overGlobal?.warn).toBe(true);
    expect(overGlobal?.title).toContain("~/.clew/modules");
    expect(overGlobal?.title).not.toContain("the built-in module");
    expect(overGlobal?.label).not.toContain("built-in");

    const overBuiltin = originBadge({ origin: "project", overrides: "builtin" });
    expect(overBuiltin?.title).toContain("the built-in module");
    expect(overBuiltin?.label).toContain("built-in");
  });

  it("labels the user's own global module without warning about it", () => {
    const g = originBadge({ origin: "global", overrides: "builtin" });
    expect(g?.label).toMatch(/custom/);
    expect(g?.warn).toBe(false); // the user wrote it; it is not impersonating anyone
  });
});

describe("shadowsExisting", () => {
  it("is true only for a repo spec that displaced a lower layer", () => {
    expect(shadowsExisting({ origin: "project", overrides: "builtin" })).toBe(true);
    expect(shadowsExisting({ origin: "project", overrides: "global" })).toBe(true);
    // A repo's own NEW module impersonates nothing — gating it would make
    // shipping project modules needlessly hostile.
    expect(shadowsExisting({ origin: "project" })).toBe(false);
    expect(shadowsExisting({ origin: "global", overrides: "builtin" })).toBe(false);
    expect(shadowsExisting({ origin: "builtin" })).toBe(false);
    expect(shadowsExisting({})).toBe(false);
  });
});

describe("reportOriginBadge", () => {
  it("is silent for a report from a built-in, including pre-field reports", () => {
    expect(reportOriginBadge({ spec_origin: "builtin" })).toBeNull();
    expect(reportOriginBadge({})).toBeNull();
  });

  it("marks a report generated from a repo-supplied module", () => {
    const b = reportOriginBadge({ spec_origin: "project" });
    expect(b?.warn).toBe(true);
    expect(b?.label).toMatch(/repo module/);
  });

  it("does not claim a report replaced a built-in — the stored report can't know", () => {
    // Meta records the layer only; the spec may be gone by the time it is read.
    expect(reportOriginBadge({ spec_origin: "project" })?.title).not.toMatch(
      /replac/i,
    );
  });

  it("marks a custom-module report without warning", () => {
    expect(reportOriginBadge({ spec_origin: "global" })?.warn).toBe(false);
  });

  // Same trap as originBadge: the engine stamps only non-builtin origins, so
  // every built-in run's report carries "", and it must read as built-in
  // rather than as one of the user's own modules.
  // The cast is the point: "" is outside the declared union, so this asserts
  // robustness against a value the types say cannot arrive but the wire can
  // still carry.
  it("treats an explicit empty spec_origin as built-in", () => {
    expect(reportOriginBadge({ spec_origin: "" as never })).toBeNull();
  });
});
