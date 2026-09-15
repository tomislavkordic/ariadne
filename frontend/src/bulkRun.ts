import type { ModuleSpec } from "./types";
import { shadowsExisting } from "./moduleOrigin";

// The wording of a bulk paid confirmation (useRunActions.tsx: runCategory,
// runStale, runStarter). Pure so what it says — that the runs are paid, how
// many there are, how many came from the repository, and never a cost figure
// (docs/invariants/13) — is pinned by bulkRun.test.ts. `targets` must already
// be the list that will actually run: the caller filters busy and unknown
// modules FIRST, so the count here is never larger than what the gate lets
// through (docs/invariants/01).
export function bulkMessage(lead: string, targets: readonly ModuleSpec[]): string {
  const parts = [lead, "Each is a separate, paid agent run."];
  const fromRepo = targets.filter(shadowsExisting).length;
  if (fromRepo > 0)
    parts.push(
      `${fromRepo} of them ${fromRepo === 1 ? "is" : "are"} defined in this repository and replace${fromRepo === 1 ? "s" : ""} a built-in module, so ${fromRepo === 1 ? "its prompt" : "their prompts"} came with the clone.`,
    );
  return parts.join(" ");
}

export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
