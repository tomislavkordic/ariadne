import { describe, expect, it } from "vitest";
import {
  SETTINGS_FIELDS,
  changedFieldLabels,
  fieldFormLabel,
  hasLiveChanges,
  needsRestart,
  restartFieldLabels,
  type EditableKey,
} from "./settingsFields";
import type { Settings } from "./types";

const base: Settings = {
  default_agent: "claude-code",
  max_concurrent_runs: 2,
  max_run_minutes: 30,
  max_runs_per_module: 25,
  max_spend_usd_per_session: 25,
  max_spend_usd_per_month: 0,
  max_turns_per_run: 40,
  notify_in_background: true,
  editor_command: "",
  claude_path: "",
  codex_path: "",
  agent_models: {},
  agents: ["claude-code"],
  max_concurrency: 8,
  max_turn_limit: 500,
};

describe("SETTINGS_FIELDS", () => {
  it("covers every editable key exactly once", () => {
    const keys = SETTINGS_FIELDS.map((f) => f.key);
    expect(new Set(keys).size).toBe(keys.length);
    // Every listed key must exist on Settings — a typo'd key would silently
    // never compare equal and so would report as "always changed".
    for (const k of keys) expect(k in base).toBe(true);
  });

  it("separates the plain name from the form's unit suffix", () => {
    // The prompt says "Run timeout"; the form says "Run timeout (minutes)".
    // One source, two renderings — the drift this module exists to prevent.
    // Pinned through the two renderings production actually uses: the plain
    // name reaches prose via changedFieldLabels (the discard prompt and the
    // post-save notice), the unit suffix via fieldFormLabel (form controls).
    expect(changedFieldLabels({ ...base, max_run_minutes: 45 }, base)).toEqual([
      "Run timeout",
    ]);
    expect(fieldFormLabel("max_run_minutes")).toBe("Run timeout (minutes)");
    // No unit → no suffix; the two renderings coincide.
    expect(fieldFormLabel("claude_path")).toBe("Claude CLI path");
  });
});

describe("changedFieldLabels", () => {
  it("is empty when nothing changed", () => {
    expect(changedFieldLabels(base, base)).toEqual([]);
  });

  it("names only what actually differs", () => {
    const draft = { ...base, max_run_minutes: 45, editor_command: "zed {file}" };
    expect(changedFieldLabels(draft, base)).toEqual([
      "Run timeout",
      "Editor command",
    ]);
  });

  it("ignores the non-editable bounds that ride along on Settings", () => {
    // agents/max_concurrency are backend-supplied context, not form fields; a
    // change there must not claim the user has unsaved edits.
    const draft = { ...base, agents: ["claude-code", "codex"], max_concurrency: 4 };
    expect(changedFieldLabels(draft, base)).toEqual([]);
  });

  it("returns nothing before the form has loaded", () => {
    expect(changedFieldLabels(null, base)).toEqual([]);
    expect(changedFieldLabels(base, null)).toEqual([]);
  });
});

describe("needsRestart", () => {
  it("is false when nothing changed", () => {
    expect(needsRestart(base, base)).toBe(false);
  });

  // The tool paths are consulted per use, so saving them is live. Claiming a
  // restart here would send the user to relaunch for no reason.
  it("is false for a tools-only change", () => {
    expect(
      needsRestart({ ...base, editor_command: "zed {file}:{line}" }, base),
    ).toBe(false);
    expect(needsRestart({ ...base, claude_path: "/usr/local/bin/claude" }, base)).toBe(
      false,
    );
  });

  // Everything except the semaphore applies live: the spend cap, the
  // turn limit, the wall-clock ceiling, the default agent, and retention are
  // all read at their point of use and re-applied by SaveSettings. Claiming a
  // restart for any of them would send the user to relaunch — destroying
  // in-flight runs — for a limit that is already in effect.
  it("is false for every live field — and the live set is exactly this one", () => {
    // Stated as a SET, not a loop over whatever the roster flags: a field added
    // to SETTINGS_FIELDS must be classified here too, and the roster's flags
    // must match what SaveSettings applies live (invariant 17).
    const live: EditableKey[] = [
      "default_agent",
      "max_run_minutes",
      "max_runs_per_module",
      "max_spend_usd_per_session",
      "max_spend_usd_per_month",
      "max_turns_per_run",
      "notify_in_background",
      "editor_command",
      "claude_path",
      "codex_path",
      "agent_models",
    ];
    expect(SETTINGS_FIELDS.filter((f) => !f.restart).map((f) => f.key).sort()).toEqual([...live].sort());
    for (const k of live) {
      const draft = { ...base } as Settings;
      const cur = base[k];
      (draft[k] as unknown) =
        typeof cur === "number"
          ? cur + 1
          : typeof cur === "boolean"
            ? !cur
            : typeof cur === "string"
              ? "changed"
              : { changed: "yes" }; // agent_models
      expect(changedFieldLabels(draft, base), `${k} registers as a change`).toHaveLength(1);
      expect(needsRestart(draft, base), `${k} applies live`).toBe(false);
    }
  });

  // The one genuinely structural field: the semaphore channel is sized when
  // the engine is constructed and cannot be resized under in-flight runs.
  it("is true only for the concurrency limit", () => {
    expect(needsRestart({ ...base, max_concurrent_runs: 4 }, base)).toBe(true);
  });

  it("is true when a mixed change includes the restart-bound field", () => {
    const draft = { ...base, max_concurrent_runs: 4, editor_command: "zed {file}" };
    expect(needsRestart(draft, base)).toBe(true);
  });
});

// The split behind the post-save note: a MIXED save must NAME what waits for
// a restart instead of stamping "takes effect on restart" over values already
// in force — wrong in the reassuring direction for a lowered spend cap saved
// alongside the concurrency limit.
describe("restartFieldLabels / hasLiveChanges", () => {
  it("names the waiting field and flags the live ones on a mixed save", () => {
    const draft = {
      ...base,
      max_concurrent_runs: 4,
      max_spend_usd_per_session: 5,
    };
    expect(restartFieldLabels(draft, base)).toEqual(["Concurrent runs"]);
    expect(hasLiveChanges(draft, base)).toBe(true);
  });

  it("is empty / false when nothing changed", () => {
    expect(restartFieldLabels(base, base)).toEqual([]);
    expect(hasLiveChanges(base, base)).toBe(false);
  });

  it("a live-only save has no restart labels", () => {
    const draft = { ...base, max_spend_usd_per_session: 5 };
    expect(restartFieldLabels(draft, base)).toEqual([]);
    expect(hasLiveChanges(draft, base)).toBe(true);
  });
});

describe("agent_models (a map-valued field)", () => {
  it("compares by content, so an equal map of a different identity is not a change", () => {
    const saved: Settings = { ...base, agent_models: { "claude-code": "sonnet" } };
    const draft: Settings = { ...saved, agent_models: { "claude-code": "sonnet" } };
    expect(changedFieldLabels(draft, saved)).toEqual([]);
    expect(hasLiveChanges(draft, saved)).toBe(false);
  });

  it("reports a changed pin as a LIVE change named Models", () => {
    const saved: Settings = { ...base, agent_models: {} };
    const draft: Settings = { ...base, agent_models: { codex: "gpt-5-codex" } };
    expect(changedFieldLabels(draft, saved)).toEqual(["Models"]);
    expect(hasLiveChanges(draft, saved)).toBe(true);
    expect(needsRestart(draft, saved)).toBe(false);
  });
});
