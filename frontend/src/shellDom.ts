import { sentinelSelector, type ShellSentinel } from "./reservedMarkup";

// shellHas answers "does the SHELL currently have an element matching this
// selector" — ignoring matches inside agent content (.prose). The shell reads
// its own state from the DOM in a few places (an open .overlay, a .select-pop,
// the popovers that own Escape), and DOMPurify keeps `class`, so a report
// containing <div class="overlay"> would otherwise read as an open modal:
// shortcuts standing down, Escape aimed at a dialog that is not there. The
// reserved-class strip (reservedMarkup.ts) removes such classes from agent
// prose too; this is the second half, so neither alone is load-bearing.
//
// The selector is TYPED against SHELL_SENTINELS: a call site naming a class
// that list does not carry is a compile error, which is what keeps the strip
// and the shell's queries covering the same set — a sentinel the strip does
// not know is one agent prose could paint.
export type ShellSentinelSelector = `.${ShellSentinel}`;

export function shellHas(selector: ShellSentinelSelector): boolean {
  return queryShell(selector);
}

// Several sentinels in one query — `shellHasAny("overlay", "find-bar",
// ...ESCAPE_POPOVERS)` — for the two Escape handlers, which stand down on the
// whole popover list at once. Typed the same way; the selector string is
// built here, never passed in.
export function shellHasAny(...sentinels: readonly ShellSentinel[]): boolean {
  return queryShell(sentinelSelector(sentinels));
}

function queryShell(selector: string): boolean {
  for (const el of Array.from(document.querySelectorAll(selector)))
    if (!el.closest(".prose")) return true;
  return false;
}
