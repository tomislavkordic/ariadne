# Usage figures: shown, never invented

**Rule.** A usage figure is displayed only when it was reported: 0 means "not reported", never "free", and every readout gates on a positive value. Duration sums by `run_id`, not per report. The activity panel's session figures come from the engine — the totals the spend cap enforces — never from a tally kept in the UI.

**Code.** `frontend/src/usage.ts` (`totalUsage`, `sessionTokenTotal`), `internal/run/engine.go` (`recordUsage`, `SpentUSD`, `SessionTokens`, `ResetSpend`, `checkSpend`), `App.SessionSpend`, `app.tsx` (`refreshSpend`).

**Pinned by.** `usage.test.ts`, `TestEngineSessionTokens`, `TestEngineStoresUsage`, `TestParseStreamReadsUsage`, `TestEngineClearSpendLedgerRemovesFilesAndResetsTotals`, `TestEngineMonthSpendCapSurvivesWhatTheSessionCapDoesNot`, `TestEngineSpendLedgerSurvivesRestart`, `TestLoadSpendReportAggregatesTheLedger`.

## Gate on a positive value, everywhere

The dashboard summary (`$X spent · N tokens · T of agent time`), the report header (`$X · N tok · T`), the sidebar's Reports summary, and a Q&A turn's figures each gate **per field** on a positive value. A report from an agent that reports tokens but not money simply shows fewer chips rather than `$0.000` or `0 tok`. Rendering `$0.00 total` unconditionally is harmless with Claude Code and actively misleading the moment a tokens-but-no-dollars adapter lands (Codex CLI is one; a Gemini CLI adapter would be another — see the adapter section in CLAUDE.md): their dominant auth is a subscription or free tier where a per-request dollar figure doesn't exist, so `CostUSD` stays 0 while tokens are real.

There is deliberately **no cost forecast** — see "Rejected" below.

**Rejected: cost forecasts — a last-run cost/duration on the module card, a "typically about $X based on previous runs" in the bulk confirmation, an inline cost note in the first-run guide.** The agent, its model pin and its effort can all change between two runs of the same module, so a previous figure predicts the next one only by coincidence; on a card it reads as a price tag, in a confirmation as a quote. No estimator exists in the codebase, and none is to be added. What a run actually cost stays where it is a fact — the report header, the run history, the Usage & spend ledger — and a bulk confirmation says the runs are paid and how many there are.

## The split rule

`totalUsage` encodes how `report.Usage` splits across a multi-report run: cost and tokens are per-report shares, so they SUM back to the run total — tokens exactly (integer, remainder to the first report), cost to within float rounding. **Duration is grouped by `run_id` first**: it is the invocation's whole elapsed time stamped on each of its reports, so summing per report would double a two-report architecture run. `sessionTokenTotal` applies the same rule (cached input counts toward the headline), so the activity panel and the dashboard cannot answer "how many tokens?" differently for the same work.

## Two totals, two meanings, neither derived from the other

- **The dashboard total covers stored reports only.** Retention prunes old runs and their spend goes with them, so it is what the knowledge you have cost, not an all-time bill (the tooltip says so).
- **The activity panel's session figures are the engine's own running totals** (`App.SessionSpend` → `Engine.SpentUSD` + `Engine.SessionTokens`), counting every *billed attempt* — a retry, a run that failed after billing, and every Q&A turn.

## Dollars are rate-card equivalents, not bills

The `total_cost_usd` the agent CLI reports is computed at API list prices
regardless of how the session is authenticated. On subscription auth nobody is
billed those dollars — the subscription is the cost, and per-run figures are a
consumption meter. Displaying them as money owed would be wrong in the
reassuring-adjacent direction this invariant exists to prevent: a user pacing
against the spend cap would be rationing a bill they are not paying. So every
surface that EXPLAINS a dollar figure (the activity panel's cost tooltip, the
dashboard total, the report header's cost chip, a Q&A turn's cost line, and the
Settings spend-cap hint) says the same thing: API-rate equivalent — on
subscription auth, a consumption meter, not a bill. The figures themselves,
the cap, the estimates and the ledger carry the raw numbers — the best
cross-run consumption measure there is; the surrounding wording is what
bounds the CLAIM about what the number means.

## Hiding the dollars altogether

The same rate-card logic gives the user a switch: **Settings → Activity → Costs → Show dollar figures** (pref `clew.showcost`, default on; a `showCost` prop from `app.tsx` to every consumer — no context, no global). A subscription user has no bill these figures could describe, and a number that means nothing to the reader is noise beside the numbers that do. Off, it removes every PASSIVE dollar readout: the report header's cost chip, the dashboard total and each row's cost, the sidebar's Reports summary, the activity bar's session cost chip, a Q&A turn's dollars, the run history's Cost column, and the rate-card estimate in a bulk-run confirmation (which still says "paid" and how many). Tokens stay everywhere — they are the figure that IS real on subscription auth. Two things deliberately do not follow the switch: the spend caps keep being enforced (the pref is appearance, not policy — `SpendStatus` still arrives, the panel just does not render the chip), and the **Usage & spend** dialog still shows dollars, because opening it is the act of looking at spend. Exports are unaffected too: a document leaves the app as it always did. This is hiding, never inventing — the gate on a positive value still applies to whatever is shown.

## The persistent ledger (spend.jsonl)

Neither total above answers "what has Ariadne cost me?": the dashboard sums
only stored reports (retention prunes their spend with them) and the session
total dies at quit. `~/.clew/spend.jsonl` is the append-only history — one
JSON line per consuming attempt, written by `recordUsage` (`mu` is taken twice, briefly, for the mirror; the file append itself runs outside it, under `spendLogMu`), skipped entirely for an
attempt that consumed nothing (a refusal), and kept for a token-only attempt
(0 cost is "not reported", never "free" — the ledger must not erase that
distinction). It rotates at 5 MiB (the clew.log pattern), so the loaded totals
carry a `since` date: "all-time" is honest only as "since the earliest
surviving entry", and every display says so. The SESSION cap never reads it —
that cap keeps reading the live session total, and so hands out a fresh
allowance to every new process, crash or not. The MONTH cap
(`max_spend_usd_per_month`, `Engine.SetMonthSpendCap`) is the one that reads
the ledger: `checkSpend` compares it to the mirror's current-month total,
re-keyed to the clock the way `LedgerTotals` is, so what a crashed session
spent still counts and a month boundary starts a fresh allowance. `ResetSpend`
does not touch it — the ledger is a record of consumption, not a pacing aid —
and the refusal therefore names the Settings key alone. Tests
`TestEngineSpendLedgerSurvivesRestart`,
`TestEngineMonthSpendCapSurvivesWhatTheSessionCapDoesNot`.

## Session figures come from the engine, and why the UI must not tally them

The engine's total is the one the spend cap enforces (`checkSpend`). Summing saved reports' cost shares from `run:done` events instead would drift steadily **below** the number that eventually refuses a run — always in the reassuring direction — so the user would pace against one number and be stopped by another. (`run.Status` carries no cost field, which is precisely why accumulating from events cannot be made correct.)

`recordUsage` takes the whole `agent.Result` and guards each field **separately**: one `cost > 0` gate over the record would make a tokens-but-no-dollars agent record nothing at all. The two panel chips gate independently for the same reason — a token-only agent shows `N tok` with no money beside it. `ResetSpend` clears tokens with the money, or the panel would read `$0.00 · 4.2M tok` and state that those tokens were free.

`refreshSpend` re-reads the figures after every terminal run/ask event (cheap enough to need no debounce) and **logs to the activity panel on rejection rather than swallowing it**: a swallowed failure does not leave the figure missing, it leaves the LAST one on screen — the readout silently stops advancing while runs keep billing, the exact reassuring-direction drift that makes this number come from the engine at all. The readout shows the configured ceiling beside the total, since a session cap you can only discover by hitting it is not something anyone can pace against. Its mount effect wraps the call (`useEffect(() => { refreshSpend(); }, …)`) because a concise-arrow form would hand React a Promise as the effect's cleanup.

## How the adapters fill the fields

`parseStream` reads the terminal result message's `usage` into `Result.TokensIn/TokensOut/TokensCached`. Anthropic counts cached input separately, so the whole input is `input_tokens + cache_creation_input_tokens + cache_read_input_tokens` — cache *creation* was freshly processed so it lands in `TokensIn`; only cache *reads* were avoided work. `CostUSD` is the least portable field in the interface: Codex CLI reports token counts only, never dollars (a future Gemini CLI adapter would too), so the second adapter leaves it 0 while still filling tokens. Codex's `usage` on `turn.completed` has `input_tokens` INCLUDING the `cached_input_tokens` subset — unlike Anthropic's disjoint fields — so fresh input is the difference. Its model name — absent from the stream — is recovered from codex's OWN session rollout file (`codexSessionModel`, a bounded read of `$CODEX_HOME/sessions/.../rollout-*-<thread_id>.jsonl`'s `turn_context` line), degrading to unreported rather than guessed from config (a profile or `-c` override would make a config read lie).

## The Usage dialog: every figure in one place, under the same rules

The two ledger cards take their DOLLARS from `SpendStatus` (`ledger_month_usd`, `ledger_all_usd` — the engine's mirror, which is what the monthly cap enforces), not from the report's own sum of the file: the card says "the monthly cap is measured against this", and reading the enforced number makes that true by construction rather than by the two sources happening to agree. Tokens, attempts and the since-date come from the report, the only reader that keeps them. The dialog also defines an attempt (one billed agent invocation, retries and failures included) in its header, since the count can exceed the number of reports.

The activity-bar chip whose tooltip also carries the ledger's all-time and month figures appears only once THIS session has spent something, so the dialog is the one surface where the ledger is reachable on a fresh launch — without it a monthly cap could be in force against a total nobody can read. `UsageDialog` (overlay `usage`, app-level; ⌘K → *Usage & spend…*, or a click on the cost/token chips) shows the session figures beside their cap, the month beside its cap, all-time with its since-date, and the ledger aggregated by month, module, project, attempt kind and model (`App.UsageReport` → `run.UsageReport`).

The aggregation (`loadSpendReport`) reads the same two files under the same rules as `loadSpendLedger` — a malformed line is counted in `Skipped`, a scanner error sets `Partial` and is logged — so the dialog and the cap can never disagree about the same file. Every row keeps money and tokens apart and gates each on a positive value: a token-only agent's rows show their tokens with a dash for cost, never `$0.00`, and the dialog says once what the dollar figures are (API-rate equivalents). Project rows are labelled from the registry where it still knows the id; a removed project keeps its id rather than folding into an anonymous row. Test `TestLoadSpendReportAggregatesTheLedger`.

The dialog can also **delete** the ledger (`App.ClearSpendLedger` → `Engine.ClearSpendLedger`): both files go and the in-memory mirror is zeroed, so the all-time and month figures AND the monthly cap's count start from zero — a cap counting a total whose evidence was just deleted would be a bound against a number nobody can see. It is gated by `ConfirmDialog` (docs/invariants/20) with a message naming what is lost (attempts, since-date, cost, tokens) and what is not: the session total is not ledger data and keeps its own Reset, and reports are untouched. The removal is taken under `spendLogMu` so an in-flight append cannot survive as a one-line history. Test `TestEngineClearSpendLedgerRemovesFilesAndResetsTotals`.

## The mirror and the file move together

`recordUsage` updates the ledger's in-memory mirror and appends the file under ONE hold of `spendLogMu` (lock order `spendLogMu` → `mu`, the order `ClearSpendLedger` uses; `mu` is never held across the disk append). Updating the mirror first and taking the append separately would let a clear land between them: the mirror zeroed, then the append putting one attempt into a fresh file the month cap's mirror never sees — an undercount until the next launch. `SpendReport` reads both files under the same lock, so a rotation (`appendSpend` renaming the current file to `.1` between the two opens) cannot double-read or skip entries in the Usage dialog.

## The refusal names the tab that holds the field

Both spend-cap refusals say "Settings → Spend" — the tab the two caps live on (`settingsFields.ts` `group: "spend"`). A refusal that named another tab would send the user to a field that is not there.
