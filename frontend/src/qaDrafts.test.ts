import { beforeEach, describe, expect, it } from "vitest";
import { clearDrafts, draftFor, setDraft } from "./qaDrafts";

describe("qaDrafts", () => {
  beforeEach(clearDrafts);
  it("keeps a draft per thread and returns an empty string for none", () => {
    expect(draftFor("r1")).toBe("");
    setDraft("r1", "what does");
    setDraft("", "project-wide");
    expect(draftFor("r1")).toBe("what does");
    expect(draftFor("")).toBe("project-wide");
    expect(draftFor("r2")).toBe("");
  });
  it("forgets a thread's draft when it is set empty", () => {
    setDraft("r1", "x");
    setDraft("r1", "");
    expect(draftFor("r1")).toBe("");
  });
});
