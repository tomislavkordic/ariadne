import { describe, expect, it } from "vitest";
import { bulkMessage, plural } from "./bulkRun";
import type { ModuleSpec } from "./types";

const spec = (over: Partial<ModuleSpec>): ModuleSpec =>
  ({ id: "m", name: "M", origin: "builtin", enabled: true, ...over }) as ModuleSpec;

describe("bulkMessage", () => {
  it("always says the runs are paid and never quotes a cost", () => {
    const msg = bulkMessage("Run 2 modules?", [spec({}), spec({ id: "n" })]);
    expect(msg).toBe("Run 2 modules? Each is a separate, paid agent run.");
    expect(msg).not.toMatch(/\$/);
  });

  it("counts the repo-supplied replacements, singular and plural", () => {
    const shadow = spec({ id: "s", origin: "project", overrides: "builtin" });
    expect(bulkMessage("Run?", [shadow, spec({})])).toContain(
      "1 of them is defined in this repository and replaces a built-in module, so its prompt came with the clone.",
    );
    expect(bulkMessage("Run?", [shadow, spec({ ...shadow, id: "t" })])).toContain(
      "2 of them are defined in this repository and replace a built-in module, so their prompts came with the clone.",
    );
    // A repo's own NEW module replaces nothing and is not disclosed as a shadow.
    expect(bulkMessage("Run?", [spec({ origin: "project" })])).not.toContain("repository");
  });

  it("plural", () => {
    expect(plural(1, "module")).toBe("1 module");
    expect(plural(3, "report")).toBe("3 reports");
  });
});
