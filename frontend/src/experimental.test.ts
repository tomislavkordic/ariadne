import { describe, expect, it } from "vitest";
import { experimentalPlatform, isExperimentalAgent } from "./experimental";

describe("experimental", () => {
  it("marks codex and only codex", () => {
    expect(isExperimentalAgent("codex")).toBe(true);
    expect(isExperimentalAgent("claude")).toBe(false);
    expect(isExperimentalAgent("")).toBe(false);
  });
  it("names Linux and Windows, never macOS", () => {
    expect(experimentalPlatform("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605")).toBeNull();
    expect(experimentalPlatform("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537 Edg/1")).toBe("Windows");
    expect(experimentalPlatform("Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/605")).toBe("Linux");
    expect(experimentalPlatform("")).toBeNull();
  });
});
