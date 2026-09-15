import { describe, expect, it } from "vitest";
import { isStaleDismissed, staleDismissKey } from "./staleDismiss";
import type { Staleness } from "./types";

const st = (over: Partial<Staleness>): Staleness => ({
  latest_sha: "aaaaaaa0000000000000000000000000000000000",
  head_sha: "bbbbbbb0000000000000000000000000000000000",
  behind: 3,
  ahead: 0,
  total_reports: 4,
  stale_reports: 2,
  stale_shas: null,
  ...over,
});

describe("staleDismissKey", () => {
  it("is null for the quiet states, which are status lines rather than alerts", () => {
    expect(staleDismissKey(st({ latest_sha: "" }))).toBeNull();
    expect(staleDismissKey(st({ behind: 0, ahead: 0 }))).toBeNull();
  });
  it("names the exact (latest report, HEAD) pair for behind, ahead and diverged", () => {
    const k = staleDismissKey(st({}));
    expect(k).toContain("aaaaaaa");
    expect(k).toContain("bbbbbbb");
    expect(staleDismissKey(st({ behind: 0, ahead: 2 }))).toBe(k);
    expect(staleDismissKey(st({ behind: 1, ahead: 2 }))).toBe(k);
  });
});

describe("isStaleDismissed", () => {
  const saved = staleDismissKey(st({}))!;

  it("holds only while both facts are unchanged", () => {
    expect(isStaleDismissed(st({}), saved)).toBe(true);
    // HEAD moved → the banner would state a new fact → back.
    expect(isStaleDismissed(st({ head_sha: "ccccccc0000000000000000000000000000000000" }), saved)).toBe(false);
    // A newer report was generated → back.
    expect(isStaleDismissed(st({ latest_sha: "ddddddd0000000000000000000000000000000000" }), saved)).toBe(false);
  });

  it("never treats the quiet states or an empty pref as dismissed", () => {
    expect(isStaleDismissed(st({ behind: 0, ahead: 0 }), saved)).toBe(false);
    expect(isStaleDismissed(st({}), "")).toBe(false);
  });
});
