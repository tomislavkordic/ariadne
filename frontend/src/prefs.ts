// UI preferences in localStorage, all under the `clew.` prefix.
//
// Extracted so app.tsx and the components that keep their own prefs (Sidebar:
// collapsed categories, width, sort, grouping; BottomPanel and QaDock: their
// heights) share ONE accessor pair rather than each re-deriving the prefix —
// and so the per-project removal rule below is unit-testable, which it cannot
// be inline in the shell component.
//
// Both accessors swallow storage failures. localStorage can throw on READ
// (privacy modes, a disabled store) and on WRITE (QuotaExceededError,
// SecurityError); several callers run inside render or inside a setState
// updater, where a throw is a render-time exception — and the shell's error
// boundary would then take the whole window down over a lost preference. A
// pref that fails to persist is logged and forgotten, never fatal.

export const load = (k: string, d: string): string => {
  try {
    return localStorage.getItem("clew." + k) ?? d;
  } catch (e) {
    console.warn(`clew: could not read pref ${k}:`, e);
    return d;
  }
};
/** Persists a pref; false when storage refused (quota, privacy mode) — logged
 * either way, so most callers ignore the result. */
export const save = (k: string, v: string): boolean => {
  try {
    localStorage.setItem("clew." + k, v);
    return true;
  } catch (e) {
    console.warn(`clew: could not persist pref ${k}:`, e);
    return false;
  }
};

/** Drops a pref. The third accessor, so a value that means "nothing" can be
 * absent rather than stored as an empty string — the stale-banner dismissal
 * would otherwise mint an empty `clew.staledismiss.<project>` for every project
 * visited. Swallows failures like the other two. */
export const remove = (k: string): void => {
  try {
    localStorage.removeItem("clew." + k);
  } catch (e) {
    console.warn(`clew: could not remove pref ${k}:`, e);
  }
};

// pick validates an enum-like pref read back from storage — a hand-editable
// string — against the values the app actually understands, falling back to
// the default for anything else (the same rule parseReportSort applies). A
// bad `sidetab` would otherwise render an empty sidebar with no tab lit.
export const pick = <T extends string>(v: string, allowed: readonly T[], d: T): T =>
  (allowed as readonly string[]).includes(v) ? (v as T) : d;

// The per-project UI prefs, keyed `clew.<name>.<projectId>`. Listed explicitly
// (not a suffix match) so removal can never touch the per-module `params.*` /
// `recent.*` prefs (shared across projects, deliberately kept) or the single
// `clew.project` key. Keep in sync when adding a per-project pref.
export const PROJECT_PREF_KEYS = ["read", "onboarded", "pinned", "staledismiss"];

// forgetProjectPrefs drops a removed project's UI prefs. Its generated reports
// are deliberately kept on disk (App.RemoveProject — re-adding the repo restores
// them), but these ephemeral prefs aren't worth hoarding for a gone project; a
// re-add just starts the view fresh (unread marks and the guide reset).
export const forgetProjectPrefs = (projectId: string) => {
  for (const k of PROJECT_PREF_KEYS) remove(`${k}.${projectId}`);
};
