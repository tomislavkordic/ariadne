// The shell's per-project data layer: refreshProject (the seven-call fan-out
// every project view hangs off), its debounced sibling for event-driven
// callers, and the project/repo mutations (add/remove/checkout, module
// visibility, custom-module scaffolding). App owns the state and the
// project-switch orchestration (selectProject, the switch effect, the epoch
// bump) — this hook receives the setters and the two shared refs and returns
// the handlers.
import { useCallback, useEffect, useRef } from "react";
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import {
  AddProject,
  CheckoutRef,
  CreateModuleTemplate,
  EditModule,
  ListModules,
  ReloadModules,
  ListProjects,
  ListPublishedReports,
  ListReports,
  ListReviews,
  ProjectStaleness,
  RelocateProject,
  RemoveProject,
  RepoExplorer,
  RunHistory,
  SetModuleEnabled,
} from "./api";
import { forgetProjectPrefs, load, save } from "./prefs";
import { MOD } from "./platform";
import type { ConfirmReq } from "./overlay";
import type {
  ModuleSpec,
  ProjectInfo,
  PublishedReport,
  RepoInfo,
  ReportMeta,
  Review,
  RunRecord,
  Staleness,
} from "./types";

export interface ProjectDataDeps {
  projectId: string;
  projects: ProjectInfo[];
  repo: RepoInfo | null;
  // Bumped by App's selectProject on every switch; each async load here
  // captures it and drops its result if another switch happened since.
  projectEpoch: MutableRefObject<number>;
  projectIdRef: MutableRefObject<string>;
  setModules: Dispatch<SetStateAction<ModuleSpec[]>>;
  setReports: Dispatch<SetStateAction<ReportMeta[]>>;
  setReadReports: Dispatch<SetStateAction<Set<string>>>;
  setReviews: Dispatch<SetStateAction<Record<string, Review>>>;
  setPublished: Dispatch<SetStateAction<PublishedReport[]>>;
  // A failed listing keeps the last good list and records why; never an empty
  // list, which the open doc's reconcile would read as "no longer published".
  setPublishedError: Dispatch<SetStateAction<string>>;
  // This project's recorded runs (newest first) — behind the card's
  // "last run failed" marker; the dialog loads its own, wider view.
  setRunHistory: Dispatch<SetStateAction<RunRecord[]>>;
  setStale: Dispatch<SetStateAction<Staleness | null>>;
  // Why the staleness check has no answer ("" when it does): the banner
  // renders an "unverified" line from it instead of nothing.
  setStaleError: Dispatch<SetStateAction<string>>;
  // Why the report listing has no answer ("" when it does). An unreadable
  // store must not render as "No reports yet" — the sidebar, the dashboard and
  // the guide all read this (docs/invariants/18).
  setReportsError: Dispatch<SetStateAction<string>>;
  setRepo: Dispatch<SetStateAction<RepoInfo | null>>;
  setProjects: Dispatch<SetStateAction<ProjectInfo[]>>;
  setError: Dispatch<SetStateAction<string>>;
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >;
  pushLog: (
    kind: "info" | "event" | "done" | "warn" | "error",
    projectId: string,
    moduleId: string,
    line: string,
    reportId?: string,
  ) => void;
  askConfirm: (c: ConfirmReq) => void;
  dropConfirm: () => void;
  selectProject: (id: string) => void;
  switchSideTab: (t: "modules" | "reports" | "repository") => void;
}

// How many recorded runs the card marker's history fetch asks for. The marker
// needs only each module's NEWEST run (failedRunMarks), and 200 covers every
// module several times over; the dialog loads its own, wider view.
const RUN_HISTORY_WINDOW = 200;

export function useProjectData({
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
}: ProjectDataDeps) {
  // --- per-project refresh ---
  // Every refresh supersedes the previous one for the same data, so a result
  // is applied only if no NEWER refresh has started since (refreshSeq: the
  // immediate switch refresh and a debounced event refresh run under one
  // epoch, and a slower earlier ListReports landing after a faster later one
  // would otherwise put an older snapshot back on screen until the next
  // event). The epoch check stays alongside it for the one case the sequence
  // cannot see: a switch to NO project (the last one removed) resets the state
  // without starting a refresh, and an in-flight load must not refill it.
  const refreshSeq = useRef(0);
  const refreshProject = useCallback(
    (id: string) => {
      if (!id) return;
      const epoch = projectEpoch.current;
      const seq = ++refreshSeq.current;
      const fresh = () => epoch === projectEpoch.current && seq === refreshSeq.current;
      // Modules are project-aware (a repo's .clew/modules overlays built-ins +
      // global), and the ENGINE re-reads them per run via GetFor. Loading them
      // only on project switch would let a mid-session edit to a repo's spec run
      // the new prompt behind a card still showing the stale name, description
      // and provenance badge — the one place this app must not be out of date, since
      // that badge is what discloses whose prompt is about to run. Cheap: a glob
      // plus a few small TOML reads, no git.
      ListModules(id)
        .then((m) => fresh() && setModules(m ?? []))
        .catch((e) => pushLog("warn", id, "modules", `couldn't list modules: ${e}`));
      // Every call here needs a rejection handler, ListReports included: Store.List
      // reports an unreadable reports directory as an error rather than fabricating
      // "no reports", so an unhandled rejection would leave the previous project's
      // list on screen with nothing said.
      ListReports(id)
        .then((r) => {
          if (!fresh()) return;
          const list = r ?? [];
          setReports(list);
          setReportsError("");
          // Prune read marks whose report no longer exists — retention and manual
          // delete remove reports, but read marks were only ever added (see
          // markRead). Skip when the list is empty so a transient refresh can't wipe
          // the set. `fresh()` guarantees `id` is the loaded project.
          if (list.length) {
            const ids = new Set(list.map((x) => x.id));
            // Pure updater: persistence is useProjectPrefs' effect, keyed on
            // the state, so nothing here writes to storage.
            setReadReports((prev) => {
              if (![...prev].some((rid) => !ids.has(rid))) return prev;
              return new Set([...prev].filter((rid) => ids.has(rid)));
            });
          }
        })
        .catch((e) => {
          if (!fresh()) return;
          // Do NOT fall back to an empty list here: "no reports" is exactly the
          // wrong thing to render when the store could not be read, since the
          // dashboard would then offer to regenerate all of them. Say so instead
          // and leave what is on screen alone — and, because the project switch
          // has ALREADY emptied the list by the time this lands, record the
          // failure as state too: the dashboard, the sidebar's Reports tab and
          // the first-run guide render "couldn't be read" from it rather than
          // an empty knowledge base.
          setError(`Couldn't read stored reports: ${e}`);
          setReportsError(String(e));
        });
      // These degrade to an empty/absent view rather than an error banner — a lost
      // review mark or an empty git tab is survivable, unlike a fabricated "no
      // reports" (see ListReports above). But degrading is not the same as going
      // quiet: every silent degradation in this app records itself in clew.log,
      // and some of these are real refusals worth reading — ListPublishedReports
      // errors when .clew/reports is a symlink escaping the repo, which would
      // otherwise just make the team's reports section vanish with no explanation
      // anywhere.
      ListReviews(id)
        .then((m) => fresh() && setReviews(m ?? {}))
        .catch((e) => {
          pushLog("warn", id, "reviews", `couldn't load review marks: ${e}`);
          if (fresh()) setReviews({});
        });
      // Published reports live in the repo, so a checkout or pull changes them —
      // reload whenever the project refreshes rather than caching per project.
      ListPublishedReports(id)
        .then((l) => {
          if (!fresh()) return;
          setPublished(l ?? []);
          setPublishedError("");
        })
        .catch((e) => {
          pushLog("warn", id, "published", `couldn't read published reports: ${e}`);
          // Keep the last good list (the switch has already emptied it for a
          // NEW project) and say the listing failed: a failure is not "no
          // longer published" (invariant 12).
          if (fresh()) setPublishedError(String(e));
        });
      ProjectStaleness(id)
        .then((s) => {
          if (!fresh()) return;
          setStale(s);
          setStaleError("");
        })
        .catch((e) => {
          // A vanished banner reads as "you are up to date" — the most
          // reassuring possible rendering of "we have no idea". The failure is
          // kept as state so the banner slot says "unverified" (StaleBanner),
          // and logged so it is diagnosable.
          pushLog("warn", id, "staleness", `couldn't compute staleness: ${e}`);
          if (fresh()) {
            setStale(null);
            setStaleError(String(e));
          }
        });
      // The run history is a file read, no git. Refreshed with the rest so a
      // failure that just landed shows on its card without a relaunch.
      RunHistory(id, RUN_HISTORY_WINDOW)
        .then((h) => fresh() && setRunHistory(h.records ?? []))
        .catch((e) => pushLog("warn", id, "runs", `couldn't read the run history: ${e}`));
      RepoExplorer(id)
        .then((r) => fresh() && setRepo(r))
        .catch((e) => {
          pushLog("warn", id, "git", `couldn't read the repository: ${e}`);
          if (fresh()) setRepo(null);
        });
    },
    [
      projectEpoch,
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
      setError,
      pushLog,
    ],
  );

  // refreshProject fans out to seven backend calls, and two of them spend a git
  // subprocess per DISTINCT commit SHA: ProjectStaleness walks every stored
  // report's SHA, ListPublishedReports every published one. That is fine once;
  // it is not fine in a burst, and two callers burst by nature — a bulk
  // "Regenerate stale (N)" emits a run:done per module as each lands, and the
  // head watcher polls every 5s, so a rebase or a run of commits fires
  // repeatedly. Those two go through a trailing debounce and coalesce.
  //
  // User-initiated refreshes (project switch, delete, checkout) still call
  // refreshProject directly — there the latency IS the feedback.
  //
  // The pending call re-reads projectIdRef when it fires rather than closing
  // over an id, so a refresh queued just before a project switch resolves to the
  // project you actually landed on instead of spending the calls on the old one.
  const refreshTimer = useRef<number | undefined>(undefined);
  const refreshProjectSoon = useCallback(() => {
    clearTimeout(refreshTimer.current);
    refreshTimer.current = window.setTimeout(() => {
      const id = projectIdRef.current;
      if (id) refreshProject(id);
    }, 250);
  }, [refreshProject, projectIdRef]);
  useEffect(() => () => clearTimeout(refreshTimer.current), []);

  const toggleModule = async (m: ModuleSpec, enabled: boolean) => {
    // Epoch-guarded like refreshProject: a switch mid-round-trip must not land
    // the OLD project's module list in the new project's state.
    const epoch = projectEpoch.current;
    try {
      await SetModuleEnabled(m.id, enabled);
      // Needs its own rejection handler: it is a fresh promise, so the enclosing
      // try/catch never sees it, and ListModules now rejects on an unknown
      // project rather than quietly serving the base list.
      ListModules(projectId)
        .then((mods) => {
          if (projectEpoch.current === epoch) setModules(mods ?? []);
        })
        .catch((e) => setError(String(e)));
    } catch (e) {
      setError(String(e));
    }
  };

  // Scaffold a custom module and open it in the editor.
  //
  // The two scopes reach the sidebar differently, and the message says which:
  // per-project specs are re-globbed on every ListModules, so a repo module
  // shows up on the next refresh, while the GLOBAL overlay is read at startup
  // and on ⌘K → Reload modules — so that one names the command. Telling the
  // user to "hit Generate on its card" when no card will appear is the kind of
  // small lie this app is built not to tell.
  const newModule = async (scope: "global" | "project") => {
    setError("");
    const epoch = projectEpoch.current;
    try {
      const path = await CreateModuleTemplate(projectId, scope);
      const mods = await ListModules(projectId);
      if (projectEpoch.current === epoch) setModules(mods ?? []);
      switchSideTab("modules");
      setNotice({
        msg:
          scope === "project"
            ? `Created ${path} — edit it, then hit Generate on its card.`
            : `Created ${path} — edit it, then ${MOD}K → Reload modules for its card to appear (global modules are read at startup and on reload).`,
        kind: "ok",
      });
    } catch (e) {
      setError(String(e));
    }
  };

  // "Edit module…" on a card: a custom module opens its own file; a built-in
  // is copied into ~/.clew/modules first (App.EditModule), and — like a new
  // global module — that copy takes effect on ⌘K → Reload modules, which the
  // notice must name rather than let the user wait for a card that will not
  // change.
  const editModule = async (m: ModuleSpec) => {
    setError("");
    try {
      const ed = await EditModule(projectId, m.id);
      pushLog("info", projectId, m.id, ed.created ? `copied the built-in to ${ed.path}` : `opened ${ed.path}`);
      setNotice({
        msg: ed.created
          ? `Copied the built-in to ${ed.path} and opened it — your copy replaces the built-in after ${MOD}K → Reload modules.`
          : ed.origin === "project"
            ? `Opened ${ed.path} — a repo module; the card follows your edits on the next refresh.`
            : `Opened ${ed.path} — a global module; ${MOD}K → Reload modules applies your edits.`,
        kind: "ok",
      });
    } catch (e) {
      setError(String(e));
    }
  };

  // ⌘K → Reload modules: re-read the built-in + global layers, then refresh
  // this project's list so the sidebar shows the result at once.
  const reloadModules = async () => {
    setError("");
    const epoch = projectEpoch.current;
    try {
      const r = await ReloadModules();
      if (projectId) {
        const mods = await ListModules(projectId);
        if (projectEpoch.current === epoch) setModules(mods ?? []);
      }
      pushLog("info", projectId, "modules", `reloaded ${r.total} modules (${r.global} of yours)`);
      setNotice({
        msg: `Reloaded ${r.total} modules — ${r.global === 0 ? "none" : r.global} from ~/.clew/modules. A file that did not load is listed under Validate custom modules.`,
        kind: "ok",
      });
    } catch (e) {
      setError(String(e));
    }
  };

  const checkout = async (ref: string) => {
    setError("");
    try {
      await CheckoutRef(projectId, ref);
      pushLog("info", projectId, "git", `checkout ${ref.slice(0, 24)}`);
      refreshProject(projectId);
    } catch (e) {
      setError(String(e));
      pushLog("error", projectId, "git", String(e));
    }
  };

  // Checking out a COMMIT from the explorer list asks first. project.Checkout
  // refuses on a dirty tree, so no uncommitted work is at risk — but on a clean
  // tree this silently moves the user off their branch into detached HEAD, and
  // the commit rows are a list people also scan to read subjects and authors, one
  // stray click away. The branch dropdown is deliberately NOT gated: choosing an
  // entry from a native select is already a two-step act.
  const checkoutCommit = (sha: string, short: string) => {
    const from = repo?.current && repo.branches.includes(repo.current)
      ? `“${repo.current}”`
      : "the current commit";
    askConfirm({
      title: "Check out this commit?",
      danger: false,
      message: `This switches the working tree from ${from} to ${short}, leaving you on a detached HEAD. Nothing is lost — uncommitted changes block the switch, and you can return via the branch dropdown.`,
      confirmLabel: "Check out",
      onConfirm: () => {
        dropConfirm();
        // Cannot reject: checkout catches its own failure into the banner
        // and the log.
        void checkout(sha);
      },
    });
  };

  const addProject = async () => {
    setError("");
    try {
      const p = await AddProject();
      const list = (await ListProjects()) ?? [];
      setProjects(list);
      if (p) selectProject(p.id);
    } catch (e) {
      setError(String(e));
    }
  };

  // Removal is gated like every other consequential act (invariant 20) rather
  // than by a picker-local "sure?" second click: the dialog is where its
  // consequence can be stated so it reaches keyboard and touch users too, and
  // it is recoverable, so the button keeps the primary style.
  const removeProject = (id: string) => {
    const name = projects.find((p) => p.id === id)?.name ?? id;
    askConfirm({
      title: "Remove project?",
      danger: false,
      message: `Removes “${name}” from Ariadne. Its stored reports stay in ~/.clew/reports — re-add the repository to see them again (the view starts fresh: read marks and pins are not kept), or delete that folder to reclaim the space.`,
      confirmLabel: "Remove",
      onConfirm: () => {
        dropConfirm();
        void doRemoveProject(id, name);
      },
    });
  };

  // The repository moved or was renamed: the native folder dialog, then the
  // project keeps its id (and so every stored report, mark and thread) at the
  // new path. Remove + Add would mint a new id and strand the history on
  // disk. The current project is re-read in place, since its reports listing
  // and staleness may have failed while the folder was missing.
  const relocateProject = async (id: string) => {
    setError("");
    try {
      const p = await RelocateProject(id);
      if (!p) return; // dialog cancelled
      const list = (await ListProjects()) ?? [];
      setProjects(list);
      pushLog("info", id, "project", `${p.name} now at ${p.path}`);
      if (projectId === id) refreshProject(id);
    } catch (e) {
      setError(String(e));
    }
  };

  const doRemoveProject = async (id: string, name: string) => {
    setError("");
    try {
      await RemoveProject(id);
      forgetProjectPrefs(id); // drop this project's read/onboarded prefs
      pushLog("info", id, "project", `removed ${name} (stored reports kept)`);
      const list = (await ListProjects()) ?? [];
      setProjects(list);
      if (projectId === id) selectProject(list[0]?.id ?? "");
    } catch (e) {
      setError(String(e));
    }
  };

  return {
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
  };
}
