import { describe, it, expect, vi, beforeAll } from "vitest";

// exportHtml imports mermaid + dompurify + ./mermaidInit, which touch a DOM at
// module load; the vitest env is node (no DOM). Mock them so the module imports
// cleanly and renderMermaid is deterministic. marked stays real (pure).
vi.mock("mermaid", () => ({
  default: {
    render: async (_id: string, def: string) => {
      // A definition carrying the sentinel fails like a real parse error, so
      // the fallback path (source under a .diagram-failed line) is reachable.
      if (def.includes("BROKEN")) throw new Error("Parse error on line 1");
      return { svg: `<svg data-mermaid>${def}</svg>` };
    },
  },
}));
// removeMermaidTempElements is called on the failure path; a no-op here.
vi.mock("./mermaidInit", () => ({ removeMermaidTempElements: () => {} }));
vi.mock("dompurify", () => ({ default: { sanitize: (s: string) => s } }));
// stripReservedMarkup parses through DOMParser, which node lacks; identity
// here (the vocabulary and the probe stay real — reservedMarkup.test.ts pins
// them), so what these tests see is the rest of the pipeline.
vi.mock("../reservedMarkup", async (importOriginal) => {
  const mod = await importOriginal<typeof import("../reservedMarkup")>();
  return { ...mod, stripReservedMarkup: (s: string) => s };
});
// sanitizeHtml is replaced with a MARKER wrapper (other exports stay real):
// with dompurify mocked to identity, nothing would otherwise notice the
// sanitizeHtml() call in renderReportContentHtml being deleted — every test
// would still pass while the export path shipped unsanitized HTML. The marker
// makes "the boundary is invoked" assertable (see the sanitize-boundary test).
vi.mock("./sanitize", async (importOriginal) => {
  const mod = await importOriginal<typeof import("./sanitize")>();
  return { ...mod, sanitizeHtml: (s: string) => "<!--sanitized-->" + s };
});

import {
  citeLegend,
  flattenedSvgSizing,
  remoteImageNote,
  renderReportContentHtml,
  buildHandbookHtml,
  type HandbookSection,
} from "./exportHtml";
import type { ReportMeta } from "../types";

beforeAll(() => {
  // buildHandbookHtml reads theme vars via getComputedStyle(documentElement).
  (globalThis as unknown as { document: unknown }).document = {
    documentElement: {},
  };
  (globalThis as unknown as { getComputedStyle: unknown }).getComputedStyle =
    () => ({ getPropertyValue: () => "" });
});

const meta = (over: Partial<ReportMeta>): ReportMeta => ({
  id: "i",
  project_id: "p",
  module_id: "m",
  report_id: "m",
  title: "T",
  kind: "markdown",
  sha: "abc1234",
  created_at: "2026-01-01T00:00:00Z",
  cost_usd: 0,
  file: "",
  ...over,
});

describe("renderReportContentHtml — kind branch", () => {
  it("renders a mermaid-kind body as a diagram, never as escaped markdown", async () => {
    const html = await renderReportContentHtml("flowchart TD; A-->B", "mermaid");
    expect(html).toContain("mermaid-block");
    expect(html).toContain("<svg data-mermaid>flowchart TD; A-->B</svg>"); // raw def, rendered
    expect(html).not.toContain("&lt;"); // NOT routed through the escaping/markdown path
  });

  // Invariant 22: a diagram that fails to render exports as its SOURCE under a
  // .diagram-failed line, never as a bare block of mermaid syntax that reads
  // as content — and the source is escaped, since it is agent text.
  it("exports a failed diagram as its escaped source under a marker line", async () => {
    const html = await renderReportContentHtml("flowchart TD; A-->B <BROKEN>", "mermaid");
    expect(html).toContain('class="diagram-failed"');
    expect(html).toContain("did not render");
    expect(html).toContain("<pre><code>flowchart TD; A--&gt;B &lt;BROKEN&gt;</code></pre>");
    expect(html).not.toContain("data-mermaid");
    // The same fallback inside a markdown body: the prose around it survives.
    const mixed = await renderReportContentHtml("before\n\n```mermaid\nBROKEN\n```\n\nafter", "markdown");
    expect(mixed).toContain('class="diagram-failed"');
    expect(mixed).toContain("before");
    expect(mixed).toContain("after");
  });

  it("wraps a json-kind body in an escaped code block", async () => {
    const html = await renderReportContentHtml('{"a":"<b>"}', "json");
    expect(html).toContain("<pre><code>");
    expect(html).toContain("&lt;b&gt;"); // escaped
  });

  // Structural pin on the export's sanitize boundary: one marker per prose
  // chunk, stamped by the sanitize mock above. DOMPurify's behavior itself is
  // untestable here (no jsdom — sanitize.test.ts pins the deny-list instead);
  // what this pins is that the boundary is CALLED, per chunk.
  it("routes every prose chunk through sanitizeHtml", async () => {
    const html = await renderReportContentHtml(
      "before\n\n```mermaid\nflowchart TD; A-->B\n```\n\nafter",
      "markdown",
    );
    expect((html.match(/<!--sanitized-->/g) ?? []).length).toBe(2);
    // The diagram chunk is mermaid's own strict-mode output, not sanitized prose.
    expect(html).toContain("data-mermaid");
  });
});

describe("buildHandbookHtml", () => {
  it("emits a cover, a TOC whose anchors match section ids, and no scripts", () => {
    const sections: HandbookSection[] = [
      { title: "Overview", category: "Start here", meta: meta({}), contentHtml: "<p>hi</p>" },
      { title: "Security", category: "Risk & quality", meta: meta({}), contentHtml: "<p>yo</p>" },
    ];
    const html = buildHandbookHtml("demo-project", sections);
    expect(html).toContain("demo-project"); // cover title
    expect(html).toContain('href="#sec-0"');
    expect(html).toContain('id="sec-0"');
    expect(html).toContain('href="#sec-1"');
    expect(html).toContain('id="sec-1"');
    expect(html).toContain("<p>hi</p>"); // section content included
    expect(html).not.toContain("<script"); // self-contained, strict CSP, no scripts
  });

  it("flags stale/unverifiable sections and summarizes freshness against HEAD", () => {
    const sections: HandbookSection[] = [
      { title: "Overview", category: "Start here", meta: meta({ sha: "aaaaaaa" }), contentHtml: "<p>a</p>", behind: 0 },
      { title: "Tour", category: "Start here", meta: meta({ sha: "bbbbbbb" }), contentHtml: "<p>b</p>", behind: 3 },
      { title: "Gone", category: "Concepts", meta: meta({ sha: "ccccccc" }), contentHtml: "<p>c</p>", behind: undefined },
      // CommitsSince returns -1 when git itself refuses: the commit is not in
      // this clone's history. A definite fact, distinct from "the check
      // failed" — and it must carry a marker, not render as current.
      { title: "Rewritten", category: "Concepts", meta: meta({ sha: "ddddddd" }), contentHtml: "<p>d</p>", behind: -1 },
    ];
    const html = buildHandbookHtml("demo", sections, "deadbeefcafe");
    expect(html).toContain("⚠ 3 commits behind HEAD"); // the stale section
    expect(html).toContain("freshness unverified"); // the unverifiable one — cause deliberately unnamed
    expect(html).toContain("commit not in this clone's history"); // git's own refusal, stated as such
    expect(html).toContain("1 of 4 current as of deadbee"); // cover summary; only Overview is current
    // Exactly the three non-current sections carry a stale marker span (the
    // `.hb-stale` CSS rule in <style> is matched separately, so anchor on the span).
    expect((html.match(/class="hb-stale"/g) ?? []).length).toBe(3);
  });

  // The diagram caps must live in the SHARED style block, not the handbook-only
  // one — a handbook-only cap leaves a single-report export's diagrams wider
  // than their page. buildStaticHtml needs a real DOM so it cannot
  // be called here (vitest has no jsdom — see sanitize.test.ts for the same
  // constraint), but it embeds this identical constant, so asserting through
  // the handbook proves the rule reaches both exports.
  it("caps every diagram route in the shared style block", () => {
    const html = buildHandbookHtml("demo", [
      { title: "T", category: "C", meta: meta({}), contentHtml: "<p>x</p>" },
    ]);
    for (const sel of [".mermaid svg", ".mermaid-block svg", ".diagram-content svg"])
      expect(html, `${sel} must be capped`).toContain(sel);
    // The viewer's viewport must not keep its on-screen crop in a static page.
    expect(html).toContain(".diagram-vp { height: auto; overflow: visible; }");
  });

  it("omits freshness entirely when no HEAD is given", () => {
    const sections: HandbookSection[] = [
      { title: "Overview", category: "Start here", meta: meta({}), contentHtml: "<p>a</p>", behind: 5 },
    ];
    const html = buildHandbookHtml("demo", sections); // headSha defaults to ""
    expect(html).not.toContain("behind HEAD");
    expect(html).not.toContain("current as of");
  });
});

// The pure half of flattenDiagrams (the DOM half cannot run here): a diagram
// keeps a max-width equal to its NATURAL width and scales down through
// width="100%" — never up. The inline max-width is load-bearing: without it
// the stylesheet's `max-width: 100%` is the only cap, and a three-node graph
// renders at the full column width.
describe("flattenedSvgSizing", () => {
  it("restores the natural width as the cap when the viewer set max-width: none", () => {
    expect(flattenedSvgSizing("0 0 640 200", "none")).toEqual({ maxWidth: "640px", scale: true });
  });
  it("keeps mermaid.run's own inline max-width (its natural size)", () => {
    expect(flattenedSvgSizing("0 0 640 200", "640px")).toEqual({ maxWidth: "640px", scale: true });
    expect(flattenedSvgSizing("0, 0, 1400, 900", "1400px")).toEqual({ maxWidth: "1400px", scale: true });
  });
  it("leaves a diagram without a usable viewBox sized as it is", () => {
    expect(flattenedSvgSizing(null, "none")).toEqual({ maxWidth: null, scale: false });
    expect(flattenedSvgSizing("0 0 0 0", "")).toEqual({ maxWidth: null, scale: false });
    expect(flattenedSvgSizing("garbage", "300px")).toEqual({ maxWidth: "300px", scale: false });
  });
});

describe("citeLegend / remoteImageNote", () => {
  it("words broken and unchecked citations apart, each under its own mark", () => {
    const both = citeLegend(2, 1);
    expect(both).toContain("2 citations marked");
    expect(both).toContain('data-status="missing"');
    expect(both).toContain("did not resolve");
    expect(both).toContain("1 citation marked");
    expect(both).toContain('data-status="unverified"');
    expect(both).toContain("was not checked");
    expect(citeLegend(0, 0)).toBe("");
    expect(citeLegend(1, 0)).not.toContain("not checked");
    expect(citeLegend(0, 3)).not.toContain("did not resolve");
  });
  it("explains a missing remote image once, in the handbook footer too", () => {
    expect(remoteImageNote(0)).toBe("");
    expect(remoteImageNote(1)).toContain("1 linked image is not included");
    const html = buildHandbookHtml("demo", [
      { title: "T", category: "C", meta: meta({}), contentHtml: '<p><img src="https://x/y.png"><img src="data:image/png;base64,AA"></p>' },
    ]);
    expect(html).toContain("1 linked image is not included");
  });
});

describe("export stylesheet", () => {
  it("wraps code on paper, breaks table cells, and strikes only broken citations", () => {
    const html = buildHandbookHtml("demo", [
      { title: "T", category: "C", meta: meta({}), contentHtml: "<p>x</p>" },
    ]);
    expect(html).toMatch(/@media print \{[\s\S]*\.doc-content pre, \.doc-content pre code \{ white-space: pre-wrap; overflow-wrap: anywhere; \}/);
    expect(html).toContain("overflow-wrap: anywhere; }"); // the td/th rule
    expect(html).toContain(".table-wrap { overflow-x: auto;");
    expect(html).toContain('.cite[data-status="missing"], .cite[data-status="out_of_range"] {\n  text-decoration: line-through dotted;');
    expect(html).not.toMatch(/\.cite\[data-status\] \{[^}]*line-through/);
    expect(html).toContain('<span class="hb-toc-row">');
  });
});
