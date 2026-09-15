import type { RunStatus } from "./types";

// The text of a system notification for a run that reached a terminal or
// waiting state while the window was not focused (useEngineEvents → App.Notify).
// A pure function so the wording — and WHICH events notify — is pinned by
// runNotification.test.ts; the hook only decides when the window is unfocused.
//
// Parked runs notify because a park waits for a CLICK (docs/invariants/14):
// the whole point of being told is to come back and resume. Failures notify
// because the run was billed and the user may be waiting on it. Successes
// notify because runs take minutes. Nothing else does — queueing, resuming,
// and per-tool events would be noise.
export type RunNotifyKind = "done" | "error" | "paused";

export interface RunNotification {
  title: string;
  body: string;
}

// `project` is the run's project NAME, passed only when it is not the project
// open in the window: two projects generating the same module would otherwise
// notify identically, and with one project the name is noise.
export function runNotification(
  kind: RunNotifyKind,
  s: RunStatus,
  project?: string,
): RunNotification {
  const mod = (s.module_id || "run") + (project ? ` · ${project}` : "");
  switch (kind) {
    case "done": {
      const n = s.reports?.length ?? 0;
      return {
        title: `${mod} finished`,
        body: n > 0 ? `${n} report${n === 1 ? "" : "s"} ready to read.` : "Finished.",
      };
    }
    case "error":
      return {
        title: `${mod} failed`,
        // The error text is agent/engine prose; keep it to one line for a toast.
        body: (s.error ?? "The run did not complete.").split("\n")[0].slice(0, 200),
      };
    case "paused":
      return {
        title: `${mod} parked`,
        body:
          "It reached the turn limit and is waiting for you — Resume continues the same session.",
      };
  }
}
