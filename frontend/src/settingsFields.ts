import type { Settings } from "./types";

// The editable settings fields, in one place.
//
// This exists because the same field is named in three surfaces — the form
// control, the "Discard unsaved changes?" prompt, and the post-save notice —
// and hand-written copies drift. A prompt that protects a field must call it
// what the form calls it, or the person deciding what to discard is deciding
// about a field they cannot find.
//
// `restart` is the other rule worth centralising: every field here is written
// to the same config.json, but only max_concurrent_runs is captured at engine
// construction (the semaphore) — everything else is read at its point of use
// and applied live by SaveSettings. A save is therefore either "in effect now"
// or "takes effect when Ariadne restarts", and getting that backwards tells
// the user a limit is live when it isn't — the reassuring direction, which is
// the one this codebase refuses to be wrong in.
export type EditableKey =
  | "default_agent"
  | "max_concurrent_runs"
  | "max_run_minutes"
  | "max_runs_per_module"
  | "max_spend_usd_per_session"
  | "max_spend_usd_per_month"
  | "max_turns_per_run"
  | "notify_in_background"
  | "editor_command"
  | "claude_path"
  | "codex_path"
  | "agent_models";

export interface SettingsField {
  key: EditableKey;
  /** The field's name. Used wherever prose refers to it, prompts included. */
  label: string;
  /** Appended to the label in the FORM only, where the unit aids input. */
  unit?: string;
  /** True when the value is read once at startup, so a save needs a restart. */
  restart: boolean;
}

export const SETTINGS_FIELDS: SettingsField[] = [
  // Live: the engine reads the default agent per run (SetDefaultAgent).
  { key: "default_agent", label: "Agent", restart: false },
  // The one genuinely structural field: the semaphore is sized at construction.
  { key: "max_concurrent_runs", label: "Concurrent runs", restart: true },
  // Live for runs that START after saving — an in-flight run keeps the
  // deadline it began under (SetRunTimeout).
  { key: "max_run_minutes", label: "Run timeout", unit: "(minutes)", restart: false },
  // Live: retention is read per save (Store.SetRetention).
  { key: "max_runs_per_module", label: "Runs kept per report", restart: false },
  // Live, unlike the other limits: nothing captures the cap — checkSpend reads
  // it per call — so App.SaveSettings applies it through Engine.SetSpendCap.
  // That is what makes setting it to 0 mean "no limit" when you save it rather
  // than at the next launch.
  { key: "max_spend_usd_per_session", label: "Session spend cap", unit: "($)", restart: false },
  // Live the same way (Engine.SetMonthSpendCap). Unlike the session cap it is
  // enforced against the persistent ledger's month total, so it survives a
  // crash or relaunch — and is not lifted by the activity panel's Reset.
  { key: "max_spend_usd_per_month", label: "Monthly spend cap", unit: "($)", restart: false },
  // Live for the same reason the spend cap is: the engine reads the limit per
  // run (Engine.SetTurnLimit), so nothing has to be rebuilt for it.
  { key: "max_turns_per_run", label: "Turn limit", unit: "(turns per run)", restart: false },
  // Live: App.Notify reads it per call.
  { key: "notify_in_background", label: "Background notifications", restart: false },
  { key: "editor_command", label: "Editor command", restart: false },
  { key: "claude_path", label: "Claude CLI path", restart: false },
  { key: "codex_path", label: "Codex CLI path (experimental)", restart: false },
  // Live: the engine reads each pin when it builds the request
  // (Engine.SetAgentModel). A map, so the comparisons below go by content.
  { key: "agent_models", label: "Models", restart: false },
];

// Field equality by CONTENT: agent_models is a map, and identity comparison
// would report it changed on every setField spread.
const differs = (draft: Settings, saved: Settings, k: EditableKey) =>
  JSON.stringify(draft[k]) !== JSON.stringify(saved[k]);

const byKey = new Map(SETTINGS_FIELDS.map((f) => [f.key, f]));

/**
 * The form's label: the plain name plus its unit, when it has one. The plain
 * name itself needs no accessor — prose surfaces get it from
 * changedFieldLabels, which is already table-driven.
 */
export const fieldFormLabel = (key: EditableKey): string => {
  const f = byKey.get(key);
  if (!f) return key;
  return f.unit ? `${f.label} ${f.unit}` : f.label;
};

/** Labels of the fields whose draft value differs from what was last saved. */
export function changedFieldLabels(
  draft: Settings | null,
  saved: Settings | null,
): string[] {
  if (!draft || !saved) return [];
  return SETTINGS_FIELDS.filter((f) => differs(draft, saved, f.key)).map(
    (f) => f.label,
  );
}

/**
 * Whether the pending changes include anything the running app cannot pick up.
 * False when nothing changed — there is no restart to ask for.
 */
export function needsRestart(
  draft: Settings | null,
  saved: Settings | null,
): boolean {
  return restartFieldLabels(draft, saved).length > 0;
}

/**
 * The labels of pending changes the running app cannot pick up. Labels rather
 * than a boolean so a MIXED save (a restart-bound field together with live
 * ones) can NAME what is waiting instead of stamping "takes effect on
 * restart" over values that are already in force — wrong in the reassuring
 * direction for a lowered spend cap saved alongside the concurrency limit.
 */
export function restartFieldLabels(
  draft: Settings | null,
  saved: Settings | null,
): string[] {
  if (!draft || !saved) return [];
  return SETTINGS_FIELDS.filter(
    (f) => f.restart && differs(draft, saved, f.key),
  ).map((f) => f.label);
}

/** Whether the pending changes include any field that applies live. */
export function hasLiveChanges(
  draft: Settings | null,
  saved: Settings | null,
): boolean {
  if (!draft || !saved) return false;
  return SETTINGS_FIELDS.some(
    (f) => !f.restart && differs(draft, saved, f.key),
  );
}
