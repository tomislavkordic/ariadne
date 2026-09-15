import { describe, expect, it } from "vitest";
import { bulkStaleIds, healthRows, opensForm, rowActions } from "./dashboardHealth";
import type { ModuleSpec, ParamSpec, ReportMeta } from "./types";

const mod = (over: Partial<ModuleSpec> & { id: string }): ModuleSpec => ({
  name: over.id,
  description: "",
  kind: "markdown",
  category: "X",
  weight: 1,
  enabled: true,
  params: null,
  feeds: null,
  allowed_tools: [],
  reports: [],
  ...over,
});

const rep = (
  over: Partial<ReportMeta> & { id: string; module_id: string },
): ReportMeta => ({
  project_id: "p",
  report_id: over.module_id,
  title: "",
  kind: "markdown",
  sha: "aaa",
  created_at: "2026-01-01T00:00:00Z",
  cost_usd: 0,
  file: "",
  ...over,
});

const param = (required: boolean): ParamSpec => ({
  name: "from",
  label: "",
  type: "ref",
  default: "",
  required,
});

describe("opensForm", () => {
  it("is false with no params", () => {
    expect(opensForm({ params: null })).toBe(false);
    expect(opensForm({ params: [] })).toBe(false);
  });

  it("is true with optional-only params — the change-digest case", () => {
    expect(opensForm({ params: [param(false)] })).toBe(true);
  });

  it("is true with required params", () => {
    expect(opensForm({ params: [param(true)] })).toBe(true);
  });
});

describe("healthRows", () => {
  const noRead = new Set<string>();

  it("marks a module with no report as missing", () => {
    const [r] = healthRows([mod({ id: "a" })], [], [], {}, noRead);
    expect(r.health).toBe("missing");
  });

  it("takes the newest report (array order) — an older stale run doesn't make it stale", () => {
    // Reports arrive newest-first; the newest is at HEAD, an older one predates it.
    const reports = [
      rep({ id: "a-new", module_id: "a", sha: "head" }),
      rep({ id: "a-old", module_id: "a", sha: "old" }),
    ];
    const [r] = healthRows([mod({ id: "a" })], reports, ["old"], {}, noRead);
    expect(r.health).toBe("current");
    expect(r.latest?.id).toBe("a-new");
    expect(r.count).toBe(2);
  });

  it("marks the latest as stale when its own sha predates HEAD", () => {
    const [r] = healthRows(
      [mod({ id: "a" })],
      [rep({ id: "a1", module_id: "a", sha: "old" })],
      ["old"],
      {},
      noRead,
    );
    expect(r.health).toBe("stale");
  });

  it("pending wins over stale (running)", () => {
    const [r] = healthRows(
      [mod({ id: "a" })],
      [rep({ id: "a1", module_id: "a", sha: "old" })],
      ["old"],
      { a: "run-1" },
      noRead,
    );
    expect(r.health).toBe("running");
  });

  it("flags the newest report unread until it has been opened", () => {
    const reports = [
      rep({ id: "a-new", module_id: "a" }),
      rep({ id: "a-old", module_id: "a" }),
    ];
    // Only the NEWEST run's id counts: having read the older run says nothing.
    expect(healthRows([mod({ id: "a" })], reports, [], {}, new Set(["a-old"]))[0].unread).toBe(true);
    expect(healthRows([mod({ id: "a" })], reports, [], {}, new Set(["a-new"]))[0].unread).toBe(false);
    // Nothing generated → nothing to be unread about.
    expect(healthRows([mod({ id: "a" })], [], [], {}, noRead)[0].unread).toBe(false);
  });

  it("skips disabled modules", () => {
    expect(
      healthRows([mod({ id: "a", enabled: false })], [], [], {}, noRead),
    ).toHaveLength(0);
  });
});

describe("bulkStaleIds", () => {
  it("includes stale param-free modules and excludes stale form-opening ones", () => {
    const rows = healthRows(
      [mod({ id: "overview" }), mod({ id: "change-digest", params: [param(false)] })],
      [
        rep({ id: "o1", module_id: "overview", sha: "old" }),
        rep({ id: "d1", module_id: "change-digest", sha: "old" }),
      ],
      ["old"],
      {},
      new Set<string>(),
    );
    // change-digest is stale but opens a form → not auto-runnable → excluded.
    expect(bulkStaleIds(rows)).toEqual(["overview"]);
  });
});

describe("healthRows ordering", () => {
  it("returns rows in the sidebar's order: canonical category, registry order within", () => {
    // Registry order is a FLAT weight sort, so these arrive interleaved across
    // categories (all the weight-1s first). The dashboard must re-group them
    // the way the sidebar presents them, or the two surfaces disagree for no
    // visible reason.
    const modules = [
      mod({ id: "architecture", category: "Architecture", weight: 1 }),
      mod({ id: "change-digest", category: "Staying current", weight: 1 }),
      mod({ id: "overview", category: "Start here", weight: 1 }),
      mod({ id: "data-model", category: "Architecture", weight: 2 }),
      mod({ id: "codebase-tour", category: "Start here", weight: 2 }),
    ];
    const rows = healthRows(modules, [], [], {}, new Set());
    expect(rows.map((r) => r.module.id)).toEqual([
      "overview", // Start here first, its own weight order kept…
      "codebase-tour",
      "architecture", // …then Architecture…
      "data-model",
      "change-digest", // …then Staying current.
    ]);
  });

  it("sends unknown categories after known ones and a missing category to Other, last", () => {
    const modules = [
      mod({ id: "no-cat", category: "" }),
      mod({ id: "custom", category: "Zebra tools" }),
      mod({ id: "overview", category: "Start here" }),
    ];
    const rows = healthRows(modules, [], [], {}, new Set());
    expect(rows.map((r) => r.module.id)).toEqual(["overview", "custom", "no-cat"]);
  });
});

describe("healthRows when staleness is unknown", () => {
  const noRead = new Set<string>();
  const reports = [rep({ id: "a-1", module_id: "a", sha: "head" })];

  it("marks a generated report 'unknown' — never 'current' — when the stale set is null", () => {
    const [r] = healthRows([mod({ id: "a" })], reports, null, {}, noRead);
    expect(r.health).toBe("unknown");
  });

  it("an EMPTY stale set is a real all-clear: current", () => {
    const [r] = healthRows([mod({ id: "a" })], reports, [], {}, noRead);
    expect(r.health).toBe("current");
  });

  it("missing and running still win over unknown", () => {
    const [missing] = healthRows([mod({ id: "a" })], [], null, {}, noRead);
    expect(missing.health).toBe("missing");
    const [running] = healthRows([mod({ id: "a" })], reports, null, { a: "run" }, noRead);
    expect(running.health).toBe("running");
  });

  it("unknown rows are never offered to the paid bulk regenerate", () => {
    const rows = healthRows([mod({ id: "a" })], reports, null, {}, noRead);
    expect(bulkStaleIds(rows)).toEqual([]);
  });
});

describe("healthRows for a parked run", () => {
  const noRead = new Set<string>();
  const reports = [rep({ id: "a-1", module_id: "a", sha: "head" })];

  it("a pending run that is PARKED is 'parked', not 'running'", () => {
    const [r] = healthRows([mod({ id: "a" })], reports, [], { a: "run-1" }, noRead, {
      a: [{ runId: "run-1" }],
    });
    expect(r.health).toBe("parked");
  });

  it("a pending run with no park is still 'running'", () => {
    const [r] = healthRows([mod({ id: "a" })], reports, [], { a: "run-1" }, noRead, {});
    expect(r.health).toBe("running");
  });

  it("parked rows are not offered to bulk regenerate", () => {
    const rows = healthRows([mod({ id: "a" })], reports, ["head"], { a: "run-1" }, noRead, {
      a: [{ runId: "run-1" }],
    });
    expect(bulkStaleIds(rows)).toEqual([]);
  });
});

describe("rowActions", () => {
  const latest = rep({ id: "r", module_id: "m" });
  it("offers a parked row Resume/Cancel and never a (re)generate", () => {
    expect(rowActions({ health: "parked", latest })).toEqual({
      open: true,
      run: null,
      cancel: false,
      resume: true,
    });
    expect(rowActions({ health: "parked" })).toMatchObject({ open: false, run: null, resume: true });
  });
  it("offers a running row Cancel only", () => {
    expect(rowActions({ health: "running", latest })).toEqual({
      open: true,
      run: null,
      cancel: true,
      resume: false,
    });
  });
  it("offers Generate to a missing row and Regenerate to every settled one", () => {
    expect(rowActions({ health: "missing" })).toMatchObject({ open: false, run: "generate" });
    for (const health of ["current", "stale", "unknown"] as const)
      expect(rowActions({ health, latest })).toEqual({
        open: true,
        run: "regenerate",
        cancel: false,
        resume: false,
      });
  });
});

describe("healthRows: a run git could not date", () => {
  it("is unknown for that row only, never stale or current, and excluded from the bulk set", () => {
    const reports = [
      { id: "r1", module_id: "a", sha: "aaa", created_at: "2026-01-01T00:00:00Z" },
      { id: "r2", module_id: "b", sha: "bbb", created_at: "2026-01-01T00:00:00Z" },
    ] as ReportMeta[];
    const rows = healthRows(
      [mod({ id: "a" }), mod({ id: "b" })],
      reports,
      ["bbb"], // b is stale; a's SHA is neither stale nor current: git failed
      {},
      new Set<string>(),
      {},
      ["aaa"],
    );
    expect(rows.find((r) => r.module.id === "a")?.health).toBe("unknown");
    expect(rows.find((r) => r.module.id === "b")?.health).toBe("stale");
    expect(bulkStaleIds(rows)).toEqual(["b"]);
  });
});

