import { describe, expect, it } from "vitest";
import { citeBadge } from "./citeBadge";
import type { CitationReport } from "./types";

const rep = (p: Partial<CitationReport> = {}): CitationReport => ({
  sha: "abc1234",
  sha_known: true,
  total: 0,
  ok: 0,
  broken: 0,
  unverified: 0,
  results: [],
  ...p,
});

describe("citeBadge", () => {
  it("shows nothing while verification is still in flight", () => {
    expect(citeBadge(null)).toBeNull();
    expect(citeBadge(undefined)).toBeNull();
  });

  it("shows nothing for a document that cites nothing", () => {
    expect(citeBadge(rep({ total: 0 }))).toBeNull();
  });

  it("says citations are unverifiable when the commit is gone", () => {
    const b = citeBadge(rep({ sha_known: false, total: 5 }));
    expect(b?.tone).toBe("muted");
    expect(b?.label).toBe("citations unverifiable");
    expect(b?.jumpable).toBe(false);
  });

  it("confirms a clean report against the total", () => {
    const b = citeBadge(rep({ total: 12, ok: 12 }));
    expect(b?.tone).toBe("ok");
    expect(b?.icon).toBe("check");
    expect(b?.label).toBe("12 citations");
    expect(b?.title).toMatch(/all 12/);
  });

  // The arithmetic that matters. `total` includes citations nobody checked, so
  // using it as the denominator would state a resolve rate over unchecked ones —
  // the exact claim the "unverified" status exists to avoid.
  it("never counts unchecked citations as resolved", () => {
    const b = citeBadge(rep({ total: 250, ok: 200, unverified: 50 }));
    expect(b?.tone).toBe("muted");
    expect(b?.label).toBe("200 of 250 verified");
    expect(b?.title).toMatch(/50 were not checked/);
    // Crucially it must NOT read as a clean bill of health.
    expect(b?.label).not.toMatch(/^250 citations$/);
    expect(b?.icon).not.toBe("check");
  });

  it("never counts unchecked citations as broken either", () => {
    const b = citeBadge(rep({ total: 210, ok: 200, broken: 5, unverified: 5 }));
    // 5 broken out of the 205 CHECKED — not out of 210.
    expect(b?.label).toBe("5 of 205 unresolved");
    expect(b?.title).toMatch(/5 more were not checked/);
    expect(b?.jumpable).toBe(true);
  });

  // "unverified" has TWO causes — the per-document budget and a tree listing
  // that failed — and the report doesn't record which. Naming either one is a
  // claim the chip cannot support: "cites too many files" is simply false on a
  // three-citation document whose listing failed. So the wording stays neutral.
  it("does not guess WHY a citation went unchecked", () => {
    for (const r of [
      rep({ total: 250, ok: 200, unverified: 50 }),
      rep({ total: 210, ok: 200, broken: 5, unverified: 5 }),
    ]) {
      const title = citeBadge(r)?.title ?? "";
      expect(title).toMatch(/not checked/);
      expect(title).not.toMatch(/too many/i);
      expect(title).not.toMatch(/budget|listing|failed/i);
    }
  });

  it("escalates tone only when a large share of the checked ones fail", () => {
    expect(citeBadge(rep({ total: 100, ok: 95, broken: 5 }))?.tone).toBe("warn");
    expect(citeBadge(rep({ total: 100, ok: 50, broken: 50 }))?.tone).toBe("broken");
  });

  // A report where everything was unchecked has checked === 0; the ratio must
  // not divide by zero and land on a NaN comparison (which is false, silently
  // downgrading a total failure to the calm tone).
  it("handles a report where nothing could be checked", () => {
    const b = citeBadge(rep({ total: 3, broken: 3, unverified: 0 }));
    expect(b?.tone).toBe("broken");
  });

  it("names the commit phrase the surface gave it", () => {
    const b = citeBadge(rep({ total: 1, ok: 1 }), "the commit this document names");
    expect(b?.title).toContain("the commit this document names");
    const gone = citeBadge(
      rep({ sha_known: false, total: 1 }),
      "the commit this document names",
    );
    // Sentence-initial, so it is capitalized rather than spliced in mid-sentence.
    expect(gone?.title).toMatch(/^The commit this document names/);
  });
});
