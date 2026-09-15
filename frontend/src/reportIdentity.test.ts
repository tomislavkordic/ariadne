import { describe, expect, it } from "vitest";
import { reportIdentity } from "./reportIdentity";

describe("reportIdentity", () => {
  it("keeps a multi-report module's outputs (c4) as distinct identities", () => {
    const context = { report_id: "architecture-context", module_id: "architecture" };
    const container = { report_id: "architecture-container", module_id: "architecture" };
    expect(reportIdentity(context)).not.toBe(reportIdentity(container));
  });

  it("keeps a subject-scoped module's topics (deep-dive) distinct", () => {
    const a = { report_id: "deep-dive", module_id: "deep-dive", subject: "a.go" };
    const b = { report_id: "deep-dive", module_id: "deep-dive", subject: "b.go" };
    expect(reportIdentity(a)).not.toBe(reportIdentity(b));
  });

  it("groups reruns of the same report+subject together", () => {
    const run1 = { report_id: "overview", module_id: "overview" };
    const run2 = { report_id: "overview", module_id: "overview" };
    expect(reportIdentity(run1)).toBe(reportIdentity(run2));
  });

});
