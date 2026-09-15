// The one HTML escape for text the renderer and the exporters interpolate
// into markup they build themselves (a mermaid source inside its block, a
// title inside <title>/<h1>, a code body inside <pre>). All five characters,
// so the same string is safe in text content AND inside a quoted attribute —
// one helper, so no caller can escape less than another (escapeHtml.test.ts).
export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}
