import { describe, expect, it } from "vitest";
import { publishName, publishStatusFor } from "./publishStatus";
import type { PublishedReport, ReportMeta } from "./types";

const rep = (report_id: string, sha: string, subject?: string) =>
  ({ id: report_id + sha, report_id, module_id: report_id, sha, subject, title: report_id }) as ReportMeta;
const pub = (name: string, over: Partial<PublishedReport> = {}): PublishedReport => ({
  name,
  module_id: name.replace(/\.md$/, ""),
  sha: "abc1234",
  date: "2026-01-01",
  provenance_ok: true,
  behind: 0,
  sha_known: true,
  truncated: false,
  title: name,
  path: `.clew/reports/${name}`,
  ...over,
});

describe("publishName", () => {
  // Mirrors app_export.go publishName (pinned there by TestPublishName): the
  // file is named after the report id, sanitised to a safe basename.
  it("is the report id plus .md for ids the loader accepts", () => {
    expect(publishName("overview")).toBe("overview.md");
    expect(publishName("architecture-context")).toBe("architecture-context.md");
    expect(publishName("v2.api_surface")).toBe("v2.api_surface.md");
  });
  it("sanitises what idRe would never let through, the way the Go side does", () => {
    // The same table as TestPublishName in app_test.go.
    expect(publishName("../../etc")).toBe("etc.md");
    expect(publishName("a/b")).toBe("b.md");
    expect(publishName("weird name!")).toBe("weird-name-.md");
    expect(publishName("")).toBe("report.md");
    expect(publishName("..")).toBe("report.md");
  });
});

describe("publishStatusFor", () => {
  const full = "abc1234def5678900000000000000000000000000";

  it("returns null when nothing with that name is published", () => {
    expect(publishStatusFor(rep("overview", full), [pub("security-map.md")])).toBeNull();
  });

  it("'same' when the published short SHA is a prefix of the local run's", () => {
    const s = publishStatusFor(rep("overview", full), [pub("overview.md", { sha: "abc1234" })]);
    expect(s?.kind).toBe("same");
    expect(s?.title).toContain("abc1234");
  });

  it("'differs' when the published copy names another commit, without ranking them", () => {
    const s = publishStatusFor(rep("overview", full), [pub("overview.md", { sha: "9999999" })]);
    expect(s?.kind).toBe("differs");
    expect(s?.title).toContain("9999999");
    expect(s?.title).toContain("abc1234");
    expect(s?.title.toLowerCase()).not.toContain("up to date");
    expect(s?.title.toLowerCase()).not.toContain("newer");
    expect(s?.title.toLowerCase()).not.toContain("older");
  });

  it("'unknown' when the copy's provenance did not parse or the file is unreadable", () => {
    expect(publishStatusFor(rep("overview", full), [pub("overview.md", { provenance_ok: false, sha: "" })])?.kind).toBe("unknown");
    expect(publishStatusFor(rep("overview", full), [pub("overview.md", { unreadable: true })])?.kind).toBe("unknown");
  });

  it("for a subject-scoped module, attributes the shared file only on a matching commit", () => {
    // Two deep-dive topics publish to the same deep-dive.md; only the one whose
    // commit matches can claim it, the other gets no status rather than a guess.
    const published = [pub("deep-dive.md", { sha: "abc1234" })];
    expect(publishStatusFor(rep("deep-dive", full, "a.go"), published, 2)?.kind).toBe("same");
    expect(publishStatusFor(rep("deep-dive", "fffffff0000000000000000000000000000000000", "b.go"), published, 2)).toBeNull();
    expect(publishStatusFor(rep("deep-dive", full, "a.go"), [pub("deep-dive.md", { provenance_ok: false, sha: "" })], 2)).toBeNull();
  });
});
