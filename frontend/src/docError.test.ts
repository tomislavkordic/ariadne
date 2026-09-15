import { describe, expect, it } from "vitest";
import { MAX_REASON_CHARS, docErrorReason, docErrorTitle } from "./docError";

describe("docErrorReason", () => {
  it("uses an Error's message, first line only", () => {
    expect(docErrorReason(new Error("Parse error on line 3\n  at mermaid"))).toBe(
      "Parse error on line 3",
    );
  });
  it("falls back to the error's name when the message is empty", () => {
    expect(docErrorReason(new TypeError(""))).toBe("TypeError");
  });
  it("accepts a thrown string or other value", () => {
    expect(docErrorReason("  boom  ")).toBe("boom");
    expect(docErrorReason(42)).toBe("42");
    expect(docErrorReason(undefined)).toBe("undefined");
    expect(docErrorReason("")).toBe("unknown error");
  });
  it("bounds a long reason with an ellipsis", () => {
    const out = docErrorReason("x".repeat(1000));
    expect(out.length).toBe(MAX_REASON_CHARS);
    expect(out.endsWith("…")).toBe(true);
  });
});

describe("docErrorTitle", () => {
  it("names the surface that failed", () => {
    expect(docErrorTitle("document")).toBe("This document could not be rendered.");
    expect(docErrorTitle("thread")).toBe("This Q&A thread could not be rendered.");
  });
});
