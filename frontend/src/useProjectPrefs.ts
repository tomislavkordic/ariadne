import {
  useCallback,
  useEffect,
  useState,
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
} from "react";
import { load, remove, save } from "./prefs";
import { reportIdentity } from "./reportIdentity";
import { staleDismissKey } from "./staleDismiss";
import type { ReportMeta, Staleness } from "./types";

// The per-project UI prefs — read marks, pins, the staleness-banner dismissal,
// the first-run guide's dismissal — as one hook: their state, the per-project
// load, their persistence, and the mutators the shell hands to components.
// Extracted from app.tsx because it is pure state + localStorage with no bridge
// call, so it is the lowest-risk slice of the shell to move, and because its
// one real hazard (writing the OLD project's set under the NEW project's key
// during a switch) is easier to reason about in one place.
//
// Persistence is an EFFECT keyed on the state, not a `save()` inside each
// setState updater. Updaters must be pure — React calls them twice under
// StrictMode (main.tsx renders under it; the cheapest detector of impure
// updaters and effect-cleanup bugs), so a write there would land twice. The effects are
// guarded by `prefsProject`, the project whose prefs are currently LOADED,
// which is set in the same batch as the loaded sets: on a switch the render
// that carries the new projectId still carries the old sets and the old
// prefsProject, so the guard skips it; the next render carries the new sets and
// the new prefsProject together, and the (idempotent) write lands under the
// right key.
export function useProjectPrefs(
  projectId: string,
  projectIdRef: MutableRefObject<string>,
  reports: ReportMeta[],
) {
  const [readReports, setReadReports] = useState<Set<string>>(new Set());
  const [pinned, setPinned] = useState<Set<string>>(new Set());
  const [staleDismissed, setStaleDismissed] = useState("");
  const [onboardDismissed, setOnboardDismissed] = useState(false);
  // Which project the four values above were loaded for ("" = none).
  const [prefsProject, setPrefsProject] = useState("");

  // Strings only: the store is hand-editable, and a string where the array
  // belongs would otherwise become a set of characters, non-string members a
  // set `has` can never match — both written straight back by the persist
  // effects below. (paramMemory.ts applies the same rule to the form memory.)
  const readSet = (key: string): Set<string> => {
    try {
      const v: unknown = JSON.parse(load(key, "[]"));
      return new Set(
        Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [],
      );
    } catch {
      return new Set();
    }
  };

  // Load on switch. Deleting ~/.clew (or clearing localStorage) resets it.
  useEffect(() => {
    if (!projectId) {
      setReadReports(new Set());
      setPinned(new Set());
      setStaleDismissed("");
      setOnboardDismissed(false);
      setPrefsProject("");
      return;
    }
    setReadReports(readSet(`read.${projectId}`));
    setPinned(readSet(`pinned.${projectId}`));
    setStaleDismissed(load(`staledismiss.${projectId}`, ""));
    setOnboardDismissed(load(`onboarded.${projectId}`, "") === "1");
    setPrefsProject(projectId);
  }, [projectId]);

  // Persist — only once the loaded project matches the current one (see above).
  // Each effect also fires once right after a load, since the load gives every
  // value a fresh identity: that write puts back exactly what was read, which
  // is idempotent and cheap — not a bug to "fix" with a dirty flag, which
  // would only add a second piece of state to keep in step with the first.
  const loaded = prefsProject !== "" && prefsProject === projectId;
  useEffect(() => {
    if (loaded) save(`read.${prefsProject}`, JSON.stringify([...readReports]));
  }, [loaded, prefsProject, readReports]);
  useEffect(() => {
    if (loaded) save(`pinned.${prefsProject}`, JSON.stringify([...pinned]));
  }, [loaded, prefsProject, pinned]);
  useEffect(() => {
    if (!loaded) return;
    // "Nothing dismissed" is the ABSENCE of the key, not an empty string —
    // otherwise every project visited mints an empty staledismiss entry.
    if (staleDismissed) save(`staledismiss.${prefsProject}`, staleDismissed);
    else remove(`staledismiss.${prefsProject}`);
  }, [loaded, prefsProject, staleDismissed]);
  useEffect(() => {
    if (loaded && onboardDismissed) save(`onboarded.${prefsProject}`, "1");
  }, [loaded, prefsProject, onboardDismissed]);

  // Opening a report marks it read — the id is the specific run, so a
  // regenerated report goes back to unread until opened again. Reads the
  // project from the ref so its identity is stable across a switch (the
  // mark-on-open effect in app.tsx depends on it).
  const markRead = useCallback(
    (id: string) => {
      if (!projectIdRef.current) return;
      setReadReports((prev) => (prev.has(id) ? prev : new Set(prev).add(id)));
    },
    [projectIdRef],
  );
  // The inverse — "come back to this later". Clears the marks for EVERY run of
  // the report's identity: the sidebar's unread dot keys on the group's latest
  // run, so un-marking an older run opened from History would change nothing.
  const markUnread = useCallback(
    (meta: ReportMeta) => {
      const identity = reportIdentity(meta);
      setReadReports((prev) => {
        const next = new Set(prev);
        for (const r of reports) if (reportIdentity(r) === identity) next.delete(r.id);
        next.delete(meta.id);
        return next.size === prev.size ? prev : next;
      });
    },
    [reports],
  );
  const markAllRead = useCallback(() => {
    setReadReports((prev) => {
      const next = new Set(prev);
      for (const r of reports) next.add(r.id);
      return next;
    });
  }, [reports]);
  // Pin/unpin a report's IDENTITY (report_id + subject), so the pin follows the
  // report through regeneration rather than sticking to one run.
  const togglePin = useCallback((meta: ReportMeta) => {
    const identity = reportIdentity(meta);
    setPinned((prev) => {
      const next = new Set(prev);
      if (next.has(identity)) next.delete(identity);
      else next.add(identity);
      return next;
    });
  }, []);
  // Dismiss the staleness banner for exactly the (latest report, HEAD) pair it
  // states (staleDismiss.ts) — either fact changing brings it back.
  const dismissStale = useCallback((s: Staleness) => {
    setStaleDismissed(staleDismissKey(s) ?? "");
  }, []);
  const dismissOnboarding = useCallback(() => setOnboardDismissed(true), []);

  return {
    readReports,
    // Exposed for useProjectData's pruning of ids that no longer exist; the
    // persistence effect above covers whatever it sets.
    setReadReports: setReadReports as Dispatch<SetStateAction<Set<string>>>,
    pinned,
    staleDismissed,
    onboardDismissed,
    markRead,
    markUnread,
    markAllRead,
    togglePin,
    dismissStale,
    dismissOnboarding,
  };
}
