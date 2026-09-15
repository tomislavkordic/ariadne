# Storage and settings

Everything Ariadne persists lives in `~/.clew/` — plain files, greppable, safe to delete for a full reset. The whole tree is user-private (directories 0700, files 0600). Back to the [README](../README.md).

## The `~/.clew/` tree

| Path | What it holds |
| --- | --- |
| `config.json` | settings — see the table below; editable in Settings or by hand |
| `projects.json` | registered repositories |
| `parked.json` | runs parked at their turn ceiling, kept across a relaunch so Resume can continue the same agent session |
| `spend.jsonl` | persistent spend ledger — one line per billed attempt (rotates at 5 MiB); the activity panel's cost tooltip shows the all-time and this-month totals from it |
| `runs.jsonl` | run history — one line per run that ended, failures included (rotates at 5 MiB); behind ⌘K → *Run history…* |
| `clew.log` | app log (rotates to `clew.log.1` at 5 MiB) — where a failed launch or a skipped module explains itself |
| `modules/` | your custom and overriding module specs ([modules.md](modules.md)) |
| `reports/<project>/_ask.qa.json` | the codebase-wide "ask" thread |
| `reports/<project>/<module>/<sha7>-<runid>-<reportid>.md\|.mmd\|.json` | one file per report, plus its sidecars `.meta.json`, `.qa.json`, `.review.json` |

A hand-edited `config.json` or `projects.json` that no longer parses is moved aside to `*.json.invalid` (your edits are preserved) and the app starts on defaults rather than refusing to launch.

## Settings (`config.json`)

Every setting has a home in Settings (⌘,). Everything applies live on save **except the concurrency limit**, which is sized into the engine at startup.

| Key | Settings tab | Meaning |
| --- | --- | --- |
| `default_agent` | Agents | which agent CLI runs by default (`claude-code` or `codex`); a card's *Generate with…* overrides it for one run |
| `agent_models` | Agents | per agent, the model it is asked to run (`--model` for claude, `-m` for codex); empty = the CLI's default |
| `claude_path`, `codex_path` | Agents | pins for the CLI binaries when auto-detection cannot find them |
| `max_concurrent_runs` | Runs | how many agent processes may run at once — also a spend ceiling; **takes effect at the next launch** |
| `max_run_minutes` | Runs | wall clock of agent time per run or question, not counted while queued or parked; `0` disables it |
| `max_runs_per_module` | Runs | retention: older runs are pruned on save, per report identity; `0` keeps everything |
| `max_turns_per_run` | Runs | agent turns one run or question may use before it parks and asks; Resume continues the same session with a fresh budget; default 50, maximum 500 |
| `max_spend_usd_per_session` | Spend | refuses a new run or question once this process has spent past it; starts from zero at each launch; the activity panel's Reset clears it; `0` disables it |
| `max_spend_usd_per_month` | Spend | the same, against the persistent ledger's current-month total — survives quitting, crashing and the session Reset; `0` disables it |
| `editor_command` | Tools | how *Open in editor* launches your editor, e.g. `zed {file}:{line}` |
| `notify_in_background` | Activity | system notifications when a run ends while the window is not focused |
| `module_overrides` | (the eye toggle on a module card) | which modules are hidden |

**About the dollar figures.** They are the agent CLI's API-rate equivalents — on subscription auth nothing is billed per run, so they meter consumption rather than money owed. The caps count every billed attempt: retries, failed runs and Q&A. Settings → Activity can hide the dollars everywhere except the *Usage & spend* dialog; the caps stay in force.
