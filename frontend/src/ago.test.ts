import { describe, expect, it } from "vitest";
import { ago } from "./ago";

// A fixed clock: 15 June 2026, midday UTC.
const NOW = Date.UTC(2026, 5, 15, 12, 0, 0);
const at = (secondsAgo: number) => new Date(NOW - secondsAgo * 1000).toISOString();

describe("ago", () => {
  it("is empty for a missing or unparseable time", () => {
    expect(ago(undefined, NOW)).toBe("");
    expect(ago("", NOW)).toBe("");
    expect(ago("not a date", NOW)).toBe("");
  });

  it("never rounds past its own unit", () => {
    expect(ago(at(89), NOW)).toBe("just now");
    expect(ago(at(90), NOW)).toBe("1m ago"); // was "2m ago" under Math.round
    expect(ago(at(3599), NOW)).toBe("59m ago"); // was "60m ago"
    expect(ago(at(3600), NOW)).toBe("1h ago");
    expect(ago(at(86399), NOW)).toBe("23h ago"); // was "24h ago"
    expect(ago(at(86400), NOW)).toBe("1d ago");
    expect(ago(at(30 * 86400), NOW)).toBe("30d ago");
  });

  it("treats a future stamp as just now rather than negative", () => {
    expect(ago(at(-600), NOW)).toBe("just now");
  });

  it("names the year once the date is not this year's", () => {
    const thisYear = ago(at(45 * 86400), NOW); // 1 May 2026
    const lastYear = ago(at(400 * 86400), NOW); // May 2025
    expect(thisYear).not.toMatch(/2026/);
    expect(lastYear).toMatch(/2025/);
  });
});
