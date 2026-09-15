// The behaviour every scripted scroll in the shell passes to scrollIntoView
// (the Sections jump, the citation-badge jump, ⌘F's Enter). The stylesheet
// already stands its animations down under prefers-reduced-motion; the JS
// scrolls asked for "smooth" regardless, so a reader who turned motion off
// still got the one animation the OS setting exists to remove. DOM by nature,
// so no unit test; guarded for the vitest environment.
export const scrollBehavior = (): ScrollBehavior =>
  typeof window !== "undefined" &&
  typeof window.matchMedia === "function" &&
  window.matchMedia("(prefers-reduced-motion: reduce)").matches
    ? "auto"
    : "smooth";
