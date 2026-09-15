import { describe, expect, it } from "vitest";
import {
  DEFAULT_REPORT_SORT,
  REPORT_SORTS,
  parseReportSort,
  sortReportGroups,
} from "./reportSort";
import type { ModuleSpec, ReportMeta } from "./types";

// Minimal metas: only the fields the sort reads (plus what the type requires).
function meta(over: Partial<ReportMeta> & Pick<ReportMeta, "id">): ReportMeta {
  return {
    project_id: "p",
    module_id: "overview",
    report_id: over.id,
    title: over.id,
    kind: "markdown",
    sha: "aaaaaaa",
    created_at: "2026-01-01T00:00:00Z",
    cost_usd: 0,
    file: "",
    ...over,
  } as ReportMeta;
}

const group = (...runs: ReportMeta[]) => ({ runs });
const ids = (gs: { runs: ReportMeta[] }[]) => gs.map((g) => g.runs[0].id);

const arch = group(
  meta({ id: "arch", title: "Architecture", module_id: "architecture", sha: "old0000", created_at: "2026-03-01T00:00:00Z" }),
);
const overview = group(
  meta({ id: "ov", title: "Overview", module_id: "overview", sha: "head000", created_at: "2026-02-01T00:00:00Z" }),
);
const deep = group(
  meta({ id: "dd", title: "Deep dive: api.go", module_id: "deep-dive", sha: "head000", created_at: "2026-04-01T00:00:00Z" }),
);

describe("parseReportSort", () => {
  it("accepts every declared option and falls back to the default otherwise", () => {
    for (const o of REPORT_SORTS) expect(parseReportSort(o.value)).toBe(o.value);
    expect(parseReportSort("bogus")).toBe(DEFAULT_REPORT_SORT);
    expect(parseReportSort("")).toBe(DEFAULT_REPORT_SORT);
    expect(parseReportSort(null)).toBe(DEFAULT_REPORT_SORT);
    expect(parseReportSort(undefined)).toBe(DEFAULT_REPORT_SORT);
  });
});

describe("sortReportGroups", () => {
  const input = [arch, overview, deep];

  it("newest / oldest order by the group's latest run", () => {
    expect(ids(sortReportGroups(input, "newest"))).toEqual(["dd", "arch", "ov"]);
    expect(ids(sortReportGroups(input, "oldest"))).toEqual(["ov", "arch", "dd"]);
  });

  it("title sorts case-insensitively", () => {
    const a = group(meta({ id: "a", title: "zebra" }));
    const b = group(meta({ id: "b", title: "Apple" }));
    const c = group(meta({ id: "c", title: "mango" }));
    expect(ids(sortReportGroups([a, b, c], "title"))).toEqual(["b", "c", "a"]);
  });

  it("module follows THE SIDEBAR's order (category, then position), not module ids", () => {
    // Alphabetical ids would give architecture → deep-dive → overview. The
    // sidebar puts Start here (overview) first, then Architecture, then
    // Concepts (deep-dive) — that is what "Module" must reproduce.
    const modules = [
      { id: "overview", category: "Start here", enabled: true },
      { id: "architecture", category: "Architecture", enabled: true },
      { id: "deep-dive", category: "Concepts", enabled: true },
    ] as ModuleSpec[];
    const dd2 = group(
      meta({ id: "dd2", title: "Deep dive: a.go", module_id: "deep-dive", created_at: "2026-05-01T00:00:00Z" }),
    );
    expect(ids(sortReportGroups([deep, dd2, arch, overview], "module", { modules }))).toEqual([
      "ov", // Start here
      "arch", // Architecture
      "dd2", // Concepts — same module, "a.go" before "api.go" by title
      "dd",
    ]);
  });

  it("module without a module list still yields a total order (title)", () => {
    expect(ids(sortReportGroups(input, "module"))).toEqual(["arch", "dd", "ov"]);
  });

  it("stale puts groups whose latest run predates HEAD first, newest within each half", () => {
    const staleSHAs = new Set(["old0000"]);
    expect(ids(sortReportGroups(input, "stale", { staleSHAs }))).toEqual(["arch", "dd", "ov"]);
    // With nothing stale it degrades to newest-first.
    expect(ids(sortReportGroups(input, "stale"))).toEqual(["dd", "arch", "ov"]);
  });

  it("stale-last is the mirror: stale groups after the rest, newest within each half", () => {
    const staleSHAs = new Set(["old0000"]);
    expect(ids(sortReportGroups(input, "stale-last", { staleSHAs }))).toEqual(["dd", "ov", "arch"]);
    expect(ids(sortReportGroups(input, "stale-last"))).toEqual(["dd", "arch", "ov"]);
  });

  it("title-desc is title reversed, ties included", () => {
    const a = group(meta({ id: "a", title: "zebra" }));
    const b = group(meta({ id: "b", title: "Apple" }));
    const c = group(meta({ id: "c", title: "mango" }));
    expect(ids(sortReportGroups([a, b, c], "title"))).toEqual(["b", "c", "a"]);
    expect(ids(sortReportGroups([a, b, c], "title-desc"))).toEqual(["a", "c", "b"]);
    // Equal titles fall back to id, reversed too, so the order stays total.
    const x = group(meta({ id: "x", title: "Same" }));
    const y = group(meta({ id: "y", title: "same" }));
    expect(ids(sortReportGroups([x, y], "title-desc"))).toEqual(["y", "x"]);
  });

  it("keys on runs[0] only — an older run's date never moves a group", () => {
    // `withOld` has a very recent OLDER run; its latest is still February.
    const withOld = group(
      meta({ id: "ov", title: "Overview", created_at: "2026-02-01T00:00:00Z" }),
      meta({ id: "ov-old", title: "Overview", created_at: "2026-12-01T00:00:00Z" }),
    );
    expect(ids(sortReportGroups([withOld, arch], "newest"))).toEqual(["arch", "ov"]);
  });

  it("is total and stable: equal keys fall back to title, then id", () => {
    const x = group(meta({ id: "x", title: "Same" }));
    const y = group(meta({ id: "y", title: "Same" }));
    expect(ids(sortReportGroups([y, x], "newest"))).toEqual(["x", "y"]);
    expect(ids(sortReportGroups([x, y], "newest"))).toEqual(["x", "y"]);
  });

  it("pinned groups come first under every sort, keeping the sort among themselves", () => {
    const identity = (r: ReportMeta) => r.id;
    const pinned = new Set(["ov", "arch"]); // ov is oldest, arch middle, dd newest
    expect(ids(sortReportGroups(input, "newest", { pinned, identity }))).toEqual(["arch", "ov", "dd"]);
    expect(ids(sortReportGroups(input, "oldest", { pinned, identity }))).toEqual(["ov", "arch", "dd"]);
    expect(ids(sortReportGroups(input, "title", { pinned, identity }))).toEqual(["arch", "ov", "dd"]);
    // No identity function → pins cannot be resolved → plain sort, never a crash.
    expect(ids(sortReportGroups(input, "newest", { pinned }))).toEqual(["dd", "arch", "ov"]);
  });

  it("does not mutate its input and drops empty groups", () => {
    const empty = { runs: [] as ReportMeta[] };
    const arr = [deep, empty, arch];
    const out = sortReportGroups(arr, "newest");
    expect(arr).toEqual([deep, empty, arch]);
    expect(out).toHaveLength(2);
  });
});
