import { useCallback, useEffect, useState } from "react";
import { tabKeyNav } from "../tabKeyNav";
import {
  Activity,
  Bot,
  Info,
  Monitor,
  Moon,
  Palette,
  SlidersHorizontal,
  Sun,
  Wallet,
  Wrench,
  X,
  type LucideIcon,
} from "lucide-react";
import { useModal } from "../useModal";
import { UI_SCALES, type UiScale } from "../uiScale";
import { MAX_LOG_LINES, MIN_LOG_LINES, parseLogLimit } from "../activityLog";
import { ConfirmDialog } from "./ConfirmDialog";
import { Select } from "./Select";
import appIcon from "../assets/icon.png";
import {
  DetectAgents,
  GetSettings,
  OpenLogFile,
  RevealConfigDir,
  SaveSettings,
} from "../api";
import type { AgentDetection } from "../types";
import { fileManagerName, MOD, UA } from "../platform";
import { experimentalPlatform, isExperimentalAgent } from "../experimental";
import {
  changedFieldLabels,
  fieldFormLabel,
  hasLiveChanges,
  restartFieldLabels,
} from "../settingsFields";
import type { Settings } from "../types";

export type Mode = "system" | "light" | "dark";
export const THEMES = ["slate", "ocean", "forest", "plum"] as const;
export type Theme = (typeof THEMES)[number];

// Swatch dots use each theme's dark-mode accent; recognizable in both modes.
const THEME_ACCENT: Record<Theme, string> = {
  slate: "#e2a33c",
  ocean: "#5aa7f0",
  forest: "#58c08a",
  plum: "#b48ceb",
};

const MODES: { value: Mode; label: string; Icon: LucideIcon }[] = [
  { value: "system", label: "System", Icon: Monitor },
  { value: "light", label: "Light", Icon: Sun },
  { value: "dark", label: "Dark", Icon: Moon },
];

// One tab per concern, small enough to take in without scrolling: what the
// app looks like; what it tells you while it works; how a run is bounded; the
// two spend ceilings; which agents run and how they are found; the editor and
// the on-disk diagnostics. Appearance and the two live Activity prefs apply
// at once; every other tab edits ~/.clew/config.json behind ONE shared draft,
// so Save on any of them saves all of them (and the discard prompt names the
// fields wherever they were changed).
const TABS: { id: string; label: string; Icon: LucideIcon }[] = [
  { id: "appearance", label: "Appearance", Icon: Palette },
  { id: "activity", label: "Activity", Icon: Activity },
  { id: "runs", label: "Runs", Icon: SlidersHorizontal },
  { id: "spend", label: "Spend", Icon: Wallet },
  { id: "agents", label: "Agents", Icon: Bot },
  { id: "tools", label: "Tools", Icon: Wrench },
  { id: "about", label: "About", Icon: Info },
];

// Activity, Runs, Spend, Agents and Tools all edit ~/.clew/config.json, and one field differs in a way
// the user has to be told about — the concurrency limit is captured by the
// engine's semaphore at startup while everything else applies live — so the
// same Save button produces two different truths. Which fields are which, and
// what each is CALLED, live in settingsFields.ts: the naming is shared with
// the discard prompt, and the restart rule drives a user-facing claim that is
// wrong in the reassuring direction if it drifts.
//
// This dialog loads and saves its own data (like CodeViewer and
// FileMentionsDialog): the values live in config.json, not in app.tsx's state,
// and nothing else in the shell needs them.
//
// Only the view concerns stay here — the hint prose and the input bounds.
interface NumField {
  key:
    | "max_concurrent_runs"
    | "max_run_minutes"
    | "max_runs_per_module"
    | "max_turns_per_run"
    | "max_spend_usd_per_session"
    | "max_spend_usd_per_month";
  hint: (s: Settings) => string;
  min: number;
  max?: (s: Settings) => number;
  /** Input granularity; omitted means whole numbers. */
  step?: string;
  /** Which tab the field renders on: the Runs tab's Limits, or the Spend tab. */
  group: "limits" | "spend";
}

const NUM_FIELDS: NumField[] = [
  {
    group: "limits",
    key: "max_concurrent_runs",
    hint: (s) =>
      `How many agent processes may run at once. Each is billed separately, so this is also a spend ceiling; ${s.max_concurrency} is the engine's maximum.`,
    min: 1,
    max: (s) => s.max_concurrency,
  },
  {
    group: "limits",
    key: "max_run_minutes",
    hint: () =>
      // Naming the consequence, not just the switch: 0 removes the only
      // AUTOMATIC bound on a run, so a wedged agent holds its concurrency slot
      // until someone notices and clicks Cancel. The activity panel's live
      // elapsed timer is what makes that noticeable.
      "Wall clock of agent time for one run or question — not counted while queued or parked. 0 disables it; a stuck run then holds its slot until you cancel it.",
    min: 0,
  },
  {
    group: "limits",
    key: "max_runs_per_module",
    hint: () =>
      "Older runs are pruned on save, per report identity — each deep-dive topic keeps its own. 0 keeps everything.",
    min: 0,
  },
  {
    group: "limits",
    key: "max_turns_per_run",
    hint: (s) =>
      `Agent turns one run or question may use before it pauses to ask. A run that hits it parks; Resume continues the same session with a fresh budget. Raise it so large runs finish with fewer pauses. 0 restores the default; max ${s.max_turn_limit}.`,
    // 0 is a legal entry: SaveSettings normalizes it to the engine default
    // before clamping, and the form then shows that default.
    min: 0,
    max: (s) => s.max_turn_limit,
  },
  {
    group: "spend",
    key: "max_spend_usd_per_session",
    hint: () =>
      "Refuses a new run or question once this process has spent past it. Every billed attempt counts, retries and failures included. The total starts from zero at each launch, and the activity panel's Reset clears it; the monthly cap below is the one that carries over. 0 disables it. Only an agent that reports cost can be bounded, and the figure is the CLI's API-rate equivalent — on subscription auth this bounds consumption, not billing.",
    min: 0,
    step: "0.5",
  },
  {
    group: "spend",
    key: "max_spend_usd_per_month",
    hint: () =>
      // The distinction from the session cap is the whole point of this field,
      // so the hint states it: a relaunch (or crash) does not reset it, and
      // neither does the activity panel's Reset.
      "Refuses a new run or question once this calendar month's spend has passed it. The month total comes from the persistent ledger, so it survives quitting, crashing and the session Reset. 0 disables it. Same API-rate-equivalent figures as the session cap.",
    min: 0,
    step: "0.5",
  },
];

export function SettingsDialog({
  initialTab,
  mode,
  theme,
  version,
  readable,
  onMode,
  onTheme,
  onReadable,
  uiScale,
  onUiScale,
  showCost,
  onShowCost,
  logLimit,
  onLogLimit,
  registerCloseGuard,
  onSaved,
  onClose,
}: {
  // The tab to open on; the header brand opens "about".
  initialTab?: string;
  mode: Mode;
  theme: Theme;
  version: string;
  // A global preference; it belongs here with the other appearance choices.
  // The report actions menu keeps a shortcut to it — which, alone, would read
  // as a per-report setting.
  readable: boolean;
  onMode: (m: Mode) => void;
  onTheme: (t: Theme) => void;
  onReadable: (v: boolean) => void;
  // The UI scale (uiScale.ts) — a global preference like mode and theme.
  uiScale: UiScale;
  onUiScale: (s: UiScale) => void;
  // Dollar figures on/off (pref clew.showcost) — a display choice: the
  // caps and the ledger are unaffected, only the passive readouts hide.
  showCost: boolean;
  onShowCost: (v: boolean) => void;
  // Activity log lines kept (pref clew.loglines, clamped by parseLogLimit).
  logLimit: number;
  onLogLimit: (n: number) => void;
  // The shell's shortcuts (⌘, ⌘K ⌘/) replace the overlay slot directly, which
  // would drop a dirty draft or unmount a mid-save dialog without the discard
  // prompt every other route gets. While mounted, this dialog registers a
  // guard: it returns true when closing is fine, else shows the prompt (or
  // refuses while busy) and returns false so the shortcut stands down.
  registerCloseGuard?: (guard: (() => boolean) | null) => void;
  // What SaveSettings STORED, for a shell that mirrors part of it (the agent
  // roster behind the card menu's "Generate with…").
  onSaved?: (s: Settings) => void;
  onClose: () => void;
}) {
  // An unknown tab id falls back to the first — the union carries a string.
  const [tab, setTab] = useState(
    initialTab && TABS.some((t) => t.id === initialTab) ? initialTab : TABS[0].id,
  );
  // The dialog is not keyed, so a request to open a tab while it is already
  // open (the header's brand → About) arrives as a prop change, not a mount.
  useEffect(() => {
    if (initialTab && TABS.some((t) => t.id === initialTab)) setTab((cur) => initialTab as typeof cur);
  }, [initialTab]);
  // The activity-log field's text while it is being edited: committing every
  // keystroke would clamp "1" to 50 under the cursor. Re-seeded on blur.
  const [logText, setLogText] = useState(String(logLimit));
  // The field follows the committed value (which only changes on commit now),
  // so a clamped entry ("30" → 50) reads back as what was stored.
  useEffect(() => setLogText(String(logLimit)), [logLimit]);
  const commitLogLimit = () => {
    const n = Number(logText);
    if (logText !== "" && Number.isFinite(n)) {
      onLogLimit(n);
      // Read back the CLAMPED value here too: when the stored limit does not
      // change (typing 10 with 50 stored), the [logLimit] effect never fires.
      setLogText(String(parseLogLimit(logText)));
    } else setLogText(String(logLimit));
  };

  // `saved` is what the backend last confirmed on disk; `draft` is what the form
  // shows. Keeping both is what makes "unsaved changes" and the post-save
  // clamp-reveal possible — SaveSettings returns the stored values, which can
  // differ from what was submitted.
  const [saved, setSaved] = useState<Settings | null>(null);
  const [draft, setDraft] = useState<Settings | null>(null);
  // Raw text overrides for the number inputs, keyed by field, present only
  // while a field is being edited. Coercing to a number on every keystroke
  // would snap a just-cleared field to its minimum mid-edit ("2" cleared to
  // type "4" becomes "14" — and on Run timeout the snap target is 0, which
  // MEANS "timeout off"). The draft keeps the last valid number; blur drops
  // the override so the input re-shows it.
  const [numText, setNumText] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  // null = nothing saved yet this session; otherwise which of the saved
  // fields wait for a restart (named, so a MIXED save doesn't stamp "takes
  // effect on restart" over values already in force) and whether any applied
  // live.
  const [savedNote, setSavedNote] = useState<null | {
    restartLabels: string[];
    live: boolean;
  }>(null);
  const [confirming, setConfirming] = useState(false);
  // What auto-detection found for each agent (Agents tab). Re-probed after a
  // save, since claude_path changes what resolves. null = not yet answered.
  const [detected, setDetected] = useState<AgentDetection[] | null>(null);
  const probe = useCallback(() => {
    DetectAgents()
      .then(setDetected)
      .catch(() => setDetected([]));
  }, []);

  useEffect(() => {
    let live = true;
    GetSettings()
      .then((s) => {
        if (!live) return;
        setSaved(s);
        setDraft(s);
        setNumText({});
      })
      .catch((e) => live && setErr(String(e)));
    probe();
    return () => {
      live = false;
    };
  }, [probe]);

  // One line per agent: path + version, or the note saying why there is none.
  const detectedLine = (id: string) => {
    if (detected === null) return <span className="muted">Detecting…</span>;
    const d = detected.find((x) => x.id === id);
    if (!d) return null;
    const tag = isExperimentalAgent(id) ? "experimental adapter" : "";
    if (!d.path)
      return (
        <span className="muted">
          Not found — {d.note}
          {tag && ` · ${tag}`}
        </span>
      );
    // Two lines, not one: the path is long and the version is what a reader
    // scans for, so each gets its own line instead of sharing a truncated one.
    const meta = [d.version, d.note, tag].filter(Boolean).join(" · ");
    return (
      <div className="set-kv-detail">
        <div className="mono set-kv-mono" title={d.path}>
          {d.path}
        </div>
        {meta && <div className="muted">{meta}</div>}
      </div>
    );
  };

  const dirty =
    !!draft && !!saved && JSON.stringify(draft) !== JSON.stringify(saved);

  const setField = (patch: Partial<Settings>) => {
    setSavedNote(null);
    setErr("");
    setDraft((d) => (d ? { ...d, ...patch } : d));
  };

  const save = () => {
    if (!draft || busy) return;
    // Decide the note BEFORE saving: afterwards draft and saved are equal, so
    // there is nothing left to compare.
    const restartLabels = restartFieldLabels(draft, saved);
    const live = hasLiveChanges(draft, saved);
    setBusy(true);
    setErr("");
    SaveSettings(draft)
      .then((stored) => {
        // Show what was STORED, not what was submitted: the backend clamps, and
        // a form that kept displaying the rejected number would disagree with
        // the file it just wrote.
        setSaved(stored);
        setDraft(stored);
        setNumText({});
        setSavedNote({ restartLabels, live });
        onSaved?.(stored);
        probe(); // claude_path / codex_path may have changed what resolves
      })
      .catch((e) => setErr(String(e)))
      .finally(() => setBusy(false));
  };

  // Save/Revert + the error and post-save notice, shared by every panel that
  // edits config.json. A plain function rather than a nested component: a component
  // declared inside the render would be a new type on every pass, remounting
  // these controls and dropping focus mid-edit.
  const renderActions = () => (
    <>
      {err && <p className="error small-text">{err}</p>}
      {savedNote && savedNote.restartLabels.length > 0 && (
        <p className="set-note small-text">
          Saved to <code>~/.clew/config.json</code>.{" "}
          {savedNote.restartLabels.join(", ")} takes effect when Ariadne
          restarts — until then new runs are still admitted at the limit the
          engine started with
          {savedNote.live ? "; everything else is in effect now." : "."}
        </p>
      )}
      {savedNote && savedNote.restartLabels.length === 0 && (
        <p className="set-note small-text">
          Saved to <code>~/.clew/config.json</code> and in effect now.
        </p>
      )}
      {dirty && (
        <p className="muted small-text set-save-note">
          Save stores every changed field, whichever tab it was edited on.
        </p>
      )}
      <div className="set-actions">
        <button className="primary" disabled={!dirty || busy} onClick={save}>
          {busy ? "Saving…" : "Save"}
        </button>
        <button
          disabled={!dirty || busy}
          onClick={() => {
            setDraft(saved);
            setNumText({});
            setErr("");
            setSavedNote(null);
          }}
        >
          Revert
        </button>
      </div>
    </>
  );

  // The numeric config fields of one group as labelled rows — the Runs tab's
  // Limits and the Spend tab's caps share the markup and the edit rules.
  const renderNumFields = (group: NumField["group"]) =>
    draft &&
    NUM_FIELDS.filter((f) => f.group === group).map((f) => (
                            <div className="set-kv small-text" key={f.key}>
                              <label className="set-label" htmlFor={`num-${f.key}`}>
                                {fieldFormLabel(f.key)}
                              </label>
                              <div className="set-kv-detail">
                                <input
                                  id={`num-${f.key}`}
                                  className="set-num"
                                  type="number"
                                  min={f.min}
                                  max={f.max ? f.max(draft) : undefined}
                                  step={f.step}
                                  value={numText[f.key] ?? String(draft[f.key])}
                                  onChange={(e) => {
                                    const raw = e.currentTarget.value;
                                    setNumText((t) => ({ ...t, [f.key]: raw }));
                                    const n = Number(raw);
                                    if (raw !== "" && Number.isFinite(n)) {
                                      setField({ [f.key]: n } as Partial<Settings>);
                                    }
                                  }}
                                  onBlur={() =>
                                    setNumText((t) => {
                                      const c = { ...t };
                                      delete c[f.key];
                                      return c;
                                    })
                                  }
                                />
                                <div className="muted">{f.hint(draft)}</div>
                              </div>
                            </div>
                          ));

  // The ONE way out of this dialog. The ✕, the backdrop and Escape all go
  // through it, so no route can drop edits that the other routes protect —
  // which is the whole failure mode of guarding only the obvious button.
  const requestClose = useCallback(() => {
    // Closing during an in-flight save is ambiguous — the draft is mid-flight
    // to disk — and letting the discard prompt open here means the save can
    // land underneath it, leaving a prompt about changes that no longer exist.
    if (busy) return;
    if (dirty) {
      setConfirming(true);
      return;
    }
    onClose();
  }, [busy, dirty, onClose]);
  useEffect(() => {
    registerCloseGuard?.(() => {
      if (busy) return false;
      if (dirty) {
        setConfirming(true);
        return false;
      }
      return true;
    });
    return () => registerCloseGuard?.(null);
  }, [busy, dirty, registerCloseGuard]);
  // While the discard prompt is up this dialog's Escape stands down
  // (`escape: !confirming`): both dialogs would otherwise listen on document,
  // and this one mounted first, so Escape would close Settings out from under
  // the prompt asking whether to discard. ConfirmDialog's own handler cancels
  // it instead.
  const { ref: dialogRef, backdrop } = useModal({
    onClose: requestClose,
    escape: !confirming,
  });

  // Name what would be lost. "You have unsaved changes" makes the user open the
  // dialog again to find out what they were; listing the fields lets them decide
  // from the prompt itself. The names come from the same table the form labels
  // do, so the prompt cannot call a field something the form doesn't.
  const changed = changedFieldLabels(draft, saved);

  return (
    <>
    <div className="overlay" {...backdrop}>
      <div
        className="dialog settings-dialog"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label="Settings"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="dialog-head">
          <h2>Settings</h2>
          <button
            className="icon-btn"
            title="Close (Esc)"
            aria-label="Close settings"
            onClick={requestClose}
          >
            <X size={16} />
          </button>
        </div>

        <div className="settings-layout">
          <nav className="settings-tabs" role="tablist" aria-orientation="vertical" onKeyDown={tabKeyNav}>
            {TABS.map((t) => (
              <button
                key={t.id}
                id={`settings-tab-${t.id}`}
                role="tab"
                aria-selected={tab === t.id}
                aria-controls="settings-panel"
                className={`settings-tab ${tab === t.id ? "active" : ""}`}
                onClick={() => setTab(t.id)}
              >
                <t.Icon size={14} />
                {t.label}
              </button>
            ))}
          </nav>

          <div
            className="settings-panel"
            id="settings-panel"
            role="tabpanel"
            aria-labelledby={`settings-tab-${tab}`}
          >
            {tab === "appearance" && (
              <>
                <div className="settings-group">
                  <h3 className="dialog-heading">Mode</h3>
                  <div className="seg">
                    {MODES.map((m) => (
                      <button
                        key={m.value}
                        className={`seg-btn ${mode === m.value ? "active" : ""}`}
                        aria-pressed={mode === m.value}
                        onClick={() => onMode(m.value)}
                      >
                        <m.Icon size={13} />
                        {m.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="settings-group">
                  <h3 className="dialog-heading">Theme</h3>
                  <div className="swatches">
                    {THEMES.map((t) => (
                      <button
                        key={t}
                        className={`swatch ${theme === t ? "active" : ""}`}
                        aria-pressed={theme === t}
                        onClick={() => onTheme(t)}
                      >
                        <span
                          className="swatch-dot"
                          style={{ background: THEME_ACCENT[t] }}
                        />
                        {t}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="settings-group">
                  <h3 className="dialog-heading">Report width</h3>
                  <div className="seg">
                    {[
                      { v: true, label: "Readable" },
                      { v: false, label: "Full width" },
                    ].map((o) => (
                      <button
                        key={o.label}
                        className={`seg-btn ${readable === o.v ? "active" : ""}`}
                        aria-pressed={readable === o.v}
                        onClick={() => onReadable(o.v)}
                      >
                        {o.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="settings-group">
                  <h3 className="dialog-heading">UI scale</h3>
                  <div className="seg">
                    {UI_SCALES.map((s) => (
                      <button
                        key={s}
                        className={`seg-btn ${uiScale === s ? "active" : ""}`}
                        aria-pressed={uiScale === s}
                        onClick={() => onUiScale(s)}
                      >
                        {s}%
                      </button>
                    ))}
                  </div>
                  <p className="set-hint muted small-text">
                    Scales the whole interface. Also <kbd>{MOD}+</kbd> and{" "}
                    <kbd>{MOD}-</kbd>; <kbd>{MOD}0</kbd> resets.
                  </p>
                </div>

                <p className="muted small-text">
                  Preferences apply immediately and persist on this machine.
                </p>
              </>
            )}

            {tab === "activity" && (
              <>
                {/* What the app tells you while it works: the two live prefs
                    first (they apply at once, like Appearance), then the one
                    saved field. */}
                <div className="settings-group">
                  <h3 className="dialog-heading">Costs</h3>
                  <label className="set-toggle small-text">
                    <input
                      className="set-check-box"
                      type="checkbox"
                      checked={showCost}
                      onChange={(e) => onShowCost(e.currentTarget.checked)}
                    />
                    Show dollar figures
                  </label>
                  <p className="set-hint muted small-text">
                    The agent CLI&rsquo;s API-rate equivalents, shown on reports,
                    the project home, the activity bar and the run history. On a
                    subscription plan nothing is billed per run, so you may
                    prefer to hide them. Tokens stay visible, the spend caps
                    stay in force, and Usage &amp; spend still shows everything.
                  </p>
                </div>

                <div className="settings-group">
                  <h3 className="dialog-heading">Activity log</h3>
                  <label className="set-toggle small-text" htmlFor="log-lines">
                    <input
                      id="log-lines"
                      className="set-num"
                      type="number"
                      min={MIN_LOG_LINES}
                      max={MAX_LOG_LINES}
                      step={50}
                      value={logText}
                      // Committed on blur/Enter, NOT per keystroke: the commit
                      // clamps and trims the LIVE log at once (setLogLimitPref),
                      // so typing "300" committed "3" → clamped to 50 → the log
                      // cut to 50 lines before the user finished typing, and the
                      // write then persisted the cut.
                      onChange={(e) => setLogText(e.currentTarget.value)}
                      onBlur={commitLogLimit}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          e.preventDefault();
                          commitLogLimit();
                        }
                      }}
                    />
                    lines kept
                  </label>
                  <p className="set-hint muted small-text">
                    How much of the activity panel is kept, in this session and
                    across relaunches ({MIN_LOG_LINES}–
                    {MAX_LOG_LINES.toLocaleString()}). Older lines fall off the
                    top; the saved copy is also capped at 2 MB, so a very long
                    log keeps fewer lines across a relaunch than on screen. The
                    run history keeps every run that ended regardless.
                  </p>
                </div>

                <p className="muted small-text">
                  Costs and the activity log apply immediately and persist on this
                  machine; notifications are a saved setting, below.
                </p>
                {!draft && !err && (
                  <p className="muted small-text">Loading settings…</p>
                )}
                {draft && (
                  <>
                    <div className="settings-section">
                      <h3 className="dialog-heading">Notifications</h3>
                      <div className="settings-group">
                        <div className="set-kv small-text">
                          <label className="set-label" htmlFor="notify-bg">
                            {fieldFormLabel("notify_in_background")}
                          </label>
                          <div className="set-kv-detail">
                            <input
                              id="notify-bg"
                              className="set-check-box"
                              type="checkbox"
                              checked={draft.notify_in_background}
                              onChange={(e) =>
                                setField({ notify_in_background: e.currentTarget.checked })
                              }
                            />
                            <div className="muted">
                          A system notification when a run finishes, fails or parks
                          while this window isn&rsquo;t focused. Clicking it brings
                          Ariadne forward. macOS asks for permission the first time.
                            </div>
                          </div>
                        </div>
                      </div>
                    </div>


                    {renderActions()}
                  </>
                )}
                {!draft && err && <p className="error small-text">{err}</p>}
              </>
            )}

            {tab === "runs" && (
              <>
                {!draft && !err && (
                  <p className="muted small-text">Loading settings…</p>
                )}
                {draft && (
                  <>
                    {/* Every field is a labelled row (.set-kv): the control in
                        the detail column, its explanation beneath it. */}
                    <div className="settings-section">
                      <h3 className="dialog-heading">Limits</h3>
                      <div className="settings-group">{renderNumFields("limits")}</div>
                    </div>

                    {renderActions()}
                  </>
                )}
                {!draft && err && <p className="error small-text">{err}</p>}
              </>
            )}

            {tab === "spend" && (
              <>
                {!draft && !err && (
                  <p className="muted small-text">Loading settings…</p>
                )}
                {draft && (
                  <>
                    {/* The two ceilings side by side: their difference (one
                        dies with the process, one reads the ledger) is easiest
                        to see next to each other. */}
                    <div className="settings-section">
                      <h3 className="dialog-heading">Spend caps</h3>
                      <div className="settings-group">{renderNumFields("spend")}</div>
                      <p className="set-hint muted small-text">
                        What has been spent — this session, this month and
                        all-time — is in <strong>Usage &amp; spend</strong>{" "}
                        (<kbd>{MOD}K</kbd>).
                      </p>
                    </div>

                    {renderActions()}
                  </>
                )}
                {!draft && err && <p className="error small-text">{err}</p>}
              </>
            )}

            {tab === "agents" && (
              <>
                {!draft && !err && (
                  <p className="muted small-text">Loading settings…</p>
                )}
                {draft && (
                  <>
                    {/* Which agent runs, where its binary is, which model it
                        is asked for, and what detection actually found. */}
                    <div className="settings-section">
                      <h3 className="dialog-heading">Default agent</h3>
                      <div className="set-kv small-text">
                        <span className="set-label" id="lbl-default-agent">
                          {fieldFormLabel("default_agent")}
                        </span>
                        <div className="set-kv-detail">
                          <Select
                            value={draft.default_agent}
                            ariaLabelledBy="lbl-default-agent"
                            disabled={draft.agents.length < 2}
                            options={draft.agents.map((id) => ({ value: id }))}
                            onChange={(v) => setField({ default_agent: v })}
                          />
                          <div className="muted">
                            The agent runs and questions go to, unless a module card&rsquo;s menu sends one run to another agent.
                            {draft.agents.length < 2
                              ? " This build registers only one."
                              : " Codex support is experimental — the adapter is tested but has been exercised far less than Claude Code. It differs in two ways that matter here: it has no turn limit (a run is bounded by the timeout instead of parking), and it reports tokens but no dollars, so the spend caps cannot bound it."}
                          </div>
                        </div>
                      </div>
                    </div>

                    <div className="settings-section">
                      <h3 className="dialog-heading">CLI paths</h3>
                      <div className="set-kv small-text">
                        <label className="set-label" htmlFor="path-claude">
                          {fieldFormLabel("claude_path")}
                        </label>
                        <div className="set-kv-detail">
                          <input
                            id="path-claude"
                            type="text"
                            spellCheck={false}
                            placeholder="auto-detect on PATH and the usual install locations"
                            value={draft.claude_path}
                            onChange={(e) =>
                              setField({ claude_path: e.currentTarget.value })
                            }
                          />
                          <div className="muted">
                            Full path to the <code>claude</code> binary. Only needed
                            when it can’t be found automatically — a GUI launch
                            (Finder, a desktop launcher) inherits a minimal{" "}
                            <code>PATH</code>, so a non-standard install can be
                            invisible. Leave empty to auto-detect.
                          </div>
                        </div>
                      </div>
                      <div className="set-kv small-text">
                        <label className="set-label" htmlFor="path-codex">
                          {fieldFormLabel("codex_path")}
                        </label>
                        <div className="set-kv-detail">
                          <input
                            id="path-codex"
                            type="text"
                            spellCheck={false}
                            placeholder="auto-detect on PATH and the usual install locations"
                            value={draft.codex_path}
                            onChange={(e) =>
                              setField({ codex_path: e.currentTarget.value })
                            }
                          />
                          <div className="muted">
                            Full path to the <code>codex</code> binary, for the same
                            reason. Leave empty to auto-detect.
                          </div>
                        </div>
                      </div>
                    </div>

                    <div className="settings-section">
                      <h3 className="dialog-heading">Models</h3>
                      {/* Same labelled rows as Detected and Diagnostics: the
                          agent in the label column, its model field beside it. */}
                      {draft.agents.map((id) => (
                        <div className="set-kv small-text" key={id}>
                          <label className="set-label" htmlFor={`model-${id}`}>
                            {id}
                          </label>
                          <div className="set-kv-detail">
                            <input
                              id={`model-${id}`}
                              type="text"
                              spellCheck={false}
                              placeholder="CLI default"
                              value={draft.agent_models[id] ?? ""}
                              onChange={(e) =>
                                setField({
                                  agent_models: {
                                    ...draft.agent_models,
                                    [id]: e.currentTarget.value,
                                  },
                                })
                              }
                            />
                          </div>
                        </div>
                      ))}
                      <p className="set-hint muted small-text">
                        The model each agent is asked to run — passed as{" "}
                        <code>--model</code> to <code>claude</code> and{" "}
                        <code>-m</code> to <code>codex</code>, so a cheaper model
                        can cover routine regenerations. Leave empty for the
                        CLI&rsquo;s own default. Applies to the next run or
                        question; a run already going keeps its model. The model
                        that actually ran is recorded on every report.
                      </p>
                    </div>


                    {/* What detection actually found — the answer to "why does
                        it say claude is missing" that the path fields above
                        cannot give on their own. Same resolvers a run uses. */}
                    <div className="settings-section">
                      <h3 className="dialog-heading">Detected</h3>
                      {(draft.agents.length ? draft.agents : ["claude-code"]).map((id) => (
                        <div className="set-kv small-text" key={id}>
                          <span className="set-label">{id}</span>
                          {detectedLine(id)}
                        </div>
                      ))}
                      <p className="set-hint muted small-text">
                        Resolved the way a run resolves it: the pin above if
                        usable, else PATH, the login shell&rsquo;s PATH, and the
                        usual install locations. Re-checked after every save.
                      </p>
                    </div>


                    {renderActions()}
                  </>
                )}
                {!draft && err && <p className="error small-text">{err}</p>}
              </>
            )}

            {tab === "tools" && (
              <>
                {!draft && !err && (
                  <p className="muted small-text">Loading settings…</p>
                )}
                {draft && (
                  <>
                    <div className="settings-section">
                      <h3 className="dialog-heading">Editor</h3>
                      <div className="set-kv small-text">
                        <label className="set-label" htmlFor="path-editor">
                          {fieldFormLabel("editor_command")}
                        </label>
                        <div className="set-kv-detail">
                          <input
                            id="path-editor"
                            type="text"
                            spellCheck={false}
                            placeholder="auto-detect (VS Code, else the OS text handler)"
                            value={draft.editor_command}
                            onChange={(e) =>
                              setField({ editor_command: e.currentTarget.value })
                            }
                          />
                          <div className="muted">
                            What “Open in editor” runs. Use <code>{"{file}"}</code>{" "}
                            and <code>{"{line}"}</code> — e.g.{" "}
                            <code>zed {"{file}"}:{"{line}"}</code>,{" "}
                            <code>code --goto {"{file}"}:{"{line}"}</code>, or{" "}
                            <code>idea --line {"{line}"} {"{file}"}</code>. Quote a
                            path containing spaces. Leave empty to auto-detect. It
                            is run directly, never through a shell.
                          </div>
                        </div>
                      </div>
                    </div>

                    <div className="settings-section">
                      <h3 className="dialog-heading">Diagnostics</h3>
                      {/* Same labelled rows as Detected: what it is, where it
                          lives, what it holds — and the one action for it. */}
                      <div className="set-kv small-text">
                        <span className="set-label">Data folder</span>
                        <div className="set-kv-detail">
                          <div className="mono set-kv-mono">~/.clew</div>
                          <div className="muted">
                            Reports, config, parked runs, the spend ledger
                            (<code>spend.jsonl</code>, behind Usage &amp; spend)
                            and the run history (<code>runs.jsonl</code>, behind
                            Run history).
                          </div>
                          <div className="set-kv-action">
                            <button
                              className="small"
                              onClick={() =>
                                RevealConfigDir().catch((e) => setErr(String(e)))
                              }
                            >
                              Reveal in {fileManagerName(UA)}
                            </button>
                          </div>
                        </div>
                      </div>
                      <div className="set-kv small-text">
                        <span className="set-label">Log</span>
                        <div className="set-kv-detail">
                          <div className="mono set-kv-mono">~/.clew/clew.log</div>
                          <div className="muted">
                            Where silent degradations (a skipped module, a
                            fallback taken) and startup failures are written.
                            Rotates to <code>clew.log.1</code> at 5 MiB.
                          </div>
                          <div className="set-kv-action">
                            <button
                              className="small"
                              onClick={() =>
                                OpenLogFile().catch((e) => setErr(String(e)))
                              }
                            >
                              Open log
                            </button>
                          </div>
                        </div>
                      </div>
                    </div>


                    {renderActions()}
                  </>
                )}
                {!draft && err && <p className="error small-text">{err}</p>}
              </>
            )}

            {tab === "about" && (
              <div className="about-panel">
                <div className="about-head">
                  {/* Decorative (alt="") — "Ariadne" beside it is the name. */}
                  <img src={appIcon} alt="" className="about-icon" />
                  <div>
                    <div className="about-brand">Ariadne</div>
                    <div className="about-version">Version {version}</div>
                  </div>
                </div>
                <p className="about-tagline">
                  Find your way through an unfamiliar codebase — and stay
                  current after.
                </p>
                <p className="muted small-text">
                  A desktop app that runs an installed CLI coding agent to
                  generate commit-stamped reports about a repository.
                </p>
                {/* What this build calls experimental (experimental.ts): the
                    platform, when it is not macOS, and the Codex adapter. Said
                    here because About is where a reader looks for "how
                    finished is this". */}
                <p className="muted small-text about-experimental">
                  {(() => {
                    const plat = experimentalPlatform(UA);
                    return plat
                      ? `${plat} support is experimental — macOS is the primary platform${plat === "Windows" ? "; no Windows build has been run yet" : ""}. `
                      : "";
                  })()}
                  Codex support is experimental; Claude Code is the reference agent.
                </p>
                {err && <p className="error small-text">{err}</p>}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>

    {/* Rendered as a SIBLING of the settings overlay, not inside it: both use
        .overlay at the same z-index, so DOM order is what puts this on top, and
        a nested overlay's backdrop click would bubble into the settings
        backdrop and close the very dialog this is protecting. */}
    {confirming && (
      <ConfirmDialog
        title="Discard unsaved changes?"
        message={`${changed.join(", ")} ${
          changed.length === 1 ? "has" : "have"
        } been changed but not saved. Closing now discards ${
          changed.length === 1 ? "it" : "them"
        }.`}
        confirmLabel="Discard"
        onConfirm={() => {
          setConfirming(false);
          onClose();
        }}
        onCancel={() => setConfirming(false)}
      />
    )}
    </>
  );
}
