import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  CancelRun,
  DeleteReport,
  GetSettings,
  ResetSessionSpend,
  SessionSpend,
  ListProjects,
  OpenPath,
  LoadProjectQA,
  QueueState,
  ReadReport,
  ResumeQueue,
  ResumeRun,
  ParkedRuns,
  SetReview,
  SearchReports,
  Version,
  WindowIsFullscreen,
  PublishReport,
  RevealPublished,
} from "./api";
import type {
  ModuleSpec,
  ProjectInfo,
  QaTurn,
  QueueState as QueueStateT,
  RepoInfo,
  ReportBody,
  ReportMeta,
  Review,
  RunRecord,
  RunStatus,
  SearchHit,
  SearchResult,
  SpendStatus,
  Staleness,
} from "./types";
import { reportIdentity } from "./reportIdentity";
import { publishStatusFor } from "./publishStatus";
import { guideCompleted, shouldShowGuide } from "./guideVisibility";
import { failedRunMarks } from "./runHistory";
import { useScrollMemory } from "./useScrollMemory";
import { applyUiScale, parseUiScale, stepUiScale, type UiScale } from "./uiScale";
import { stepReport } from "./reportNav";
import { startupProject } from "./startupProject";
import {
  ACTIVITY_LOG_PREF,
  LOG_LINES_PREF,
  parseLogLimit,
  parseStoredLog,
  serializeLog,
  trimLog,
} from "./activityLog";
import { buildCommands } from "./commands";
import {
  keptAcrossProjectSwitch,
  type ConfirmReq,
  type Overlay,
} from "./overlay";
import { baselineConsumers } from "./baseline";
import { X } from "lucide-react";
import {
  runKey,
  projectSlice,
  runCounts,
} from "./runState";
import { PublishedView } from "./components/PublishedView";
import { Header } from "./components/Header";
import {
  THEMES,
  type Mode,
  type Theme,
} from "./components/SettingsDialog";
import { Sidebar, type SideTab } from "./components/Sidebar";
import {
  BottomPanel,
  type LogLine,
} from "./components/BottomPanel";
import { StaleBanner } from "./components/StaleBanner";
import { isStaleDismissed } from "./staleDismiss";
import { useProjectPrefs } from "./useProjectPrefs";
import { parseSavedTurns, type QaThreads, type RecentAskTerminal } from "./qaThread";
import { QaDock } from "./components/QaDock";
import {
  FirstRunGuide,
  type StarterStep,
  type StarterStatus,
} from "./components/FirstRunGuide";
import { HealthDashboard } from "./components/HealthDashboard";
import { applyMermaidMode } from "./render/mermaidInit";
import { ReportView } from "./components/ReportView";
import { DocumentBoundary } from "./components/DocumentBoundary";
import { load, pick, save } from "./prefs";
import { useEngineEvents } from "./useEngineEvents";
import { useQaActions } from "./useQaActions";
import { useRunActions } from "./useRunActions";
import { useProjectData } from "./useProjectData";
import { useQaThreads } from "./useQaThreads";
import { usePublishedDoc } from "./usePublishedDoc";
import { useHandbookExport } from "./useHandbookExport";
import { useShellShortcuts } from "./useShellShortcuts";
import { useLinkGuard } from "./useLinkGuard";
import { OverlayHost } from "./components/OverlayHost";


// Stable empty array for the `stale_shas` prop, which is null (Go nil slice)
// whenever nothing is stale — the steady state. A fresh `[]` each render would
// change the prop identity and defeat the Sidebar/dashboard memos that depend on
// it. One shared instance keeps that identity stable.
const NO_STALE_SHAS: string[] = [];
// Shared empty-review sentinel for unreviewed reports — avoids allocating a new
// object per render (mirrors NO_STALE_SHAS). ReportView's note-draft effect keys
// on review.note (a primitive), not object identity, so this is a micro-nicety,
// not load-bearing.
const EMPTY_REVIEW: Review = { reviewed: false };

export function App() {
  // --- UI preferences (persisted locally) ---
  // Enum-like prefs are VALIDATED on load (prefs.pick): they are hand-editable
  // strings, and an unknown value must fall back rather than leave the shell
  // on a theme that has no CSS or a sidebar tab that renders nothing.
  const [mode, setMode] = useState<Mode>(() =>
    pick(load("mode", "system"), ["system", "light", "dark"] as const, "system"),
  );
  const [theme, setTheme] = useState<Theme>(() =>
    pick(load("theme", "slate"), THEMES, "slate"),
  );
  const [resolvedMode, setResolvedMode] = useState<"light" | "dark">("dark");
  const [sidebarOpen, setSidebarOpen] = useState(() => load("sidebar", "1") === "1");
  const [panelOpen, setPanelOpen] = useState(() => load("panel", "1") === "1");
  const [readable, setReadable] = useState(() => load("readable", "1") === "1");
  const [sideTab, setSideTab] = useState<SideTab>(() =>
    pick(load("sidetab", "modules"), ["modules", "reports", "repository"] as const, "modules"),
  );
  const switchSideTab = (t: SideTab) => {
    setSideTab(t);
    save("sidetab", t);
  };
  // Persist OUTSIDE the updater (StrictMode runs updaters twice; the shell's
  // rule is that no updater performs a side effect — invariant 16).
  const toggleSidebar = () => {
    const next = !sidebarOpen;
    save("sidebar", next ? "1" : "0");
    setSidebarOpen(next);
  };
  const togglePanel = () => {
    const next = !panelOpen;
    save("panel", next ? "1" : "0");
    setPanelOpen(next);
  };
  // Readable width is a GLOBAL preference with two entry points — the report's
  // actions menu and Settings → Appearance — so the set-and-persist pair lives
  // here once rather than being written out at each call site.
  const setReadablePref = (v: boolean) => {
    setReadable(v);
    save("readable", v ? "1" : "0");
  };
  // UI scale — a global preference (Settings → Appearance, ⌘+/⌘-/⌘0), applied
  // to <html> as zoom plus the --vh/--vw viewport units (uiScale.ts).
  const [uiScale, setUiScale] = useState<UiScale>(() =>
    parseUiScale(load("uiscale", "100")),
  );
  const setUiScalePref = (s: UiScale) => {
    setUiScale(s);
    save("uiscale", String(s));
  };
  useEffect(() => applyUiScale(uiScale), [uiScale]);
  // Dollar figures on or off (Settings → Activity; pref clew.showcost). On
  // subscription auth the CLI's dollars are rate-card equivalents nobody is
  // billed, so a user may hide them everywhere in the passive UI. Tokens stay,
  // the spend caps stay enforced, and the Usage & spend dialog — opened on
  // purpose to look at spend — still shows them (invariant 13).
  const [showCost, setShowCost] = useState(() => load("showcost", "1") !== "0");
  const setShowCostPref = (v: boolean) => {
    setShowCost(v);
    save("showcost", v ? "1" : "0");
  };

  // --- data ---
  const [projects, setProjects] = useState<ProjectInfo[]>([]);
  // True once the registry has answered at mount: the project-switch effect
  // refreshes only then: refreshing a stale `clew.project` pref against an id
  // the registry lacks would fire seven "project not found" rejections, one of
  // them into the red banner, before the mount path below corrects the
  // selection (startupProject.ts).
  const [projectsLoaded, setProjectsLoaded] = useState(false);
  const [projectId, setProjectId] = useState(() => load("project", ""));
  const [modules, setModules] = useState<ModuleSpec[]>([]);
  const [version, setVersion] = useState("");
  // The registered agents and the default, for the card menu's "Generate with…"
  // entries. Loaded once, refreshed from what SaveSettings stored.
  const [agents, setAgents] = useState<string[]>([]);
  const [defaultAgent, setDefaultAgent] = useState("");
  const [reports, setReports] = useState<ReportMeta[]>([]);
  // This project's recorded runs, newest first (App.RunHistory) — behind the
  // module card's "last run failed" marker; the dialog loads its own view.
  const [runHistory, setRunHistory] = useState<RunRecord[]>([]);
  const lastRunMarks = useMemo(
    () => failedRunMarks(runHistory, reports),
    [runHistory, reports],
  );
  const [stale, setStale] = useState<Staleness | null>(null);
  // Non-empty while the staleness check has FAILED for this project: the
  // banner renders "Freshness unverified" from it rather than nothing.
  const [staleError, setStaleError] = useState("");
  // Why the report listing has no answer ("" when it does) — see
  // useProjectData: an unreadable store is not an empty one.
  const [reportsError, setReportsError] = useState("");
  const [repo, setRepo] = useState<RepoInfo | null>(null);
  const [reportId, setReportId] = useState("");
  const [report, setReport] = useState<ReportBody | null>(null);
  const [reportLoading, setReportLoading] = useState(false);
  const [pending, setPending] = useState<Record<string, string>>({});
  // Per-module run start times + a 1s clock — power the elapsed timer on a
  // running module's card (the clock only ticks while a run is active).
  const [runStart, setRunStart] = useState<Record<string, number>>({});
  // The live turn meter per running module (runKey → n/budget), fed by
  // run:event's Turns/TurnBudget; and the runs parked at the turn ceiling
  // (run_id → status), fed by run:paused/run:resumed and seeded from
  // App.ParkedRuns on mount so a reload mid-park still shows the chip.
  const [runTurns, setRunTurns] = useState<
    Record<string, { n: number; budget: number }>
  >({});
  const [parked, setParked] = useState<Record<string, RunStatus>>({});
  const [activity, setActivity] = useState<Record<string, string>>({});
  // THE modal layer — exactly one at a time, by construction (see overlay.ts).
  // Every modal surface lives in this union rather than in a boolean of its own;
  // toasts, the notice banner and the non-modal Q&A dock stay outside it, and
  // confirmations are a separate queue that stacks on top.
  const [overlay, setOverlay] = useState<Overlay | null>(null);
  const closeOverlay = useCallback(() => setOverlay(null), []);
  // Close only if that overlay is still the one showing. For the ASYNC paths (a
  // handbook export finishing) and for any closer that runs AFTER a handler
  // that may open the next overlay (the file picker's pick = onPick then
  // onClose in one batch): an unconditional close would shut whatever was just
  // opened — a hazard a single mutable slot makes invisible, and which this
  // kind check is what surfaces. As a functional updater it decides against
  // the QUEUED value, not the rendered one.
  const closeOverlayIf = useCallback(
    (kind: Overlay["kind"]) =>
      setOverlay((o) => (o?.kind === kind ? null : o)),
    [],
  );
  const [findSeed, setFindSeed] = useState(""); // pre-fills the report find bar
  // The Reports list's render order, kept current by the Sidebar
  // (onReportOrder) for ⌘] / ⌘[ (reportNav.ts). A ref: nothing renders from it.
  const reportOrder = useRef<string[]>([]);
  // ⌘⇧O: bumped to toggle the header's project picker (ProjectPicker.openRequest).
  const [pickerOpenRequest, setPickerOpenRequest] = useState(0);
  const onReportOrder = useCallback((ids: string[]) => {
    reportOrder.current = ids;
  }, []);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState<{
    msg: string;
    kind: "ok" | "err";
  } | null>(null);
  // The activity log survives a relaunch: restored from its pref at mount
  // (every restored line marked, so the panel renders it as history) and
  // written back 500ms after the last change — a run streams several lines
  // a second, and a write per line would be waste. Bounds and the line
  // validation live in activityLog.ts; prefs.save swallows quota errors.
  // How many lines the panel keeps (Settings → Activity → Activity log):
  // one clamped pref, applied to the live state, the restore and the write.
  const [logLimit, setLogLimit] = useState(() => parseLogLimit(load(LOG_LINES_PREF, "")));
  const logLimitRef = useRef(logLimit);
  useEffect(() => {
    logLimitRef.current = logLimit;
  }, [logLimit]);
  const setLogLimitPref = (n: number) => {
    const v = parseLogLimit(String(n));
    setLogLimit(v);
    save(LOG_LINES_PREF, String(v));
    setLog((l) => trimLog(l, v)); // a lowered limit trims at once, not on the next line
  };
  const [restoredLog] = useState(() =>
    parseStoredLog(load(ACTIVITY_LOG_PREF, ""), logLimit),
  );
  const [log, setLog] = useState<LogLine[]>(restoredLog.lines);
  // Agent spend this process, read from the engine rather than tallied here — see
  // SpendStatus. Adding up saved reports' cost shares on run:done would miss
  // every Q&A turn and every run that billed and then failed, drifting below the
  // total the spend cap actually enforces.
  const [spend, setSpend] = useState<SpendStatus>({
    spent_usd: 0,
    cap_usd: 0,
    month_cap_usd: 0,
    tokens_in: 0,
    tokens_out: 0,
    tokens_cached: 0,
  });
  // Non-null while the engine holds the queue on a provider usage limit. Kept
  // in sync by the queue:* events; fetched once at mount in case the frontend
  // (re)loads mid-pause — dev reloads do, and events already fired are gone.
  const [queuePaused, setQueuePaused] = useState<QueueStateT | null>(null);
  const [unreadOnly, setUnreadOnly] = useState(false); // Reports tab: show only unread

  const [toast, setToast] = useState<{
    reportId: string;
    projId: string;
    label: string;
  } | null>(null);
  const [qaOpen, setQaOpen] = useState(false);
  const [projectAskOpen, setProjectAskOpen] = useState(false);
  // Which reports the user has opened ("read"), keyed by report id and
  // persisted per project (`clew.read.<projectId>`). Powers both the sidebar
  // unread marks and the guided-first-run checklist; whether the guide was
  // dismissed persists alongside it.
  // (Declared below via useProjectPrefs, once projectIdRef and reports exist:
  // readReports / pinned / staleDismissed / onboardDismissed and their mutators.)
  // Turn uids deleted while their AskReport call was still in flight, so no
  // askId existed to cancel yet. beginAsk drains this when the id arrives. A
  // ref, not state: nothing renders from it, and it must be readable by the
  // in-flight promise without re-running anything. Bounded by the number of
  // asks that can overlap a delete — one per thread, since the composer blocks
  // while a turn is asking — and every entry is removed on arrival or error.
  const pendingCancels = useRef<Set<string>>(new Set());
  // Terminal ask events by askId, shared by the event layer (writer) and
  // beginAsk (reader) — see qaThread.ts rememberAskTerminal.
  const recentAskTerminals = useRef<Map<string, RecentAskTerminal>>(new Map());
  // Human reviews (the "reviewed" mark + note) keyed by report id, loaded per
  // project alongside reports. Absent key = neither mark nor note.
  const [reviews, setReviews] = useState<Record<string, Review>>({});
  const contentBodyRef = useRef<HTMLDivElement>(null);


  // Continues above the restored lines' keys: a counter restarting at 0 would
  // hand a fresh line a key a restored one already holds.
  const seq = useRef(restoredLog.nextKey);
  // Modules whose run() has been dispatched but hasn't yet come back as
  // run:queued (which sets `pending`). Bridges that async gap so a fast
  // double-click can't enqueue the same module twice; keyed by runKey and
  // cleared on the terminal event (or an enqueue failure). See run().
  const inFlight = useRef<Set<string>>(new Set());
  const projectIdRef = useRef(projectId);
  // Per-project UI prefs (read marks, pins, banner/guide dismissals): state,
  // load-on-switch, persistence and mutators live in useProjectPrefs.ts.
  const {
    readReports,
    setReadReports,
    pinned,
    staleDismissed,
    onboardDismissed,
    markRead,
    markUnread,
    markAllRead,
    togglePin,
    dismissStale,
    dismissOnboarding,
  } = useProjectPrefs(projectId, projectIdRef, reports);
  projectIdRef.current = projectId;
  const reportIdRef = useRef(reportId);
  reportIdRef.current = reportId;
  const projectsRef = useRef(projects);
  projectsRef.current = projects;
  // Pending confirmations, as a QUEUE rather than a slot. A slot silently drops
  // every request but the last, which is how a loop over N shadowed modules would
  // ask about one and quietly skip the rest (see runStarter in
  // useRunActions.tsx). Bulk callers should
  // still disclose ONCE — N dialogs in a row is a bad flow, not a good one — so
  // this is the safety net for a caller that forgets: it degrades to "asked
  // twice", never to "ran without asking".
  //
  // Separate from `overlay` on purpose: a confirmation legitimately stacks on top
  // of another modal, which is exactly why it must not be one of them.
  const [confirms, setConfirms] = useState<(ConfirmReq & { uid: number })[]>(
    [],
  );
  // A process-local id per request, so the dialog can be keyed by IDENTITY. Same
  // reasoning as QaDock's turn uids: keyed on queue depth instead, appending a
  // second confirmation would change the key of the one already on screen and
  // remount it mid-interaction, throwing away its focus.
  const confirmSeq = useRef(0);
  const askConfirm = useCallback(
    (c: ConfirmReq) => setConfirms((q) => [...q, { ...c, uid: ++confirmSeq.current }]),
    [],
  );
  // Dismiss the one being shown; any others queued behind it come forward.
  const dropConfirm = useCallback(() => setConfirms((q) => q.slice(1)), []);

  // pending/runStart/activity are stored globally keyed by project+module (so a
  // run stays attributed to its own project — see runState.ts). The sidebar,
  // dashboard, and run/cancel guards act on the CURRENT project only, so slice
  // to it here; the activity panel's counts stay global (below).
  const myPending = useMemo(
    () => projectSlice(pending, projectId),
    [pending, projectId],
  );
  const myRunStart = useMemo(
    () => projectSlice(runStart, projectId),
    [runStart, projectId],
  );
  const myRunTurns = useMemo(
    () => projectSlice(runTurns, projectId),
    [runTurns, projectId],
  );
  // module_id -> the park message, for THIS project's cards.
  // A LIST per module, not one entry: a restored park (from a previous
  // launch) is not in `pending`, so a restored park plus a fresh run of the
  // same module can both be parked at once — keyed by module alone, one would
  // silently shadow the other's Resume.
  const myParked = useMemo(() => {
    const out: Record<
      string,
      { runId: string; budget: number; message: string }[]
    > = {};
    for (const p of Object.values(parked)) {
      if (p.project_id !== projectId) continue;
      (out[p.module_id] ??= []).push({
        runId: p.run_id,
        budget: p.turn_budget ?? 0,
        message: p.event?.text ?? "parked — out of turns",
      });
    }
    return out;
  }, [parked, projectId]);

  const myActivity = useMemo(
    () => projectSlice(activity, projectId),
    [activity, projectId],
  );

  // Re-read the engine's spend total. Called after every terminal run/ask event
  // (each of which may have billed) and once at mount. Cheap — a mutex read and a
  // config field, no git and no filesystem — so it needs no debounce even when a
  // bulk regenerate lands N events at once.
  // Clearing the session total lifts a brake on paid work, so it asks first —
  // the same gate `runCategory`/`runStale` use. It is not destructive of data,
  // but it is the one control here whose whole effect is "let me spend more".
  const resetSpend = useCallback(() => {
    askConfirm({
      title: "Reset session spend?",
      danger: false,
      message:
        "The running total goes back to $0. The cap is measured against it, so any runs it was refusing become possible again. Nothing already spent is refunded — this only changes what the app will allow from here.",
      confirmLabel: "Reset total",
      onConfirm: () => {
        dropConfirm();
        ResetSessionSpend()
          .then(setSpend)
          .catch((e) => setNotice({ msg: `Couldn't reset: ${e}`, kind: "err" }));
      },
    });
  }, [askConfirm, dropConfirm]);

  // A project's display name by id, its id when unknown (a removed project's
  // late event). Read through the ref so the callback stays identity-stable
  // for the event layer, which subscribes once.
  const projectName = useCallback(
    (projId: string) =>
      projectsRef.current.find((p) => p.id === projId)?.name ?? projId,
    [],
  );
  const pushLog = useCallback(
    (
      kind: LogLine["kind"],
      projId: string,
      module: string,
      text: string,
      reportId?: string,
    ) => {
      const name = projectName(projId);
      // Key and timestamps taken BEFORE the updater: an updater must be pure
      // (StrictMode runs it twice), and a counter bumped inside one skipped a
      // key per line.
      const key = seq.current++;
      const now = new Date();
      setLog((l) => [
        ...trimLog(l, logLimitRef.current - 1),
        {
          key,
          time: now.toLocaleTimeString(),
          at: now.toISOString(),
          kind,
          project: name,
          projId,
          module,
          text,
          reportId,
        },
      ]);
    },
    [projectName],
  );
  // The debounced write of the activity log (declared after pushLog because a
  // refused write is reported THROUGH the log — once: the warning line itself
  // triggers another write, which may fail again, and must not cascade).
  // serializeLog bounds the copy in bytes (activityLog.ts), so a refusal here
  // means storage itself is unavailable, not that the log outgrew it.
  const logSaveWarned = useRef(false);
  useEffect(() => {
    const t = setTimeout(() => {
      if (save(ACTIVITY_LOG_PREF, serializeLog(log, logLimit))) return;
      if (logSaveWarned.current) return;
      logSaveWarned.current = true;
      pushLog("warn", "", "log", "the activity log could not be saved — it will not survive a relaunch (storage refused the write)");
    }, 500);
    return () => clearTimeout(t);
  }, [log, logLimit, pushLog]);

  // --- Q&A thread state (useQaThreads.ts: the reducer + the post-commit
  // persistence flush; the handlers live in useQaActions / useEngineEvents) ---
  // The thread map as of the latest render, for the event layer's read of a
  // turn's state (useEngineEvents' ask:done, askTurnState) — a ref, because
  // the handlers are subscribed once and outlive the render that created them.
  const qaThreadsRef = useRef<QaThreads>({});
  const { qaThreads, setQaThreads, commitQaThread } = useQaThreads({
    pushLog,
    setNotice,
  });
  qaThreadsRef.current = qaThreads;

  // --- the published-report pane (usePublishedDoc.ts: the team's committed
  // .clew/reports files as untrusted content, verified at their own commit) ---
  const {
    published,
    setPublished,
    publishedError,
    setPublishedError,
    openPublished,
    pubCites,
    pubCiteStatus,
    openPublishedReport,
    closePublished,
    resetPublished,
  } = usePublishedDoc({
    projectId,
    projectIdRef,
    reportId,
    setReportId,
    setError,
    setNotice,
    pushLog,
  });

  // One persistent scroller (.content-body) serves every report, published
  // doc, and the project home. useScrollMemory resets it at the identity
  // switch (a first open starts at the top) and, for a document reopened this
  // session, restores its offset once THAT document's body is ready — a
  // report's arrives async, and restoring against the previous body would
  // scroll the wrong thing. A pending find seed wins over the restore.
  // Published keys carry the project: two repositories can both publish
  // overview.md, and the file name alone would hand one the other's offset.
  // Report ids need no qualifier — a run id carries process entropy.
  const docKey = openPublished
    ? `pub:${projectId}:${openPublished.name}`
    : reportId
      ? `rep:${reportId}`
      : "";
  const docReady = openPublished
    ? true
    : !!report && report.meta.id === reportId && !reportLoading;
  const onContentScroll = useScrollMemory(
    contentBodyRef,
    docKey,
    docReady,
    !!findSeed,
  );

  // Shared by the module card and the activity panel's chips — the two
  // surfaces for the same parked run must not drift in error handling.
  const resumeParkedRun = useCallback(
    (runId: string) =>
      ResumeRun(runId).catch((e) => pushLog("error", "", "run", String(e))),
    [pushLog],
  );
  const cancelParkedRun = useCallback(
    (runId: string) =>
      CancelRun(runId).catch((e) => pushLog("error", "", "run", String(e))),
    [pushLog],
  );

  // Sync the usage-limit pause state once at mount; after that the queue:*
  // events keep it current. Missing it here would strand a reloaded frontend
  // showing an idle queue over a paused engine. Declared after pushLog (like
  // the two effects below) because pushLog is in its dep array. Failures log
  // rather than notice: the chips self-correct on the next queue/park event,
  // but a silent miss leaves nothing to diagnose a frontend that mounted
  // blind.
  useEffect(() => {
    QueueState()
      .then((q) => setQueuePaused(q.paused ? q : null))
      .catch((e) => pushLog("warn", "", "queue", `couldn't read queue state at mount: ${e}`));
    // Same job for the per-run park: a frontend mounting while a run waits at
    // the turn ceiling must show its chip, or the run is invisible until quit.
    ParkedRuns()
      .then((runs) => {
        if (!runs?.length) return;
        setParked(Object.fromEntries(runs.map((s) => [s.run_id, s])));
      })
      .catch((e) => pushLog("warn", "", "runs", `couldn't read parked runs at mount: ${e}`));
  }, [pushLog]);


  // Declared after pushLog on purpose: it reports failures through the log, so
  // pushLog appears in its dep array — which React evaluates during render,
  // where a `const` declared further down is still in its temporal dead zone.
  const refreshSpend = useCallback(() => {
    SessionSpend()
      .then(setSpend)
      // Degrade, but audibly — the same posture as the five refreshProject
      // calls. Swallowing this does NOT leave the figure missing, it leaves the
      // LAST one on screen: the readout silently stops advancing while runs
      // keep billing, which is the reassuring direction and precisely the drift
      // that makes this number come from the engine in the first place.
      // No project id: session usage spans every project, unlike the
      // refreshProject calls that log against the one they were reading.
      .catch((e) => pushLog("warn", "", "usage", `couldn't read session usage: ${e}`));
  }, [pushLog]);
  // Wrapped, never `useEffect(refreshSpend, …)`: React reads an effect's
  // return value as its cleanup, so a loader passed directly is one concise
  // arrow (returning its Promise) away from a runtime error on unmount. The
  // wrapper is the one convention for every load-on-mount effect.
  useEffect(() => {
    refreshSpend();
  }, [refreshSpend]);


  // --- theme & mode → <html data-*> + mermaid ---
  // (<html data-mac> is stamped in main.tsx, before the first render.)
  useEffect(() => {
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const apply = () => {
      const m = mode === "system" ? (mq.matches ? "light" : "dark") : mode;
      setResolvedMode(m);
      document.documentElement.dataset.mode = m;
      document.documentElement.dataset.theme = theme;
      applyMermaidMode(m);
    };
    apply();
    mq.addEventListener("change", apply);
    return () => mq.removeEventListener("change", apply);
  }, [mode, theme]);

  // --- macOS native fullscreen → <html data-fullscreen> ---
  // In fullscreen the traffic lights auto-hide, so the titlebar's reserved
  // left inset would sit empty. A native fullscreen transition resizes the
  // window, so re-query on resize and stamp the root for CSS to react to.
  useEffect(() => {
    const apply = () => {
      try {
        WindowIsFullscreen()
          .then((fs) => {
            const el = document.documentElement;
            if (fs && !("fullscreen" in el.dataset)) el.dataset.fullscreen = "true";
            else if (!fs && "fullscreen" in el.dataset) delete el.dataset.fullscreen;
          })
          .catch(() => {});
      } catch {
        // runtime absent (e.g. plain vite preview) — nothing to sync
      }
    };
    apply(); // initial state, immediately
    // Debounce: a drag-resize fires many events a second and each check is an
    // IPC round-trip, so re-query only once the window has settled.
    let timer: number | undefined;
    const onResize = () => {
      clearTimeout(timer);
      timer = window.setTimeout(apply, 150);
    };
    window.addEventListener("resize", onResize);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("resize", onResize);
    };
  }, []);

  // The agent roster feeds the card menu; logged on rejection like the other
  // degrading loads (the menu simply offers no alternative agent).
  useEffect(() => {
    GetSettings()
      .then((s) => {
        setAgents(s.agents ?? []);
        setDefaultAgent(s.default_agent);
      })
      .catch((e) =>
        pushLog("warn", "", "settings", `couldn't read the agent list: ${e}`),
      );
  }, [pushLog]);

  // Declared BEFORE the mount effect that calls it: the effect only runs after
  // the render body, so a later `const` would work, but a reader should not
  // have to prove that.
  const selectProject = (id: string) => {
    setProjectId(id);
    save("project", id);
    setError("");
  };

  // --- initial load ---
  useEffect(() => {
    Version()
      .then((v) => setVersion(v || "dev"))
      .catch(() => setVersion("dev"));
    ListProjects()
      .then((p) => {
        const list = p ?? [];
        setProjects(list);
        // The pure decision (startupProject.ts): the remembered project if the
        // registry still has it, else the first one, else none. Settled BEFORE
        // projectsLoaded flips, so the switch effect's first refresh runs
        // against an id the registry knows.
        const start = startupProject(projectIdRef.current, list);
        if (start !== projectIdRef.current) selectProject(start);
        setProjectsLoaded(true);
      })
      // Startup path: if the registry can't be read there is no project list to
      // fall back to, so say so rather than presenting an empty picker as if the
      // user had simply never added a repository. projectsLoaded stays false:
      // there is nothing to refresh against.
      .catch((e) => setError(`Couldn't load projects: ${e}`));
    // A mount-once load by design; selectProject is a plain closure over
    // setters, which the hooks lint accepts here without a directive.
  }, []);

  // Bumped on every project switch; each async per-project load captures it and
  // drops its result if another switch has happened since — so a slow load for
  // project A can't land in the UI after you've moved to B.
  const projectEpoch = useRef(0);

  // The per-project data layer (useProjectData.ts): refreshProject's seven-call
  // fan-out + its debounced sibling, and the project/repo mutations. State and
  // the switch orchestration (the epoch bump, the effect below) stay here.
  const {
    refreshProject,
    refreshProjectSoon,
    toggleModule,
    newModule,
    editModule,
    reloadModules,
    checkout,
    checkoutCommit,
    addProject,
    removeProject,
    relocateProject,
  } = useProjectData({
    projectId,
    projects,
    repo,
    projectEpoch,
    projectIdRef,
    setModules,
    setReports,
    setReadReports,
    setReviews,
    setPublished,
    setPublishedError,
    setRunHistory,
    setStale,
    setStaleError,
    setReportsError,
    setRepo,
    setProjects,
    setError,
    setNotice,
    pushLog,
    askConfirm,
    dropConfirm,
    selectProject,
    switchSideTab,
  });

  // Permanently delete one or more reports, then refresh; close the report
  // view if one of the deleted reports was open. Callers confirm first.
  // Every delete is awaited (allSettled), and the refresh ALWAYS runs: the
  // reports that did go must leave the list even when another one refused,
  // and the toast says how many did not. The open report closes only when
  // its own delete succeeded.
  const runDelete = useCallback(
    async (ids: string[]) => {
      const pid = projectIdRef.current;
      if (!pid || !ids.length) return;
      const results = await Promise.allSettled(ids.map((id) => DeleteReport(pid, id)));
      const deleted = ids.filter((_, i) => results[i].status === "fulfilled");
      const failed = results.filter((r): r is PromiseRejectedResult => r.status === "rejected");
      if (deleted.includes(reportIdRef.current)) setReportId("");
      refreshProject(pid);
      if (!failed.length) {
        setNotice({
          msg: ids.length === 1 ? "Report deleted." : `${ids.length} reports deleted.`,
          kind: "ok",
        });
      } else if (ids.length === 1) {
        setNotice({ msg: `Couldn't delete: ${failed[0].reason}`, kind: "err" });
      } else {
        setNotice({
          msg: `Couldn't delete ${failed.length} of ${ids.length} reports (${deleted.length} deleted): ${failed[0].reason}`,
          kind: "err",
        });
      }
    },
    [refreshProject],
  );
  // Save a report's human review (the "reviewed" mark and/or note). The backend
  // stamps reviewed_at and returns the authoritative review; a now-empty review
  // drops the key so marks disappear everywhere at once. Resolves true on a
  // successful save so callers can confirm (the note editor toasts + closes);
  // never rejects — a failure toasts here and resolves false.
  const setReview = useCallback(
    (reportId: string, reviewed: boolean, note: string): Promise<boolean> => {
      const pid = projectIdRef.current;
      if (!pid) return Promise.resolve(false);
      // Epoch-guarded like every other async writer into per-project state: a
      // switch mid-save must not land the old project's review in the new
      // project's map.
      const epoch = projectEpoch.current;
      return SetReview(pid, reportId, reviewed, note)
        .then((r) => {
          if (epoch !== projectEpoch.current) return true; // saved, but the view moved on
          setReviews((prev) => {
            const next = { ...prev };
            if (!r.reviewed && !(r.note ?? "").trim()) delete next[reportId];
            else next[reportId] = r;
            return next;
          });
          return true;
        })
        .catch((e) => {
          setNotice({ msg: `Couldn't save review: ${e}`, kind: "err" });
          return false;
        });
    },
    [],
  );
  const confirmDeleteReport = useCallback(
    (r: ReportMeta) => {
      askConfirm({
        title: "Delete report?",
        message: `"${r.title}" (${r.sha.slice(0, 7)}, ${new Date(
          r.created_at,
        ).toLocaleDateString()}) will be permanently deleted. This can't be undone.`,
        confirmLabel: "Delete",
        onConfirm: () => {
          dropConfirm();
          // Cannot reject: runDelete settles every delete (allSettled) and
          // reports through the notice.
          void runDelete([r.id]);
        },
      });
    },
    [runDelete, askConfirm, dropConfirm],
  );
  const confirmDeleteEarlier = useCallback(
    (latest: ReportMeta, earlier: ReportMeta[]) => {
      if (!earlier.length) return;
      askConfirm({
        title: "Delete earlier runs?",
        message: `${earlier.length} earlier run${
          earlier.length === 1 ? "" : "s"
        } of "${latest.title}" will be permanently deleted. The latest run is kept. This can't be undone.`,
        confirmLabel: `Delete ${earlier.length}`,
        onConfirm: () => {
          dropConfirm();
          // Cannot reject — see confirmDeleteReport.
          void runDelete(earlier.map((r) => r.id));
        },
      });
    },
    [runDelete, askConfirm, dropConfirm],
  );

  // set when opening a report that lives in another project: the
  // project switch clears reportId, so the open is deferred to here
  const pendingReportRef = useRef("");
  useEffect(() => {
    projectEpoch.current++; // invalidate any in-flight loads from the previous project
    const epoch = projectEpoch.current;
    // Modules too, and FIRST: startRun decides the provenance disclosure from
    // this list (runGate), and the engine resolves the spec per project — so
    // the previous project's list left in place would let a click land in the
    // window before ListModules answers (or forever, if it rejects) and run
    // THIS project's repo-supplied prompt behind the other project's badge.
    // Empty, the gate refuses unknown ids until the list has landed
    // (docs/invariants/01).
    setModules([]);
    setReports([]);
    setReportsError("");
    setRunHistory([]);
    setReviews({});
    setStale(null);
    setStaleError("");
    setRepo(null);
    setUnreadOnly(false);
    // Drop any modal that belonged to the project being left — its candidates,
    // its file list, its cited-file peek. Settings/palette/Help are app-level and
    // survive; see overlay.ts for why `params` matters most here.
    setOverlay(keptAcrossProjectSwitch)
    resetPublished();
    // A find seed belongs to the report it was set with (a palette hit, a
    // mention); left in place it would pre-fill the find bar of the first
    // report opened in the NEXT project and suppress that report's scroll
    // restore. Cross-project opens (pendingReportRef) never carry a seed.
    setFindSeed("");
    setReportId(pendingReportRef.current);
    pendingReportRef.current = "";
    // (Modules are loaded by the refreshProject call below — project-aware, and
    // reloaded on every refresh rather than only here, so a mid-session spec
    // edit can't leave a stale card in front of a changed prompt.)
    // The project-wide "ask the codebase" thread ("" key) is per-project: reset
    // it, then load any saved one for the new project.
    setQaThreads((t) => ({ ...t, "": [] }));
    // Guarded on projectId exactly like the refreshProject call below, and for a reason
    // the reset above does not share: the store REFUSES to build a path from an
    // empty id, so LoadProjectQA("") REJECTS. Unguarded and uncaught, that is an
    // unhandled promise rejection on every first launch — before any project is
    // added there is nothing to load, which is not an error worth reporting.
    // Both loads wait for the registry (projectsLoaded): before it has
    // answered, the saved id may name a project that no longer exists, and
    // every call here would reject "project not found" — one of them into the
    // red banner — for the moment it takes the mount path to correct it.
    if (projectId && projectsLoaded) {
      LoadProjectQA(projectId)
        .then((json) => {
          if (epoch !== projectEpoch.current || !json) return;
          // Validated and settled like a report's thread (parseSavedTurns):
          // a turn saved mid-ask comes back failed, never `asking`.
          setQaThreads((t) => ({ ...t, "": parseSavedTurns(json) }));
        })
        // Audible like the other degrading loads: losing a saved thread is
        // survivable, losing it silently is how you conclude you never asked.
        .catch((e) =>
          pushLog("warn", projectId, "qa", `couldn't load the saved thread: ${e}`),
        );
    }
    if (projectsLoaded) refreshProject(projectId);
  }, [projectId, projectsLoaded, refreshProject, pushLog, resetPublished, setQaThreads]);

  // --- report loading ---
  useEffect(() => {
    if (!reportId || !projectId) {
      setReport(null);
      setReportLoading(false);
      return;
    }
    // Guard against the switch race: changing project fires this with the new
    // projectId but the not-yet-cleared reportId, so ReadReport(newProject,
    // oldReport) is dispatched and rejects. The cleanup marks it superseded so
    // its result — success or "not found" — can't clobber state or re-raise an
    // error selectProject just cleared.
    let live = true;
    setReportLoading(true);
    ReadReport(projectId, reportId)
      .then((r) => live && setReport(r))
      .catch((e) => live && setError(String(e)))
      .finally(() => live && setReportLoading(false));
    return () => {
      live = false;
    };
  }, [reportId, projectId]);

  // runStart is set per module on run:started (NOT on enqueue) and cleared on
  // done/error — see the run event handlers in useEngineEvents.ts. So a module that's in
  // `pending` but not yet in `runStart` is queued (semaphore-blocked), which the
  // UI distinguishes from an actually-running one (honest "N running · M queued"
  // and a card elapsed timer that counts from real start, not from enqueue).
  // The per-second elapsed readout is a leaf component (components/Elapsed.tsx)
  // that owns its own interval, so no clock ticks in the shell.


  // --- engine & watcher events (useEngineEvents.ts: every EventsOn
  // subscription and the state each event patches, wired once) ---
  useEngineEvents({
    projectIdRef,
    inFlight,
    setPending,
    setRunStart,
    setRunTurns,
    setParked,
    setActivity,
    setToast,
    setError,
    setQaThreads,
    commitQaThread,
    recentAskTerminals,
    qaThreadsRef,
    setQueuePaused,
    projectName,
    pushLog,
    refreshSpend,
    refreshProjectSoon,
  });

  // --- Q&A actions (useQaActions.ts: ask/cancel/delete/export + the
  // per-report thread load; the streamed events land in useEngineEvents) ---
  const { askQuestion, askProject, cancelAsk, deleteQaTurn, exportAnswer } =
    useQaActions({
      projectId,
      reportId,
      qaThreads,
      setQaThreads,
      commitQaThread,
      pendingCancels,
      recentAskTerminals,
      setNotice,
      askConfirm,
      dropConfirm,
    });

  // Set by every USER action that opens a Q&A dock, consumed once by the dock
  // that mounts next (QaDock.takeFocus): the composer takes focus then, and not
  // on the keyed remount a report switch causes with the dock already open.
  const qaFocusOnce = useRef(false);
  const takeQaFocus = () => {
    const take = qaFocusOnce.current;
    qaFocusOnce.current = false;
    return take;
  };
  const openProjectAsk = () => {
    qaFocusOnce.current = true;
    setProjectAskOpen(true);
  };
  const toggleQa = () => {
    if (!qaOpen) qaFocusOnce.current = true;
    setQaOpen(!qaOpen);
  };

  // --- keyboard shortcuts (useShellShortcuts.ts; the ⌘F half is ReportView's) ---
  // Settings registers a close guard while mounted (a dirty draft, a save in
  // flight); the shortcuts that write the overlay slot go through it, so ⌘, ⌘K
  // and ⌘/ get the same discard prompt the ✕, Escape and the backdrop get.
  const closeGuardRef = useRef<(() => boolean) | null>(null);
  const registerCloseGuard = useCallback((g: (() => boolean) | null) => {
    closeGuardRef.current = g;
  }, []);
  const setOverlayGuarded: typeof setOverlay = (u) => {
    const g = closeGuardRef.current;
    if (g && !g()) return;
    setOverlay(u);
  };
  useShellShortcuts({
    setOverlay: setOverlayGuarded,
    toggleSidebar,
    togglePanel,
    switchSideTab,
    openProjectAsk: () => {
      if (projectIdRef.current) openProjectAsk();
    },
    // Whichever document is open: a published doc has no reportId, so
    // clearing the id alone left Escape inert on it.
    closeReport: () => {
      if (openPublished) closePublished();
      else setReportId("");
    },
    openProjectPicker: () => setPickerOpenRequest((n) => n + 1),
    // ⌘] / ⌘[: the next/previous report in the sidebar's current order; the
    // ends stop, and with nothing open ⌘] opens the first.
    nextReport: () => {
      const id = stepReport(reportOrder.current, reportId, 1);
      if (id) setReportId(id);
    },
    prevReport: () => {
      const id = stepReport(reportOrder.current, reportId, -1);
      if (id) setReportId(id);
    },
    zoomIn: () => setUiScalePref(stepUiScale(uiScale, 1)),
    zoomOut: () => setUiScalePref(stepUiScale(uiScale, -1)),
    zoomReset: () => setUiScalePref(100),
  });

  // Links inside agent content never navigate the bridge-holding webview:
  // decided by ORIGIN in linkPolicy.ts, enforced by useLinkGuard.ts
  // (docs/invariants/10).
  useLinkGuard(setNotice);


  const openReportAnywhere = (rid: string, projId: string) => {
    if (projId === projectIdRef.current) {
      setReportId(rid);
    } else {
      pendingReportRef.current = rid;
      selectProject(projId);
    }
  };
  const openFromLog = (l: LogLine) => {
    if (l.reportId && l.projId) openReportAnywhere(l.reportId, l.projId);
  };

  // Publish to the repo. Owned here rather than in ReportView because the
  // shell knows the published copies (`published`): when one exists at
  // ANOTHER commit it may be a teammate's, so overwriting it is confirmed
  // (primary style — a committed copy is recoverable through git, and the
  // report itself is untouched). Same commit, or no copy yet: write at once.
  const publishReport = (meta: ReportMeta) => {
    const shared = new Set(
      reports
        .filter((r) => r.report_id === meta.report_id)
        .map((r) => reportIdentity(r)),
    ).size;
    const status = publishStatusFor(meta, published, shared);
    const write = () =>
      PublishReport(meta.project_id, meta.id)
        .then((rel) => {
          setNotice({ msg: `Published to ${rel}`, kind: "ok" });
          refreshProjectSoon();
        })
        .catch((e) => setNotice({ msg: `Couldn't publish: ${e}`, kind: "err" }));
    if (status?.kind === "differs") {
      askConfirm({
        title: "Replace the published copy?",
        danger: false,
        message: `${status.published.path || `.clew/reports/${status.published.name}`} was published from commit ${status.published.sha.slice(0, 7)} — possibly by a teammate. Publishing replaces it with this report (from ${meta.sha.slice(0, 7)}). A committed copy stays recoverable through git.`,
        confirmLabel: "Replace",
        onConfirm: () => {
          dropConfirm();
          void write();
        },
      });
      return;
    }
    void write();
  };

  // toast auto-dismiss
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(null), 6000);
    return () => clearTimeout(t);
  }, [toast]);

  // notice (transient success/error message) auto-dismiss
  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(() => setNotice(null), 5000);
    return () => clearTimeout(t);
  }, [notice]);

  // --- actions. Starting a run lives in useRunActions.tsx (startRun is the
  // chokepoint every paid run passes through); what follows are the shell's
  // own: the source viewer, the handbook export, the first-run guide, ⌘K. ---

  // Clicking a file:line citation opens the in-app read-only source viewer at
  // that line — reliable across every editor — scoped to the commit the
  // citation belongs to (a report's own SHA, or HEAD for a Q&A answer) so the
  // line always matches what the citation meant. The viewer's "open in editor"
  // button falls back to openExternal (the current working-tree file). Stable
  // identities so they don't force <Markdown> (memoized) to re-render, which
  // would re-apply its innerHTML and collapse any active ⌘F find ranges.
  const openCode = useCallback((file: string, line: number, sha: string) => {
    setError("");
    setOverlay({ kind: "code", file, line, sha });
  }, []);
  // Q&A answers are verified against HEAD, so their citations view at HEAD ("").
  const openCodeHead = useCallback(
    (file: string, line: number) => openCode(file, line, ""),
    [openCode],
  );
  // Returns the promise so a MODAL caller (CodeViewer) can show the failure
  // inside itself — the app banner renders under the overlay. Non-modal callers
  // attach the banner themselves.
  const openExternal = useCallback(
    (file: string, line: number) => {
      setError("");
      return OpenPath(projectId, file, line);
    },
    [projectId],
  );

  // --- the onboarding handbook (useHandbookExport.ts) ---
  const { handbookCandidates, handbookBusy, openHandbook, exportHandbook } =
    useHandbookExport({
      projectId,
      projects,
      reports,
      modules,
      headSha: stale?.head_sha ?? "",
      setNotice,
      setOverlay,
      closeOverlayIf,
    });

  // The confirmation text for a bulk paid action: how many runs, that each is
  // paid, and how many of them run a prompt this repository supplied. No cost
  // estimate — agent, model and effort can change between runs, so a figure
  // from previous runs would read as a quote it cannot be (CLAUDE.md,
  // "Deliberate trade-offs").
  // --- guided first run (the "Start here" starter set) ---
  // The starter set is data, not hardcoded IDs: the enabled, param-free modules
  // in the "Start here" category (overview, tour, run/debug).
  const starterModules = useMemo(
    () =>
      modules.filter(
        (m) =>
          m.category === "Start here" &&
          m.enabled &&
          !(m.params ?? []).some((p) => p.required),
      ),
    [modules],
  );
  const starterSteps = useMemo<StarterStep[]>(
    () =>
      starterModules.map((m) => {
        const rep = reports
          .filter((r) => r.module_id === m.id)
          .sort((a, b) => (b.created_at || "").localeCompare(a.created_at || ""))[0];
        // Precedence: a live run, then a park (pending but nothing executing —
        // docs/invariants/14), then the report state, then the card's failure
        // marker for a module with no report whose newest run did not finish.
        const status: StarterStatus = myParked[m.id]?.length
          ? "parked"
          : myPending[m.id]
            ? "running"
            : rep
              ? readReports.has(rep.id)
                ? "read"
                : "ready"
              : lastRunMarks[m.id]
                ? "failed"
                : "pending";
        return {
          id: m.id,
          name: m.name,
          description: m.description,
          status,
          reportId: rep?.id,
          startedAt: myRunStart[m.id],
          failure: lastRunMarks[m.id],
        };
      }),
    [starterModules, reports, myPending, myParked, myRunStart, readReports, lastRunMarks],
  );
  // The guide is the home only for a project still in its first run
  // (guideVisibility.ts): never over a project with reports beyond the starter
  // set, and never again once every starter report has been read — that
  // completion is recorded in the same per-project pref a dismissal uses, so a
  // later regeneration (an unread new run) cannot bring the guide back.
  // Never over an unreadable store: an empty list there is unknown, not "first
  // run", and the guide would offer to generate a set that may already exist.
  const showGuide =
    !reportsError &&
    shouldShowGuide({
      dismissed: onboardDismissed,
      steps: starterSteps,
      reportModuleIds: reports.map((r) => r.module_id),
    });
  useEffect(() => {
    if (!onboardDismissed && guideCompleted(starterSteps)) dismissOnboarding();
  }, [onboardDismissed, starterSteps, dismissOnboarding]);

  // Every run-starting action, with startRun as the single chokepoint
  // (useRunActions.tsx). After the starter memos because runStarter reads
  const {
    lastParams,
    recentParams,
    startRun,
    run,
    runFromForm,
    dryRun,
    reviewBranch,
    reviewWorktree,
    runOnFile,
    runOnFileById,
    explainFile,
    regenerate,
    runCategory,
    runStale,
    runStarter,
    cancel,
    digest,
    driftFrom,
  } = useRunActions({
    projectId,
    modules,
    reports,
    pending,
    myPending,
    inFlight,
    starterModules,
    setError,
    setOverlay,
    askConfirm,
    dropConfirm,
    pushLog,
  });

  // Opening any report (from the guide, sidebar, sibling tabs, or anywhere)
  // marks it read — the id is the specific run, so a regenerated report goes
  // back to unread until it's opened again. markRead's identity is stable
  // across a project switch (useProjectPrefs reads the project from the ref),
  // so this does not refire on the switch with the not-yet-cleared reportId.
  // Marking unread while the report stays open sticks for the same reason:
  // this effect is keyed on [reportId] and does not refire.
  useEffect(() => {
    if (reportId) markRead(reportId);
  }, [reportId, markRead]);


  // --- command palette (⌘K) ---
  // With no project open there is nothing to search — and the store refuses
  // an empty project id, which the palette would render as a failed search.
  const runSearch = useCallback(
    (q: string): Promise<SearchResult> =>
      projectId
        ? SearchReports(projectId, q)
        : Promise.resolve({ hits: [], partial: false }),
    [projectId],
  );
  const openHit = (hit: SearchHit, query: string) => {
    setReportId(hit.report_id);
    setFindSeed(query);
  };
  // The palette's contents live in a pure, tested builder (commands.ts): which
  // commands exist when is a real rule ("Review a branch…" needs a second
  // branch, the digest needs unseen commits), and as imperative push calls
  // in this component's scope it would be untestable.
  //
  // Deliberately NOT memoized: half these actions are plain functions rebuilt
  // each render, so a useMemo here would demand eight new useCallbacks to be
  // honest about its deps — and buy nothing: the array is cheap to rebuild and
  // CommandPalette only mounts while the palette is open.
  const commands = buildCommands({
      sidebarOpen,
      panelOpen,
      projectId,
      branchCount: repo?.branches?.length ?? 0,
      behind: stale?.behind ?? 0,
      toggleSidebar,
      togglePanel,
      goToTab: switchSideTab,
      addProject,
      switchProject: () => setPickerOpenRequest((n) => n + 1),
      openSettings: () => setOverlay({ kind: "settings" }),
      openGuide: () => setOverlay({ kind: "help", tab: "guide" }),
      openShortcuts: () => setOverlay({ kind: "help", tab: "shortcuts" }),
      askCodebase: openProjectAsk,
      reviewWorktree,
      newModule,
      validateModules: () => setOverlay({ kind: "moduleCheck" }),
      reloadModules,
      openUsage: () => setOverlay({ kind: "usage" }),
      runHistory: () => setOverlay({ kind: "runs" }),
      reviewBranch: () => setOverlay({ kind: "review" }),
      explainFile: () =>
        setOverlay({
          kind: "filePick",
          label: "Explain a file",
          hint: "Pick a tracked file — a deep dive traces its role, key types and functions, edges, and where you'd change it.",
          pick: { kind: "explain" },
        }),
      fileMentions: () => setOverlay({ kind: "fileMentions" }),
    digest,
    hasReports: reports.length > 0,
    exportHandbook: openHandbook,
  });

  // running / queued / parked are three different truths (runState.runCounts):
  // executing, waiting for a slot, and waiting for the USER — the park exists
  // to say "nothing is happening until you click", so it must not be counted
  // as either of the others.
  const {
    running,
    queued,
    parked: parkedCount,
  } = runCounts(
    pending,
    runStart,
    Object.values(parked).map((p) => runKey(p.project_id, p.module_id)),
  );


  return (
    <div id="shell">
      <Header
        projects={projects}
        projectId={projectId}
        onSelectProject={selectProject}
        onAddProject={addProject}
        onRemoveProject={removeProject}
        onRelocateProject={relocateProject}
        pickerOpenRequest={pickerOpenRequest}
        sidebarOpen={sidebarOpen}
        onToggleSidebar={toggleSidebar}
        onOpenPalette={() => setOverlay({ kind: "palette" })}
        onOpenAsk={projectId ? openProjectAsk : undefined}
        onOpenHelp={() => setOverlay({ kind: "help", tab: "guide" })}
        onOpenSettings={() => setOverlay({ kind: "settings" })}
        onOpenAbout={() => setOverlay({ kind: "settings", tab: "about" })}
      />

      <div className="workspace">
        {sidebarOpen && projectId && (
          <Sidebar
            modules={modules}
            reports={reports}
            reportsError={reportsError}
            showCost={showCost}
            pending={myPending}
            runStart={myRunStart}
            runTurns={myRunTurns}
            parkedMods={myParked}
            onResumeParked={resumeParkedRun}
            onCancelParked={cancelParkedRun}
            headSHA={stale?.head_sha ?? ""}
            repo={repo}
            activeReportId={reportId}
            staleSHAs={stale?.stale_shas ?? NO_STALE_SHAS}
            activity={myActivity}
            tab={sideTab}
            onTab={switchSideTab}
            onRun={run}
            onCancel={cancel}
            onRunCategory={runCategory}
            onToggleModule={toggleModule}
            onViewPrompt={(m) => setOverlay({ kind: "prompt", module: m })}
            onEditModule={editModule}
            onReportOrder={onReportOrder}
            canPickAgent={agents.length > 1}
            onGenerateWith={(m) => setOverlay({ kind: "generateWith", module: m })}
            onDryRun={dryRun}
            lastRunMarks={lastRunMarks}
            onOpenReport={setReportId}
            onCheckout={checkout}
            onCheckoutCommit={checkoutCommit}
            onReviewBranch={() => setOverlay({ kind: "review" })}
            onPickFile={(m) =>
              setOverlay({
                kind: "filePick",
                label: `${m.name} on a file`,
                // The param's human label, not its TOML name: the form the
                // needsForm path opens says the same words, and "topic" is a
                // spec detail the picker's user never typed.
                hint: `Pick a tracked file — it fills “${
                  m.params?.find((p) => p.name === m.file_param)?.label ||
                  m.file_param
                }”.`,
                pick: { kind: "module", moduleId: m.id },
              })
            }
            readReports={readReports}
            reviews={reviews}
            pinned={pinned}
            onTogglePin={togglePin}
            unreadOnly={unreadOnly}
            onUnreadOnly={setUnreadOnly}
            onMarkAllRead={markAllRead}
            onDeleteReport={confirmDeleteReport}
            onDeleteEarlierRuns={confirmDeleteEarlier}
            published={published}
            publishedError={publishedError}
            activePublished={openPublished?.name ?? ""}
            onOpenPublished={openPublishedReport}
          />
        )}

        <main className="content">
          {(error || ((stale || staleError) && projects.length > 0)) && (
            <div className="content-top">
              {error && (
                // role="alert" (assertive, not polite): this is a failure the
                // user did not ask about, and in an app whose whole premise is
                // honest disclosure it is the last thing that should arrive
                // silently. The banner stays click-to-dismiss for the mouse; the
                // button is what makes that reachable from a keyboard or a
                // screen reader, which a bare clickable <p> never was.
                <p
                  className="error"
                  role="alert"
                  title="Click to dismiss"
                  onClick={() => setError("")}
                >
                  <span>{error}</span>
                  <button
                    className="msg-dismiss"
                    aria-label="Dismiss error"
                    onClick={(e) => {
                      e.stopPropagation();
                      setError("");
                    }}
                  >
                    <X size={14} />
                  </button>
                </p>
              )}
              {projects.length > 0 &&
                (stale
                  ? !isStaleDismissed(stale, staleDismissed) &&
                    // "No reports yet" is the quiet line for a store that
                    // answered empty — not for one that could not be read;
                    // the dashboard's notice covers that case.
                    !(reportsError && !stale.latest_sha)
                  : !!staleError) && (
                  <StaleBanner
                    stale={stale}
                    error={staleError}
                    onDigest={digest}
                    onDismiss={() => stale && dismissStale(stale)}
                  />
                )}
            </div>
          )}
          <div
            className="content-body"
            ref={contentBodyRef}
            onScroll={onContentScroll}
            // Programmatically focusable (not in the tab order): the find bar
            // hands focus back here when it closes, so the arrow keys keep
            // scrolling the document instead of falling to <body>.
            tabIndex={-1}
          >
          {!projects.length ? (
            <div className="empty">
              <p>No projects yet.</p>
              <p className="muted">
                Add a git repository, then run any module from the sidebar —
                nothing runs without you asking.
              </p>
              <p>
                <button className="primary" onClick={addProject}>
                  Add repository
                </button>
              </p>
            </div>
          ) : openPublished ? (
            // The document pane's own boundary (DocumentBoundary): a report
            // or published doc that fails to render takes down only itself.
            // Reset on docKey, Close clears the open document.
            <DocumentBoundary
              resetKey={docKey}
              subject="document"
              onClose={closePublished}
              onLog={(msg) => pushLog("error", projectId, "render", msg)}
            >
            <PublishedView
              report={openPublished}
              readable={readable}
              onReadable={setReadablePref}
              modeKey={resolvedMode}
              cites={pubCites}
              citeStatus={pubCites?.sha_known ? pubCiteStatus : undefined}
              onOpenCitation={
                pubCites?.sha_known
                  ? (file, line) =>
                      openCode(file, line, openPublished.sha)
                  : undefined
              }
              onClose={closePublished}
              onOpenInEditor={(path) =>
                openExternal(path, 0).catch((e) => setError(String(e)))
              }
              onReveal={() =>
                RevealPublished(projectId, openPublished.name).catch((e) =>
                  setNotice({ msg: `Couldn't reveal: ${e}`, kind: "err" }),
                )
              }
              // The loop back: the module the header names, if this build has
              // it. A repo module (.clew/modules) is fine too — startRun's
              // shadow gate discloses it like any other run.
              regenerate={(() => {
                if (!openPublished.provenance_ok) return undefined;
                const mod = modules.find((x) => x.id === openPublished.module_id);
                if (!mod) return undefined;
                return {
                  label: `Generate “${mod.name}” locally`,
                  title:
                    "Run the module this document came from, at HEAD — a paid agent run. The result is a local report; the repository file is untouched until you publish again.",
                  onRun: () => regenerate(mod.id),
                };
              })()}
              onNotice={(msg, kind) => setNotice({ msg, kind })}
              onLog={(msg) => pushLog("warn", projectId, "render", msg)}
            />
            </DocumentBoundary>
          ) : report ? (
            <DocumentBoundary
              resetKey={docKey}
              subject="document"
              onClose={() => setReportId("")}
              onLog={(msg) => pushLog("error", report.meta.project_id, "render", msg)}
            >
            <ReportView
              report={report}
              showCost={showCost}
              vintage={(stale?.stale_shas ?? []).includes(report.meta.sha)}
              history={reports.filter(
                (r) => reportIdentity(r) === reportIdentity(report.meta),
              )}
              siblings={reports.filter(
                (r) => !!report.meta.run_id && r.run_id === report.meta.run_id,
              )}
              onOpenReport={setReportId}
              review={reviews[report.meta.id] ?? EMPTY_REVIEW}
              onSetReview={(reviewed, note) =>
                setReview(report.meta.id, reviewed, note)
              }
              findSeed={findSeed}
              onFindSeedUsed={() => setFindSeed("")}
              readable={readable}
              onReadable={setReadablePref}
              onClose={() => setReportId("")}
              onDelete={confirmDeleteReport}
              onRegenerate={regenerate}
              onPublish={publishReport}
              onMarkUnread={() => markUnread(report.meta)}
              pinned={pinned.has(reportIdentity(report.meta))}
              onTogglePin={() => togglePin(report.meta)}
              // "Check drift from this baseline": the modules that baseline on
              // the OPEN report's module, offered only when this report's run
              // is selectable (run_id names the run the baseline pins).
              baselineActions={
                report.meta.run_id
                  ? baselineConsumers(modules, report.meta.module_id).map(
                      (c) => ({
                        label: `${c.name} from this baseline`,
                        onRun: () => driftFrom(c.id, report.meta.run_id ?? ""),
                      }),
                    )
                  : []
              }
              onOpenCode={openCode}
              onNotice={(msg, kind) => setNotice({ msg, kind })}
              onLog={(msg) => pushLog("warn", report.meta.project_id, "verify", msg)}
              qaOpen={qaOpen}
              onToggleQa={toggleQa}
              modeKey={resolvedMode}
            />
            </DocumentBoundary>
          ) : reportLoading ? (
            <div className="report-loading">
              <span className="spinner" />
              <span className="muted small-text">Loading report…</span>
            </div>
          ) : (
            // The project home.
            <div className="overview">
              {showGuide ? (
                <FirstRunGuide
                  steps={starterSteps}
                  onGenerate={runStarter}
                  onOpen={setReportId}
                  onCancel={(id) => {
                    const m = modules.find((x) => x.id === id);
                    if (m) cancel(m);
                  }}
                  onDismiss={dismissOnboarding}
                />
              ) : (
                <HealthDashboard
                  modules={modules}
                  reports={reports}
                  reportsError={reportsError}
                  onRetry={() => refreshProject(projectId)}
                  showCost={showCost}
                  // null = unknown (the check failed or has not answered):
                  // the dashboard must not read "didn't look" as "current".
                  staleShas={stale ? (stale.stale_shas ?? NO_STALE_SHAS) : null}
                  unverifiedShas={stale?.unverified_shas ?? NO_STALE_SHAS}
                  behind={stale?.behind ?? 0}
                  readReports={readReports}
                  pending={myPending}
                  parked={myParked}
                  onOpen={setReportId}
                  onRun={regenerate}
                  onCancel={cancel}
                  onResumeParked={resumeParkedRun}
                  onCancelParked={cancelParkedRun}
                  onRunStale={runStale}
                  onExportHandbook={openHandbook}
                />
              )}
            </div>
          )}
          </div>
          {projectAskOpen ? (
            // Keyed per thread: the two branches share one JSX position, so
            // without keys React reuses the mounted instance across a thread
            // switch — leaking the composer draft, scroll offset, and the
            // at-bottom sample from the previous thread into the new one.
            // Each dock renders agent answers, so it sits in its own
            // DocumentBoundary like the document pane; Close closes the dock.
            <DocumentBoundary
              resetKey="qa:project"
              subject="thread"
              onClose={() => setProjectAskOpen(false)}
              onLog={(msg) => pushLog("error", projectId, "qa", msg)}
            >
            <QaDock
              showCost={showCost}
              key="qa:project"
              threadKey=""
              takeFocus={takeQaFocus}
              turns={qaThreads[""] ?? []}
              onAsk={askProject}
              onCancel={cancelAsk}
              onExportAnswer={exportAnswer}
              onDeleteTurn={(uid) => deleteQaTurn("", uid)}
              onOpenCitation={openCodeHead}
              onNotice={(msg, kind) => setNotice({ msg, kind })}
              onClose={() => setProjectAskOpen(false)}
              title="Ask the codebase"
              placeholder="Ask anything about this codebase…"
              emptyText="Ask anything — answered read-only from all of this project's reports and the repository. Follow-ups keep the thread, so you can build on the last answer. Each question is a paid agent call."
            />
            </DocumentBoundary>
          ) : report && qaOpen ? (
            <DocumentBoundary
              resetKey={`qa:${reportId}`}
              subject="thread"
              onClose={() => setQaOpen(false)}
              onLog={(msg) => pushLog("error", projectId, "qa", msg)}
            >
            <QaDock
              showCost={showCost}
              key={`qa:${reportId}`}
              threadKey={reportId}
              takeFocus={takeQaFocus}
              turns={qaThreads[reportId] ?? []}
              onAsk={askQuestion}
              onCancel={cancelAsk}
              onExportAnswer={exportAnswer}
              onDeleteTurn={(uid) => deleteQaTurn(reportId, uid)}
              onOpenCitation={openCodeHead}
              onNotice={(msg, kind) => setNotice({ msg, kind })}
              onClose={() => setQaOpen(false)}
            />
            </DocumentBoundary>
          ) : null}
        </main>
      </div>

      <BottomPanel
        lines={log}
        showCost={showCost}
        running={running}
        queued={queued}
        parkedCount={parkedCount}
        spend={spend}
        onResetSpend={resetSpend}
        onOpenUsage={() => setOverlay({ kind: "usage" })}
        onOpenHistory={() => setOverlay({ kind: "runs" })}
        queuePaused={queuePaused}
        // Logged like onResumeRun below: a failed queue resume leaves the
        // paused chip up, and with nothing in the activity log the only
        // "diagnostic" is clicking again.
        onResume={() =>
          ResumeQueue().catch((e) =>
            pushLog("error", "", "queue", `couldn't resume the queue: ${e}`),
          )
        }
        // Chip labels carry the project name when the parked run belongs to a
        // project other than the open one — "overview parked" is ambiguous
        // when every project has an overview module.
        parked={Object.values(parked).map((s) => ({
          runId: s.run_id,
          label:
            (s.project_id !== projectId
              ? (projects.find((pr) => pr.id === s.project_id)?.name ??
                  s.project_id) + " · "
              : "") + s.module_id,
          budget: s.turn_budget ?? 0,
          message: s.event?.text ?? "ran out of turns",
        }))}
        onResumeRun={resumeParkedRun}
        onCancelRun={cancelParkedRun}
        open={panelOpen}
        onToggle={togglePanel}
        onClear={() => setLog([])}
        onOpenReport={openFromLog}
      />


      {toast && (
        // Polite: a report finishing is informational, so it waits for a pause
        // rather than cutting in on whatever is being read.
        <div className="toast" role="status" onClick={() => setToast(null)}>
          <span>{toast.label}</span>
          <button
            className="link"
            onClick={(e) => {
              e.stopPropagation();
              openReportAnywhere(toast.reportId, toast.projId);
              setToast(null);
            }}
          >
            Open
          </button>
          <button
            className="msg-dismiss"
            aria-label="Dismiss notification"
            onClick={(e) => {
              e.stopPropagation();
              setToast(null);
            }}
          >
            <X size={14} />
          </button>
        </div>
      )}

      {notice && (
        <div
          className={`toast${notice.kind === "err" ? " toast-err" : ""}`}
          // A failed export interrupts; a successful one waits its turn. Same
          // split the styling already makes, carried into the live region.
          role={notice.kind === "err" ? "alert" : "status"}
          onClick={() => setNotice(null)}
        >
          <span>{notice.msg}</span>
          <button
            className="msg-dismiss"
            aria-label="Dismiss notification"
            onClick={(e) => {
              e.stopPropagation();
              setNotice(null);
            }}
          >
            <X size={14} />
          </button>
        </div>
      )}

      {/* The modal layer: one Overlay union member at a time, plus the
          confirmation queue on top (components/OverlayHost.tsx). */}
      <OverlayHost
        overlay={overlay}
        projectId={projectId}
        projects={projects}
        openReportAnywhere={openReportAnywhere}
        repo={repo}
        reports={reports}
        version={version}
        closeOverlay={closeOverlay}
        closeOverlayIf={closeOverlayIf}
        setOverlay={setOverlay}
        lastParams={lastParams}
        recentParams={recentParams}
        runFromForm={runFromForm}
        explainFile={explainFile}
        runOnFileById={runOnFileById}
        agents={agents}
        defaultAgent={defaultAgent}
        // Picking the default is an ordinary run: no reserved option, no
        // "running with" log line.
        onGenerateWith={(m, id) => run(m, {}, false, id === defaultAgent ? "" : id)}
        mode={mode}
        theme={theme}
        readable={readable}
        onReadable={setReadablePref}
        uiScale={uiScale}
        onUiScale={setUiScalePref}
        showCost={showCost}
        onShowCost={setShowCostPref}
        logLimit={logLimit}
        onLogLimit={setLogLimitPref}
        registerCloseGuard={registerCloseGuard}
        reloadModules={reloadModules}
        staleShas={stale ? (stale.stale_shas ?? NO_STALE_SHAS) : null}
        onSettingsSaved={(s) => {
          setAgents(s.agents ?? []);
          setDefaultAgent(s.default_agent);
        }}
        onMode={(m) => {
          setMode(m);
          save("mode", m);
        }}
        onTheme={(t) => {
          setTheme(t);
          save("theme", t);
        }}
        commands={commands}
        onOpenReport={setReportId}
        runSearch={runSearch}
        openHit={openHit}
        reviewBranch={reviewBranch}
        onOpenMention={(rid, cite) => {
          setReportId(rid);
          setFindSeed(cite);
        }}
        handbookCandidates={handbookCandidates}
        handbookBusy={handbookBusy}
        exportHandbook={exportHandbook}
        confirms={confirms}
        dropConfirm={dropConfirm}
        openExternal={openExternal}
        editModule={editModule}
      />
    </div>
  );
}
