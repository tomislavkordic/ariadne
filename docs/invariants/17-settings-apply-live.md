# Everything in Settings applies live — except the concurrency limit

**Rule.** Every config field in Settings — the Runs limits, the Spend caps, the Agents and Tools paths and pins, the Activity tab's notification switch — is read at its point of use and re-applied on save; only `max_concurrent_runs` waits for a restart. `settingsFields.ts`'s `restart` flags are the roster of which is which, and every user-facing claim about "in effect now" vs "takes effect when Ariadne restarts" reads that flag. `SaveSettings` merges into a local copy committed to `a.cfg` only after the disk write succeeds, returns what was STORED, and validates tool paths at save time. The editor template is tokenised BEFORE substitution and exec'd directly, never through a shell.

**Code.** `app_settings.go` (`GetSettings`, `SaveSettings`, `resolveDefaultAgent`, `Settings.Agents`/`MaxConcurrency`), `app.go` (`saveMu`, `startup`), `internal/run/engine.go` (`SetSpendCap`, `SetTurnLimit`, `SetRunTimeout`, `SetDefaultAgent`, `ResetSpend`, `checkSpend`, `SpendCap`), `internal/report/store.go` (`SetRetention`), `internal/agent` (`SetClaudePath`), `app_projects.go` (`OpenPath`, `editorArgv`, `tokenizeCommand`), `frontend/src/settingsFields.ts`, `components/SettingsDialog.tsx`.

**Pinned by.** `TestSaveSettingsValidatesAgentModels`, `TestSaveSettingsAppliesLiveToEngine` (the wiring: a save reaches the engine setters — every other settings test builds `App` without an engine), `TestEngineRetryRespectsSpendCap`, `TestEngineSpendCapOvershootBoundedAtConcurrency`, `TestEngineSpendCapAndTotalAreLive`, `TestEngineSpendCapStopsAnAdmittedBatch`, `TestSaveSettingsFailedWriteChangesNothing`, `TestSaveSettings`, `TestSaveSettingsValidatesToolPaths`, `TestEditorArgv`, `settingsFields.test.ts`, `TestDetectAgentsCoversEveryRegisteredAgent`, `TestDetectReportsThePinnedBinaryAndItsVersion`, `TestLookPathUserFindsBinariesOffTheInheritedPATH`, `TestResolveDefaultAgentFallsBack`, `TestSaveSettingsConcurrentSavesAgreeWithTheFile`, `TestSaveSettingsClampsRunMinutes`.

## The config fields

`config.json` carries: `default_agent`; `max_concurrent_runs` (clamped to `run.MaxConcurrency`=8 — every slot is a billed subprocess, so a typo must not spawn 200); `max_run_minutes` (run/QA wall-clock over ACTIVE time — a park pauses it, [14](14-turn-ceiling.md); 0 = off); `max_runs_per_module` (retention per report identity — project+module+subject; 0 = unlimited); `max_spend_usd_per_session` (default 0 = off — on subscription auth the dollar figures are rate-card equivalents nobody is billed, so a fresh install should not refuse work over them; set a cap when API billing is what pays); `max_spend_usd_per_month` (default 0 = off; enforced against the ledger's month total, so it survives a relaunch and is not lifted by Reset — see [13](13-honest-usage.md)); `max_turns_per_run` (the GLOBAL turn budget; 0 = default 50, clamped to 500); `notify_in_background` (default true; read per call by `App.Notify`, which the frontend calls for done/failed/parked runs only while `document.hasFocus()` is false — the frontend owns the focus fact, the backend sends via the Wails runtime and honours a platform refusal silently after logging once); `editor_command`; `claude_path` / `codex_path`; and `module_overrides`, which belongs to the sidebar's eye toggle, not this form.

## Why only the concurrency limit is restart-bound

The semaphore channel is sized at engine construction and cannot be resized under in-flight runs — recreating the engine would orphan them and reset the session spend total the cap is enforced against.

Every other limit is read at its point of use and re-applied on save:

- the spend cap (`checkSpend` per call → `Engine.SetSpendCap`, so **0 means "no limit" the moment it is saved**). The cap refuses a run/ask BOTH at enqueue and again at slot acquisition, since a bulk action is admitted in one synchronous loop before any of it has billed; overshoot is then bounded by ONE attempt per run executing when the line is crossed — `checkSpend` runs again before the retry-once and the escalated restart — never by the batch and never a retry on top;
- the month cap (`checkSpend` reads it under the same lock, against `ledger.MonthUSD` re-keyed to the current month → `SetMonthSpendCap`); its refusal names `max_spend_usd_per_month` and deliberately NOT the session reset, which would not help;
- the turn limit (`turnsFor` per run → `SetTurnLimit` — it exists to pace runs at the turn ceiling, so a relaunch-to-raise would cost the in-flight runs it is trying to help);
- the wall-clock ceiling (`withTimeout` per run → `SetRunTimeout`; an in-flight run keeps the deadline it began under);
- the default agent (`currentAgent` per run/ask → `SetDefaultAgent`, unknown ids refused);
- retention (`prune` reads it per save → `Store.SetRetention`, atomic).

`Engine.ResetSpend` (→ `App.ResetSessionSpend`, the activity panel's Reset) clears the running totals — spend and tokens together — for the same reason: requiring a relaunch to lift a spend brake makes the user destroy every in-flight run and the activity log to record a decision about money. The refusal message names both routes (Reset, or raising the cap in Settings) rather than a restart.

Because the cap is mutable, `checkSpend` reads cap and total under ONE `e.mu` acquisition — not via `SpentUSD()`, which would deadlock.

## Three rules that hold the form together

1. **`SaveSettings` merges into a local copy committed to `a.cfg` only after the disk write succeeds.** A wholesale replace drops `ModuleOverrides`, which belongs to the eye toggle, not this form; mutating first would leave a failed save showing values the file doesn't carry.
2. **It returns what was stored**, so a clamped value is visible instead of the form disagreeing with the file.
3. **`SpendStatus.CapUSD` reports `Engine.SpendCap()`, not `a.cfg`** — showing a freshly-saved ceiling that isn't being enforced is the same drift that keeps the spend figure coming from the engine ([13](13-honest-usage.md)).

`Settings` also carries its own bounds (`Agents`, `MaxConcurrency` = `run.MaxConcurrency`) so the form never hardcodes a copy of a backend limit.

## Field names and the restart rule are data

They live in `frontend/src/settingsFields.ts`, not in the dialog: the same field is named by the form control, the "Discard unsaved changes?" prompt and the post-save notice, and hand-written copies drift. `label` is the plain name every surface uses and `unit` is appended by the form only. `restart` lives there too because it decides a user-facing claim that is wrong in the reassuring direction if it drifts — and it is per-field data rather than one blanket sentence precisely because one field is restart-bound while every other is live. Keep a field's `restart` flag in step with whether `SaveSettings` actually applies it.

The post-save note branches on `restartFieldLabels`/`hasLiveChanges` (which read each field's `restart` flag in `SETTINGS_FIELDS`) and says which truth applies to which field — a mixed save NAMES what waits for the restart instead of stamping one message over values already in force.

## Settings → Agents

`editor_command`, `claude_path` and `codex_path` are consulted per use, not captured at construction, so a save takes effect immediately. **A bare editor binary is found on the USER's PATH** — `agent.LookPathUser`: the inherited PATH, then the login shell's and the well-known install directories — both when Settings validates it and when `openInEditor` runs it (which resolves `argv[0]` to an absolute path before `runLaunch`), and the VS Code fallback looks for `code` the same way. A packaged app launched from Finder inherits launchd's minimal PATH, so a plain `exec.LookPath` would refuse a typed `zed {file}` as "not found on PATH" and fall to TextEdit on a machine with VS Code installed, while `wails dev` — launched from a shell — would show neither (`TestLookPathUserFindsBinariesOffTheInheritedPATH`). `OpenPath` re-reads `EditorCommand` on every call; `SaveSettings` calls `agent.SetClaudePath` (which also clears the resolver's detection cache, or a path resolved earlier would keep winning), and an override that is set but not executable is **logged and ignored** in favour of auto-detection — a working app that skips one stale setting beats a dead one that obeys it. Both are validated at SAVE time (`execfind.IsExecutable` for an explicit path, `agent.LookPathUser` for a bare name), because a typo'd path otherwise surfaces much later as a citation click that does nothing or a run claiming the CLI is missing. **`SaveSettings` also refuses an editor template whose FIRST token is a `{file}`/`{line}` placeholder**: `editorArgv` execs argv directly, so `{file} --goto` would run the cited repository file as the program; `editorArgv` applies the same check to a hand-edited `config.json` and falls back to the default editor, logged (`TestSaveSettingsValidatesToolPaths`).

**`max_run_minutes` is clamped to a week** (`maxRunMinutes` = 7 × 24 × 60, applied by `runTimeoutFor` at save AND at startup, since the file is hand-editable): past ~1.5e11 the minutes-to-`Duration` product overflows negative, which `withTimeout` would read as "no ceiling". Test `TestSaveSettingsClampsRunMinutes`.

**The Agents tab shows what detection found.** The path fields say "leave empty to auto-detect", which on its own leaves a run failing with "claude not found" with nothing to check. `App.DetectAgents` → `agent.Detect` resolves every registered agent through the SAME resolvers a run uses (`resolveClaude` with the pin, `resolveCodex`) and probes `--version` under `agentEnv` with a 3s timeout and a capped read; absence is a `Note` naming the likely cause (an unusable `claude_path` pin is called out by path), never an error. The dialog re-probes after every save, since the pin changes what resolves. Tests `TestDetectReportsThePinnedBinaryAndItsVersion`, `TestDetectAgentsCoversEveryRegisteredAgent`.

**The editor template is tokenised BEFORE substitution and exec'd directly, never through a shell** (`editorArgv`/`tokenizeCommand`): the path comes from an agent-authored citation, so expanding first would split a path containing spaces into several arguments, and a shell would turn its metacharacters into syntax.

## Per-agent models are live, and cleared pins go back to the default

`agent_models` maps an agent id to the model it is asked to run (`--model` for claude, `-m` for codex; absent or empty means the CLI's own default). It is live for the same reason the default agent is: the engine reads the pin when it builds each request (`Engine.AgentModel` in `execute`, the restored-resume path and `startAsk`), capturing nothing at construction. `SaveSettings` applies it through `Engine.SetAgentModel` for EVERY registered agent, not only the keys present — an agent whose pin was cleared must return to the CLI default at once, and iterating the saved keys alone would leave the old pin in the engine. `validateSettings` refuses a key for an unregistered agent (storing it would look accepted and never apply) and any value `agent.ValidModel` rejects, since the value lands on argv ([02](02-read-only-agents.md)); `normalizeAgentModels` trims and drops blanks so the file holds only real overrides. The Agents tab renders one field per registered agent under **Models**; in `settingsFields.ts` the field is `agent_models` (label "Models", live), and because it is a map the change detection compares by content (`differs`), not identity — a `setField` spread would otherwise read as a change on every keystroke. The frontend never guesses the roster: `Settings.Agents` drives both the picker and the card menu's **Generate with…** dialog, refreshed from what `SaveSettings` stored (`onSaved`).

## "Live" prefs commit on a settled value, not per keystroke

The activity-log limit applies live, but its commit clamps AND trims the live log at once (`setLogLimitPref`): committed per keystroke, typing "300" would commit "3" → clamped to 50 → the log cut to 50 lines before the user finishes, and the debounced write would persist the cut. The field commits on blur or Enter (`commitLogLimit` in `SettingsDialog`), and follows the committed value back so a clamped entry reads as what was stored.

## Seven tabs, one draft

`TABS` in `SettingsDialog.tsx`: Appearance (mode, theme, width, scale — live prefs), Activity (show-cost and log lines, live; Notifications, saved), Runs (the four limits), Spend (the two caps), Agents (default agent, CLI paths, model pins, what detection found), Tools (editor command, data folder, log), About. The `settings` overlay takes an optional `tab`, which the header's brand uses to open About directly. The saved tabs share ONE draft, so Save on any tab saves every changed field and the discard prompt names them wherever they were edited; `renderNumFields(group)` renders a `NumField.group` (`limits` on Runs, `spend` on Spend), so a numeric field lives on exactly the tab its group names.

## Startup validates what the form validates, and a save is one critical section

`config.json` is hand-editable and `config.Load` only parses it. `SaveSettings` refuses an unknown `default_agent` (the user is at the keyboard to fix it); `startup` resolves one through `resolveDefaultAgent`, as it resolves `agent_models` — logged, and a registered agent (claude-code when present, else the first registered id) used in memory; the file keeps the typo until the next save rewrites it, so nothing is silently rewritten on disk. Handed to `NewEngine` unchecked, an unknown id would fail every run at enqueue with "agent not registered" behind a Settings picker showing a value not among its options, with no log line naming the cause. Test `TestResolveDefaultAgentFallsBack`.

`SaveSettings` also holds `App.saveMu` from validation through the last live setter. `cfgMu` covers only the commit, so without `saveMu` two overlapping saves could commit in one order and apply their engine/agent setters in the other, leaving the engine on the older values while the file and `a.cfg` hold the newer. The Settings form disables Save while one is in flight; the backend does not rely on that for its own consistency. Test `TestSaveSettingsConcurrentSavesAgreeWithTheFile` (under `-race`).

`max_run_minutes = 0` is the one setting where a non-positive value means OFF rather than a default or an error (the engine's `withTimeout` returns no clock) — deliberate, named by the form's hint, and recorded as the exception in [08](08-bounded-ingest.md).

