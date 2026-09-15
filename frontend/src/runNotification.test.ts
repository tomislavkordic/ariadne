import { describe, expect, it } from "vitest";
import { runNotification } from "./runNotification";
import type { ReportMeta, RunStatus } from "./types";

const status = (over: Partial<RunStatus> = {}): RunStatus => ({
  run_id: "r1",
  project_id: "p",
  module_id: "overview",
  ...over,
});

describe("runNotification", () => {
  it("names the module in every title", () => {
    for (const k of ["done", "error", "paused"] as const)
      expect(runNotification(k, status()).title).toContain("overview");
  });

  it("names the project only when one is given", () => {
    expect(runNotification("done", status(), "Other repo").title).toBe(
      "overview · Other repo finished",
    );
    expect(runNotification("error", status(), "Other repo").title).toBe(
      "overview · Other repo failed",
    );
    expect(runNotification("paused", status()).title).toBe("overview parked");
  });

  it("done counts the reports, singular and plural", () => {
    expect(runNotification("done", status({ reports: [{ id: "a" }] as ReportMeta[] })).body).toBe(
      "1 report ready to read.",
    );
    expect(
      runNotification("done", status({ reports: [{ id: "a" }, { id: "b" }] as ReportMeta[] })).body,
    ).toBe("2 reports ready to read.");
    expect(runNotification("done", status()).body).toBe("Finished.");
  });

  it("error keeps the message to one bounded line", () => {
    const long = "first line " + "x".repeat(400) + "\nsecond line";
    const body = runNotification("error", status({ error: long })).body;
    expect(body.startsWith("first line")).toBe(true);
    expect(body).not.toContain("second line");
    expect(body.length).toBeLessThanOrEqual(200);
    expect(runNotification("error", status()).body).toBe("The run did not complete.");
  });

  it("paused says what to do about it", () => {
    expect(runNotification("paused", status()).body).toContain("Resume");
  });
});
