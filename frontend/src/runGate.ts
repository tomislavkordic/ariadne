import type { ModuleSpec } from "./types";
import { shadowsExisting } from "./moduleOrigin";

// The decision behind startRun (useRunActions.tsx) — the ONE gate every paid
// run passes through — as a pure function, so the rules can be pinned by
// runGate.test.ts: CLAUDE.md's own convention is that a rule whose failure mode
// no Go test, browser or dev run can reach is only ever tested if it is a pure
// function, and this gate's failure modes (a second paid run from a double
// click; a repo-supplied prompt running undisclosed) are exactly that kind.
export type RunDecision =
  // A run of this module is already pending or in flight: do nothing.
  | { kind: "skip-duplicate" }
  // The module is not in the loaded list. FAIL CLOSED: a missing spec means
  // "we cannot tell whether this prompt came from the repository", never "it
  // didn't" — the string-keyed entry points (review a branch, explain a file)
  // can reach this before the list has landed.
  | { kind: "refuse-unknown" }
  // A repo-supplied module that REPLACES an existing one, not yet acknowledged
  // for this project this session: ask first (docs/invariants/01).
  | { kind: "confirm-shadow"; spec: ModuleSpec }
  | { kind: "run"; spec: ModuleSpec };

export function startRunDecision(
  moduleId: string,
  modules: readonly ModuleSpec[],
  busy: boolean, // pending[key] || inFlight.has(key)
  acked: boolean, // this project+module was acknowledged this session, or the caller disclosed (bulk)
): RunDecision {
  if (busy) return { kind: "skip-duplicate" };
  const spec = modules.find((x) => x.id === moduleId);
  if (!spec) return { kind: "refuse-unknown" };
  if (!acked && shadowsExisting(spec)) return { kind: "confirm-shadow", spec };
  return { kind: "run", spec };
}
