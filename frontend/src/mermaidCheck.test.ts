import { describe, expect, it } from "vitest";
import { mermaidVerdict } from "./mermaidCheck";

// No jsdom here, so the real mermaid.parse cannot run (the same constraint
// that keeps sanitize.test.ts pinning a deny-list instead of behavior). What
// IS testable is the contract the backend relies on: a parse success is
// {ok, ""}, a rejection carries the parser's own message — that text is what
// the engine appends to the run's single retry prompt, so losing it would
// tell the agent "invalid" with nothing to fix.

describe("mermaidVerdict", () => {
  it("reports a successful parse as ok with no error", async () => {
    const v = await mermaidVerdict(async () => ({ diagramType: "c4" }), "C4Context\n");
    expect(v).toEqual({ ok: true, error: "" });
  });

  it("carries the parser's own message on rejection", async () => {
    const v = await mermaidVerdict(async () => {
      throw new Error("Parse error on line 3:\n...->>x\nExpecting 'SOLID_OPEN_ARROW'");
    }, "sequenceDiagram\nbroken");
    expect(v.ok).toBe(false);
    expect(v.error).toContain("Parse error on line 3");
    expect(v.error).toContain("Expecting 'SOLID_OPEN_ARROW'");
  });

  it("stringifies a non-Error rejection rather than dropping it", async () => {
    const v = await mermaidVerdict(async () => {
      throw "boom at token 7";
    }, "flowchart TD");
    expect(v.ok).toBe(false);
    expect(v.error).toBe("boom at token 7");
  });

  it("substitutes a stated fallback for a messageless rejection", async () => {
    const v = await mermaidVerdict(async () => {
      throw new Error("   ");
    }, "pie");
    expect(v.ok).toBe(false);
    expect(v.error).toBe(
      "the mermaid parser rejected the diagram without a message",
    );
  });
});
