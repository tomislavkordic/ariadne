import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// Off disk, not `import css from "./style.css?raw"`: vitest replaces every
// CSS import with an empty module unless `css` is enabled, the raw query
// included (measured: a zero-length string), and enabling CSS processing for
// one test is the wrong trade. The declaration for `node:fs` is node-fs.d.ts.
const css = readFileSync(new URL("./style.css", import.meta.url), "utf8");

// The stylesheet's own lint. `make check` has no CSS linter (dependency
// budget), so this guards the two defect classes a linter catches: a selector
// declared twice, 4 000 lines apart, where the later block's `font: inherit`
// silently undoes the first block's 11px mono (the activity bar's cost and
// token chips would render in the body face); and `var()` references to tokens
// no palette defines (`--fg`, `--ok`), whose hard-coded fallbacks are the same
// colour in light and dark. Both checks are
// mechanical, so they live here rather than in a reviewer's head. A third
// rule — every dialog variant is ONE class declared after the base `.dialog`
// — is pinned by the specificity check below: a variant that is not
// (`.dry-dialog` against `.dialog.prompt-dialog`) renders at the wrong width.

const stripComments = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");

// Rule heads at the sheet's top level and inside @media blocks, excluding
// @-rule heads themselves and keyframe steps.
function ruleHeads(body: string): string[] {
  const noKeyframes = body.replace(/@keyframes[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g, "");
  return [...noKeyframes.matchAll(/(?:^|[{}])\s*([^{}@][^{}]*?)\s*\{/g)].map((m) =>
    m[1].replace(/\s+/g, " ").trim(),
  );
}

describe("style.css", () => {
  const body = stripComments(css);

  it("declares every selector once, so one rule cannot silently override another", () => {
    const seen = new Map<string, number>();
    for (const h of ruleHeads(body)) seen.set(h, (seen.get(h) ?? 0) + 1);
    const dupes = [...seen].filter(([, n]) => n > 1).map(([h]) => h);
    expect(dupes).toEqual([]);
  });

  it("references only tokens a palette block defines", () => {
    const defined = new Set([...body.matchAll(/(--[\w-]+)\s*:/g)].map((m) => m[1]));
    const used = new Set([...body.matchAll(/var\((--[\w-]+)/g)].map((m) => m[1]));
    const undefinedTokens = [...used].filter((t) => !defined.has(t) && !t.startsWith("--wails"));
    expect(undefinedTokens).toEqual([]);
  });

  it("keeps every dialog variant a single class declared after the base .dialog", () => {
    const heads = ruleHeads(body);
    const base = heads.indexOf(".dialog");
    expect(base).toBeGreaterThan(-1);
    // A variant is any selector ending in -dialog (plus the two named
    // exceptions) used as a whole rule head; each must come after the base
    // and must not lean on `.dialog.x` for specificity.
    const variants = heads.filter((h) => /(^|,\s*)\.[\w-]*(dialog|codeview)$/.test(h) && h !== ".dialog");
    expect(variants.length).toBeGreaterThan(5);
    for (const v of variants) {
      expect(v, "two-class dialog selector").not.toMatch(/\.dialog\./);
      expect(heads.indexOf(v), `${v} declared before .dialog`).toBeGreaterThan(base);
    }
    // The three that compose with .prompt-dialog are declared after it.
    const prompt = heads.indexOf(".prompt-dialog");
    for (const v of [".usage-dialog", ".dry-dialog, .runs-dialog"]) {
      expect(heads.indexOf(v), `${v} before .prompt-dialog`).toBeGreaterThan(prompt);
    }
  });
});
