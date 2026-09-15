// When the guided first run is the project home instead of the dashboard.
// Pure so the rule is tested. The naive rule — "not dismissed and not every
// starter report read" — would make a three-item checklist hide the dashboard
// of a project with dozens of stale reports, and bring the guide back on a
// mature project whenever a starter report is regenerated (a new run is
// unread).
import type { StarterStep } from "./components/FirstRunGuide";

export function shouldShowGuide(input: {
  /** The per-project "onboarded" pref: dismissed by hand, or completed once. */
  dismissed: boolean;
  steps: StarterStep[];
  /** module ids of every stored report in the project */
  reportModuleIds: Iterable<string>;
}): boolean {
  const { dismissed, steps } = input;
  if (dismissed || steps.length === 0) return false;
  if (steps.every((s) => s.status === "read")) return false;
  // Reports beyond the starter set mean the project is past its first run:
  // the dashboard, with its staleness triage, is the home it needs.
  const starter = new Set(steps.map((s) => s.id));
  for (const id of input.reportModuleIds) if (!starter.has(id)) return false;
  return true;
}

/** True once every starter report has been read — the moment the pref should
 *  record completion, so a later regeneration cannot bring the guide back. */
export function guideCompleted(steps: StarterStep[]): boolean {
  return steps.length > 0 && steps.every((s) => s.status === "read");
}
