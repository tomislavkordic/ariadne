import { describe, expect, it } from "vitest";
import { escapeHtml } from "./escapeHtml";

describe("escapeHtml", () => {
  it("escapes all five markup-significant characters", () => {
    expect(escapeHtml(`<a href="x" title='y'>&</a>`)).toBe(
      "&lt;a href=&quot;x&quot; title=&#39;y&#39;&gt;&amp;&lt;/a&gt;",
    );
  });
  it("escapes the ampersand first, so an existing entity is not double-decoded", () => {
    expect(escapeHtml("&lt;")).toBe("&amp;lt;");
  });
  it("leaves plain text alone", () => {
    expect(escapeHtml("graph TD; A-->B")).toBe("graph TD; A--&gt;B");
    expect(escapeHtml("plain")).toBe("plain");
  });
});
