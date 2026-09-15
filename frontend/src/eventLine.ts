// The activity line for one agent event, shared by the run cards (run:event)
// and the Q&A docks (ask:event) so the two surfaces phrase the same event the
// same way. Pure, so the phrasing is unit-tested.
//
// A "progress" event is meter STATE, not a log line: it replaces the card's
// activity line ("writing… 24 KB") and must never reach the activity log —
// the adapter emits one per KB of generated text, which over a 60 KB report
// would be sixty log lines saying nothing a reader keeps.
export interface AgentEvent {
  type: string;
  text?: string;
  tool?: string;
  detail?: string;
}

export function eventLine(e: AgentEvent, initLabel = "session started"): string {
  switch (e.type) {
    case "tool":
      return `${e.tool ?? ""} ${e.detail ?? ""}`.trim();
    case "init":
      return `${initLabel}${e.detail ? ` · ${e.detail}` : ""}`;
    case "progress":
      return e.detail ? `${e.text || "writing…"} ${e.detail}` : e.text || "writing…";
    default:
      return e.text || e.detail || e.type;
  }
}

/** Events that update the activity line but are never logged. */
export const isProgressEvent = (e: AgentEvent): boolean => e.type === "progress";
