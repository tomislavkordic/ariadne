import { describe, expect, it } from "vitest";
import {
  formatDuration,
  formatTokens,
  totalUsage,
  sessionTokenTotal,
  tokensTooltip,
} from "./usage";
import type { ReportMeta } from "./types";

const meta = (over: Partial<ReportMeta>): ReportMeta =>
  ({
    id: "r1",
    project_id: "p",
    module_id: "overview",
    report_id: "overview",
    title: "Overview",
    kind: "markdown",
    sha: "abc1234",
    created_at: new Date(0).toISOString(),
    cost_usd: 0,
    file: "/x.md",
    ...over,
  }) as ReportMeta;

describe("formatTokens", () => {
  it("shows small counts exactly and scales the rest", () => {
    expect(formatTokens(0)).toBe("0");
    expect(formatTokens(950)).toBe("950");
    expect(formatTokens(1234)).toBe("1.2k");
    expect(formatTokens(12_345)).toBe("12.3k");
    expect(formatTokens(2_460_000)).toBe("2.5M");
  });
  it("drops a trailing .0 rather than showing 5.0k", () => {
    expect(formatTokens(5000)).toBe("5k");
    expect(formatTokens(3_000_000)).toBe("3M");
  });
  it("treats missing or negative as zero", () => {
    expect(formatTokens(undefined as unknown as number)).toBe("0");
    expect(formatTokens(-5)).toBe("0");
  });
});

describe("formatDuration", () => {
  it("reads the way a person would say it", () => {
    expect(formatDuration(45_000)).toBe("45s");
    expect(formatDuration(137_000)).toBe("2m 17s");
    expect(formatDuration(120_000)).toBe("2m");
    expect(formatDuration(3_780_000)).toBe("1h 3m");
  });
  it("renders nothing when unreported", () => {
    expect(formatDuration(0)).toBe("");
    expect(formatDuration(undefined as unknown as number)).toBe("");
  });
});

describe("totalUsage", () => {
  it("adds cost and tokens, which are per-report shares", () => {
    const t = totalUsage([
      meta({ id: "a", cost_usd: 0.5, tokens_in: 100, tokens_out: 10, tokens_cached: 40 }),
      meta({ id: "b", cost_usd: 0.25, tokens_in: 300, tokens_out: 20, tokens_cached: 60 }),
    ]);
    expect(t.costUSD).toBeCloseTo(0.75);
    expect(t.tokensIn).toBe(400);
    expect(t.tokensOut).toBe(30);
    expect(t.tokensCached).toBe(100);
    expect(t.tokensTotal).toBe(530);
    expect(t.priced).toBe(2);
    expect(t.counted).toBe(2);
  });

  it("counts a multi-report run's duration ONCE — it is not a per-report share", () => {
    // A c4 run: two reports, one run_id, the run's full elapsed time on each.
    const t = totalUsage([
      meta({ id: "c4a", run_id: "run-1", duration_ms: 120_000, cost_usd: 0.5 }),
      meta({ id: "c4b", run_id: "run-1", duration_ms: 120_000, cost_usd: 0.5 }),
    ]);
    expect(t.durationMS).toBe(120_000); // not 240_000
    expect(t.costUSD).toBeCloseTo(1); // cost DOES sum — it was split
  });

  // 0 everywhere means "not reported", never "free" — the shape a
  // tokens-only or dollars-less adapter produces (see agent.Result).
  it("reports zeros for a report that carries no usage", () => {
    const t = totalUsage([meta({ id: "unreported" })]);
    expect(t.tokensTotal).toBe(0);
    expect(t.durationMS).toBe(0);
    expect(t.priced).toBe(0);
    expect(t.counted).toBe(0);
  });

  it("is empty-safe", () => {
    expect(totalUsage([]).tokensTotal).toBe(0);
  });
});

describe("sessionTokenTotal", () => {
  const spend = (
    tokens_in: number,
    tokens_out: number,
    tokens_cached: number,
  ) => ({ spent_usd: 0, cap_usd: 0, tokens_in, tokens_out, tokens_cached });

  it("counts cached input toward the headline, exactly like totalUsage", () => {
    // The two surfaces answer the same question — "how many tokens did this
    // work take?" — so the rule must be one rule. If these ever disagree, the
    // activity panel and the dashboard are reporting different arithmetic.
    const s = spend(1200, 340, 1000);
    expect(sessionTokenTotal(s)).toBe(2540);
    expect(sessionTokenTotal(s)).toBe(
      totalUsage([
        meta({ tokens_in: 1200, tokens_out: 340, tokens_cached: 1000 }),
      ]).tokensTotal,
    );
  });

  it("is 0 for a session that has reported nothing, so the chip stays hidden", () => {
    // The panel gates on > 0: an agent that reports no tokens shows no chip,
    // rather than claiming a session used none.
    expect(sessionTokenTotal(spend(0, 0, 0))).toBe(0);
  });

  it("counts tokens with no cost — the token-only agent case", () => {
    // Codex reports tokens and never dollars. The figure must not
    // depend on money having been reported.
    expect(sessionTokenTotal(spend(500, 100, 0))).toBe(600);
  });
});

describe("tokensTooltip", () => {
  it("names cached tokens as reused work", () => {
    const t = totalUsage([
      meta({ tokens_in: 1200, tokens_out: 340, tokens_cached: 1000 }),
    ]);
    expect(tokensTooltip(t)).toBe(
      "1.2k input · 340 output · 1k cached (reused, not reprocessed)",
    );
  });
});

