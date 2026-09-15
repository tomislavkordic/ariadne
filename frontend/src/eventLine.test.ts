import { describe, expect, it } from "vitest";
import { eventLine, isProgressEvent } from "./eventLine";

describe("eventLine", () => {
  it("phrases tool, init and progress events, and falls back to text/detail/type", () => {
    expect(eventLine({ type: "tool", tool: "Read", detail: "go.mod" })).toBe("Read go.mod");
    expect(eventLine({ type: "tool", tool: "Glob" })).toBe("Glob");
    expect(eventLine({ type: "init", detail: "claude-opus-5" })).toBe("session started · claude-opus-5");
    expect(eventLine({ type: "init" }, "thinking…")).toBe("thinking…");
    expect(eventLine({ type: "progress", text: "writing…" })).toBe("writing…");
    expect(eventLine({ type: "progress", text: "writing…", detail: "24 KB" })).toBe("writing… 24 KB");
    expect(eventLine({ type: "text", text: "looking at auth" })).toBe("looking at auth");
    expect(eventLine({ type: "error", detail: "boom" })).toBe("boom");
    expect(eventLine({ type: "mystery" })).toBe("mystery");
  });

  it("marks only progress as unloggable", () => {
    expect(isProgressEvent({ type: "progress" })).toBe(true);
    expect(isProgressEvent({ type: "tool" })).toBe(false);
  });
});
