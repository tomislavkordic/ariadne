// Mirrors the JSON shapes of the Go structs bound in app.go.

export type Kind = "markdown" | "mermaid" | "json";

export interface ProjectInfo {
  id: string;
  name: string;
  path: string;
  added_at: string;
  head_sha: string;
  // The registered folder is gone (moved, deleted, unmounted). Listed and
  // removable like any other project; the picker marks it.
  missing?: boolean;
}

export interface ParamSpec {
  name: string;
  label: string;
  type: "string" | "ref" | "select";
  default: string;
  options?: string[];
  required: boolean;
}

export interface ReportDecl {
  id: string;
  title: string;
  kind: Kind;
}

// Which layer a module spec was loaded from. "project" means it was committed in
// the repository and arrived with the clone — untrusted content that authors the
// prompt behind a report, so the UI never presents it as a shipped module.
export type OriginLayer = "builtin" | "global" | "project";

export interface ModuleSpec {
  id: string;
  name: string;
  description: string;
  kind: Kind;
  category: string;
  weight: number;
  enabled: boolean;
  params: ParamSpec[] | null;
  feeds: string[] | null;
  allowed_tools: string[];
  file_param?: string; // when set, the module offers a "pick a file" affordance
  reports: ReportDecl[];
  // Provenance, assigned by the loader and never readable from the spec's TOML
  // (module.Spec.Origin). `overrides` is the layer this spec displaced, so a
  // repo ADDING a module can be told apart from a repo REPLACING one you trust —
  // precedence is built-in < global < project, and a repo may ship
  // .clew/modules/overview.toml under the built-in's own id and name.
  origin?: OriginLayer;
  overrides?: OriginLayer;
}

export interface ReportMeta {
  id: string;
  project_id: string;
  module_id: string;
  report_id: string;
  title: string;
  subject?: string; // per-run scope (e.g. deep-dive topic); groups history
  kind: Kind;
  sha: string;
  run_id?: string; // groups the reports produced by one run (architecture → context + container)
  created_at: string;
  // What the run consumed. All optional and 0/absent means "not reported",
  // never "free": an agent that reports no money (Codex) still fills
  // the token counts.
  // Gate any display on a positive value. Cost and tokens are a multi-report
  // run's share, so they sum across reports; duration_ms is the whole run's
  // elapsed time on each, so group by run_id before summing it.
  cost_usd: number;
  model?: string;
  duration_ms?: number;
  tokens_in?: number;
  tokens_out?: number;
  tokens_cached?: number;
  file: string;
  // Which layer the module spec that produced this report came from — absent
  // or "builtin" for a spec that ships in the binary (the engine stamps only
  // non-builtin origins). Recorded per report because the module card that
  // launched the run is transient and the report is not.
  spec_origin?: OriginLayer;
  // True when the working tree was not confirmed clean at generation. The agent
  // reads the tree while `sha` is HEAD, so a dirty run also reflects uncommitted
  // work and a citation may point at a line that exists only in a working copy.
  // Absent and false are one shape: a clean run's sidecar lacks the field.
  dirty?: boolean;
}

export interface ReportBody {
  meta: ReportMeta;
  body: string;
}

// A human's curation of a report: a "reviewed" mark (checked & trusted) plus an
// optional note/correction. Stored as a .review.json sidecar; absent = neither.
export interface Review {
  reviewed: boolean;
  reviewed_at?: string;
  note?: string;
}

// Where an agent's binary resolves and what it reports (agent.Detection, via
// App.DetectAgents) — the Settings → Agents readout. Empty path = not found; the
// note says why, or carries a caveat about a found binary.
export interface AgentDetection {
  id: string;
  path: string;
  version: string;
  note: string;
}

// One aggregate row of the usage report (run.UsageBucket). cost_usd 0 means
// "not reported", never "free" — tokens beside it are the real work.
export interface UsageBucket {
  key: string;
  label?: string;
  attempts: number;
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
  tokens_cached: number;
}

// The spend ledger aggregated for the Usage dialog (App.UsageReport).
export interface UsageReport {
  since: string; // YYYY-MM-DD, "" when empty
  entries: number;
  skipped: number;
  partial: boolean;
  total: UsageBucket;
  months: UsageBucket[];
  modules: UsageBucket[];
  projects: UsageBucket[];
  kinds: UsageBucket[];
  models: UsageBucket[];
}

// One custom module file's validation verdict (App.ValidateModules). `problems`
// are why the loader skips the file; `notes` are facts about a file that loads.
// Go serialises an empty slice as [] but a nil one as null — read both as empty.
export interface ModuleCheck {
  file: string;
  layer: OriginLayer;
  id: string; // "" when the file does not parse
  name: string;
  ok: boolean;
  problems: string[] | null;
  notes: string[] | null;
}

// A report whose body matches a command-palette content search.
export interface SearchHit {
  report_id: string;
  title: string;
  module_id: string;
  line: number;
  snippet: string;
}

// The content search's hits plus the sweep's own honesty bit. Partial lives on
// the RESULT (not the first hit) so an EMPTY answer can still say "we stopped
// reading" — "no more matches" and "we stopped reading" are different answers;
// the palette says which.
export interface SearchResult {
  hits: SearchHit[] | null;
  partial: boolean;
}

export interface AgentEvent {
  type: "init" | "text" | "tool" | "error";
  text?: string;
  tool?: string;
  detail?: string;
}

export interface RunStatus {
  run_id: string;
  project_id: string;
  module_id: string;
  // The adapter the run dispatches to (run.Status.Agent), carried from
  // run:queued on; the run history reads it from its own records.
  agent?: string;
  event?: AgentEvent;
  reports?: ReportMeta[];
  error?: string;
  // The live turn meter (see run.Status): 0/absent means "not reported".
  turns?: number;
  turn_budget?: number;
}

// Follow-up Q&A about a report: ask:queued|started|event|done|error.
export interface AskStatus {
  ask_id: string;
  project_id: string;
  report_id: string;
  event?: AgentEvent;
  answer?: string;
  // The live turn meter, same contract as RunStatus.
  turns?: number;
  turn_budget?: number;
  // What the turn consumed, on ask:done. Absent/0 means "not reported" (an
  // agent may report tokens but not money) — gate any display on a positive
  // value. A turn is one invocation, so nothing is split.
  cost_usd?: number;
  model?: string;
  tokens_in?: number;
  tokens_out?: number;
  tokens_cached?: number;
  error?: string;
}

// The editable slice of ~/.clew/config.json, plus the bounds the backend clamps
// to. Agents/max_concurrency travel with the values so the form states the real
// limits instead of keeping its own copy of them (see app_settings.go).
export interface Settings {
  default_agent: string;
  max_concurrent_runs: number;
  max_run_minutes: number;
  max_runs_per_module: number;
  max_spend_usd_per_session: number;
  max_spend_usd_per_month: number; // 0 = no cap; enforced against the ledger's month total
  notify_in_background: boolean; // system notification on done/failed/parked while unfocused

  // The GLOBAL per-invocation turn budget every run gets (an ask-point:
  // hitting it parks the run; Resume grants it afresh). Live, like the
  // spend cap; 0 = the engine default.
  max_turns_per_run: number;
  // Tool paths, read per use — a save applies immediately (like every field
  // here except max_concurrent_runs; see settingsFields.ts's restart flags).
  editor_command: string;
  claude_path: string;
  codex_path: string;
  // agent id → the model it is asked to run (--model / -m); absent or "" is
  // the CLI's own default. Live, read per invocation.
  agent_models: Record<string, string>;
  agents: string[];
  max_concurrency: number;
  max_turn_limit: number;
}

// Citation verification, checked against the report's own commit.
export interface CitationResult {
  file: string;
  line: number;
  // "unverified" = never checked, because the document cited more distinct
  // paths than the backend will spend git subprocesses on (maxVerifiedFiles).
  // Distinct from "missing": the citation may be perfectly good.
  status: "ok" | "missing" | "out_of_range" | "unverified";
  lines: number;
  resolved?: string; // full path a bare/partial citation uniquely resolved to
}

export interface CitationReport {
  sha: string;
  sha_known: boolean;
  total: number;
  ok: number;
  broken: number;
  // ok + broken + unverified === total. Unverified is counted apart from broken
  // so "we didn't check" is never displayed as "this is wrong".
  unverified: number;
  results: CitationResult[];
}

// Reverse citation index: what stored reports say about a repo file.
export interface FileMention {
  report_id: string;
  title: string;
  module_id: string;
  sha: string;
  created_at: string;
  cite: string; // the token as written in the report, e.g. "engine.go:42" — the find seed
  line: number;
  snippet: string;
}

export interface FileIndexEntry {
  path: string;
  count: number; // total mentions
  reports: number; // distinct reports
  mentions: FileMention[];
}

// The reverse citation index plus the sweep's own honesty bit. Partial lives
// on the RESULT (not the first entry) so an EMPTY index can still say "we
// stopped reading" — it matters most here: "no mentions" reads as a coverage
// gap worth acting on, and an unscanned report must not manufacture one.
export interface FileIndex {
  entries: FileIndexEntry[] | null;
  partial: boolean;
}

export interface Staleness {
  latest_sha: string;
  head_sha: string;
  behind: number; // commits HEAD has that the newest report doesn't
  ahead: number; // commits the newest report has that HEAD doesn't
  // Report IDENTITIES counted by their newest run — what the reader sees as
  // "reports" — never every stored run (app_staleness.go).
  total_reports: number;
  stale_reports: number; // identities whose newest run predates HEAD
  stale_shas: string[] | null; // the distinct SHAs of EVERY stale run (the sidebar marks old runs too)
  // The third state: git could not answer for these runs (a timeout, a wedged
  // repo) — a failure, not a verdict. Rendered "freshness unverified", kept
  // out of the paid bulk regenerate, never counted as stale or current.
  // Optional in the TS shape so a fixture or an older backend without the
  // fields still type-checks; every consumer reads them with `?? 0` / `?? []`.
  unverified_reports?: number;
  unverified_shas?: string[] | null;
  // Git REFUSES the newest report's commit — not in this clone's history
  // (rewritten, force-pushed). A verdict: that report counts stale (its SHA is
  // in stale_shas) while behind/ahead stay 0, since no range from an unknown
  // commit can be counted. Optional like the two above.
  latest_gone?: boolean;
}

// Emitted by the backend head watcher when a project's HEAD moves.
export interface HeadEvent {
  project_id: string;
  head_sha: string;
}

// --- repo explorer ---

export interface Commit {
  sha: string;
  short: string;
  subject: string;
  author: string;
  date: string; // ISO 8601
}

export interface RepoInfo {
  default_base?: string; // origin's default branch as origin/<name>, when known
  branches: string[];
  current: string; // "HEAD" when detached
  commits: Commit[];
}

// A repo file's content at a specific commit, for the read-only source viewer
// opened by clicking a file:line citation. `path` is the resolved tracked path
// (a bare citation resolves to its full path); `sha` is the commit actually
// read (an empty request → HEAD); `exists` is false when the path is absent at
// that commit (or the commit is gone from history); `truncated` when capped.
export interface FileView {
  path: string;
  sha: string;
  exists: boolean;
  // Whether the commit is still in this clone's history. `exists` is false both
  // for a path absent at a known commit and for a commit that is gone; the
  // viewer words the two apart, so it needs the distinction.
  commit_known: boolean;
  truncated: boolean;
  // The byte ceiling `content` was read under, so the viewer states the limit the
  // backend actually applied instead of keeping its own copy of the number.
  max_bytes: number;
  content: string;
}

// What this process has consumed: agent spend against the configured ceiling
// (0 = no cap), plus tokens. Comes from the engine, which counts every billed
// attempt — retries, runs that failed after billing, and Q&A turns — so the
// panel shows the same numbers the cap enforces rather than a UI-side tally of
// successful runs only.
//
// Tokens are reported even when spent_usd is 0: an agent that reports tokens but
// not money still shows what it used. Cached input is separate because it is
// work that was skipped (see sessionTokenTotal).
export interface SpendStatus {
  spent_usd: number;
  cap_usd: number;
  month_cap_usd: number; // the calendar-month ceiling; 0 = none

  tokens_in: number;
  tokens_out: number;
  tokens_cached: number;
  // The persistent ledger (spend.jsonl): all-time is honest only as "since
  // ledger_since" (rotation drops older history). Absent/0 = nothing recorded.
  ledger_all_usd?: number;
  ledger_month_usd?: number;
  ledger_since?: string;
}

// The engine's usage-limit pause status — payload of queue:paused/queue:resumed
// and of QueueState(), so a frontend mounting mid-pause can sync.
export interface QueueState {
  paused: boolean;
  reason?: string;
}

// A report a teammate committed into the repo's .clew/reports/ — read straight
// from the working tree, never copied into ~/.clew. Deliberately NOT a
// ReportMeta: provenance here is a parsed line of prose from untrusted repo
// content, not a fact this app generated, so the UI must not present it as one.
export interface PublishedReport {
  name: string; // file name, e.g. "overview.md"
  module_id: string;
  sha: string;
  date: string;
  provenance_ok: boolean; // false when the header didn't parse
  body?: string;
  behind: number; // commits from its SHA to HEAD
  sha_known: boolean; // false when that commit isn't in this clone
  // The check FAILED (git did not answer): neither known nor "not in
  // history" — the third state, worded as "freshness unverified".
  unverified?: boolean;
  truncated: boolean;
  title: string;
  path: string; // repo-relative
  // Set on the FIRST entry only, when the listing cap dropped files: how many
  // more exist. Shown so a reader can tell knowledge is missing. Unreadable
  // files are listed (see below), so this counts the cap alone.
  skipped?: number;
  // Present in the repo but unreadable (restrictive modes, a fifo, a symlinked
  // entry). Listed rather than hidden so a teammate's report never vanishes
  // silently; carries no body, provenance, or staleness.
  unreadable?: boolean;
}

// A dry run: what a run WOULD send, assembled by the engine's own prepare step
// and stopped before the agent (App.DryRunModule). Nothing here is stored.
// What a branch review would digest (App.ReviewRange).
export interface ReviewRange {
  from: string; // the merge-base (or the base itself for unrelated histories)
  count: number; // commits the branch adds over it
}

// What App.ReloadModules found (⌘K → Reload modules).
export interface ModuleReload {
  total: number;
  global: number; // of which ~/.clew/modules
}

// What App.EditModule did (the card menu's "Edit module…").
export interface ModuleEdit {
  path: string;
  created: boolean; // a built-in was copied into ~/.clew/modules first
  origin: string; // the layer the opened file belongs to: global | project
}

export interface DryRunFeed {
  name: string;
  bytes: number;
}
export interface DryRun {
  module_id: string;
  title: string;
  spec_origin?: string;
  head_sha: string;
  dirty: boolean; // the working tree was not confirmed clean at assembly time
  agent: string;
  model?: string; // "" = the CLI's default
  tools: string[];
  max_turns: number;
  params: Record<string, string>;
  refs: Record<string, string>;
  feeds: DryRunFeed[];
  reports: string[]; // "id (kind)"
  system_prompt: string;
  prompt: string;
  prompt_bytes: number;
  elapsed_ms: number;
}

// One line of ~/.clew/runs.jsonl: a run that reached a terminal event. Usage
// fields follow the never-invent rule — 0 means "not reported".
export type RunOutcome = "done" | "failed" | "canceled" | "timed_out";
export interface RunRecord {
  run_id: string;
  project_id: string;
  module_id: string;
  agent?: string;
  model?: string;
  outcome: RunOutcome;
  started_at: string;
  finished_at: string;
  duration_ms: number; // agent time when reported
  wall_ms: number; // run:started → terminal event
  cost_usd: number;
  tokens_in: number;
  tokens_out: number;
  tokens_cached: number;
  reports?: string[]; // saved report ids
  error?: string;
}
export interface RunHistory {
  records: RunRecord[]; // newest first
  skipped: number; // malformed lines
  partial: boolean; // a file was abandoned mid-read
}

// --- Frontend-owned shapes (no Go struct behind them) ---------------------

// One Q&A question and its (streaming, then final) answer. Frontend-owned: the
// store persists the serialized turn list verbatim (`.qa.json`, qaPersist.ts)
// and the engine never reads it back — the wire shape it does read is
// run.QATurn, built from these by useQaActions' historyFor. askId is empty
// until the AskReport call resolves; events match a turn by it. Lives here, not
// in components/QaDock.tsx, so the pure state and persistence modules
// (qaThread.ts, qaPersist.ts, useQaThreads.ts, useEngineEvents.ts) depend on
// types, never on presentation.
export interface QaTurn {
  // Stable row identity, minted when the turn is created (useQaActions.ts)
  // and persisted with the thread.
  uid: string;
  askId: string;
  q: string;
  a?: string;
  activity?: string;
  // Usage for the turn; 0/absent means the agent didn't report it, not "free".
  cost?: number;
  tokens?: number; // in + out + cached, the single headline figure
  model?: string;
  error?: string;
  asking: boolean;
  // Verification of the answer's own file:line citations (against HEAD),
  // keyed "file:line" — same shape reports use.
  citeStatus?: Record<string, { status: string; resolved?: string }>;
}
