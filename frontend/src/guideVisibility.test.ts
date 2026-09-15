import { describe, expect, it } from "vitest";
import { guideCompleted, shouldShowGuide } from "./guideVisibility";
import type { StarterStep, StarterStatus } from "./components/FirstRunGuide";

const step = (id: string, status: StarterStatus): StarterStep => ({
  id,
  name: id,
  description: "",
  status,
});
const fresh = [step("overview", "pending"), step("tour", "pending"), step("run", "pending")];

describe("shouldShowGuide", () => {
  it("shows for a fresh project with nothing generated", () => {
    expect(shouldShowGuide({ dismissed: false, steps: fresh, reportModuleIds: [] })).toBe(true);
  });
  it("keeps showing while starter reports exist but are unread", () => {
    const steps = [step("overview", "ready"), step("tour", "running"), step("run", "pending")];
    expect(shouldShowGuide({ dismissed: false, steps, reportModuleIds: ["overview"] })).toBe(true);
  });
  it("yields to the dashboard once the project has reports beyond the starter set", () => {
    const steps = [step("overview", "ready"), step("tour", "ready"), step("run", "ready")];
    expect(
      shouldShowGuide({ dismissed: false, steps, reportModuleIds: ["overview", "tour", "run", "architecture"] }),
    ).toBe(false);
  });
  it("is gone once dismissed, completed, or when there are no starter modules", () => {
    expect(shouldShowGuide({ dismissed: true, steps: fresh, reportModuleIds: [] })).toBe(false);
    const done = [step("overview", "read"), step("tour", "read"), step("run", "read")];
    expect(shouldShowGuide({ dismissed: false, steps: done, reportModuleIds: ["overview"] })).toBe(false);
    expect(shouldShowGuide({ dismissed: false, steps: [], reportModuleIds: [] })).toBe(false);
  });
  it("failed and parked steps still count as unfinished", () => {
    const steps = [step("overview", "failed"), step("tour", "parked"), step("run", "read")];
    expect(shouldShowGuide({ dismissed: false, steps, reportModuleIds: ["run"] })).toBe(true);
  });
});

describe("guideCompleted", () => {
  it("is true only when every step has been read", () => {
    expect(guideCompleted([step("a", "read"), step("b", "read")])).toBe(true);
    expect(guideCompleted([step("a", "read"), step("b", "ready")])).toBe(false);
    expect(guideCompleted([])).toBe(false);
  });
});
