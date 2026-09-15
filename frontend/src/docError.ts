// The wording of the document pane's error fallback (components/
// DocumentBoundary.tsx), pure so the two rules it applies are unit-tested:
// the reason is the thrown value's own message — one line, bounded — and a
// value with no message still names its type rather than reading "undefined".

// The longest reason the fallback shows; the full text goes to the activity
// log, whose lines carry their whole text as a tooltip.
export const MAX_REASON_CHARS = 300;

export function docErrorReason(err: unknown): string {
  let text: string;
  if (err instanceof Error) text = err.message.trim() || err.name;
  else if (typeof err === "string") text = err.trim();
  else text = String(err);
  // One line: a stack-bearing message keeps only its first line.
  text = text.split("\n")[0].trim();
  if (!text) text = "unknown error";
  return text.length > MAX_REASON_CHARS ? `${text.slice(0, MAX_REASON_CHARS - 1)}…` : text;
}

// The sentence the fallback leads with, for the surface that failed.
export function docErrorTitle(subject: "document" | "thread"): string {
  return subject === "thread"
    ? "This Q&A thread could not be rendered."
    : "This document could not be rendered.";
}
