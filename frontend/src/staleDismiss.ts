import type { Staleness } from "./types";

// Dismissal for the staleness banner. The banner states two facts — the newest
// report's commit and HEAD — so a dismissal is scoped to exactly that pair:
// generate a report or move HEAD and the banner is back, because the facts it
// would state are new. Never a permanent "don't tell me again": staleness is a
// fact the app must keep surfacing (docs/invariants/18), the reader only gets
// to acknowledge a specific instance of it.
//
// The quiet variants ("Current with HEAD", "No reports yet") are status lines,
// not alerts, and are not dismissible — there is nothing to acknowledge.

// staleDismissKey returns the key a dismissal of THIS banner state is stored
// under, or null when the banner in that state has nothing to dismiss.
export function staleDismissKey(s: Staleness): string | null {
  if (!s.latest_sha) return null; // "No reports yet"
  if (s.behind === 0 && s.ahead === 0) return null; // "Current with HEAD"
  return `${s.latest_sha}:${s.head_sha}`;
}

// isStaleDismissed says whether the banner for `s` was dismissed — i.e. the
// saved key (from clew.staledismiss.<projectId>) names this exact pair.
export function isStaleDismissed(s: Staleness, saved: string): boolean {
  const k = staleDismissKey(s);
  return k !== null && saved === k;
}
