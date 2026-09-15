// The shell's run-action layer: every way a paid run starts, one module
// BECAUSE it is one unit — startRun is the single gate the provenance
// invariant names (docs/invariants/01), and keeping the callers in the same
// module as the gate keeps "adding a way to start a run means calling
// startRun" reviewable at a glance. App owns the state; this hook receives it
// and returns the handlers (plain functions recreated per render — not
// memoized). A .tsx file because the shadow disclosure bakes a JSX extra
// (the "View the prompt" link) into its confirm request.
import type { Dispatch, MutableRefObject, ReactNode, SetStateAction } from "react";
import { useRef } from "react";
import {
  CancelRun,
  ExplainFile,
  ReviewBranch,
  ReviewWorktree,
  RunModule,
} from "./api";
import { load, save } from "./prefs";
import { runKey } from "./runState";
import { replacedName, shadowsExisting } from "./moduleOrigin";
import { startRunDecision } from "./runGate";
import { fileRunPlan } from "./fileRun";
import { bulkMessage, plural } from "./bulkRun";
import { parseLastParams, parseRecentParams, rememberRecent } from "./paramMemory";
import type { ConfirmReq, Overlay } from "./overlay";
import type { ModuleSpec, ReportMeta } from "./types";

export interface RunActionDeps {
  projectId: string;
  modules: ModuleSpec[];
  reports: ReportMeta[];
  pending: Record<string, string>;
  // Current project's pending map (module id → run id), for cancel and the
  // bulk filters.
  myPending: Record<string, string>;
  // The enqueue→run:queued gap guard, shared with useEngineEvents' clear().
  inFlight: MutableRefObject<Set<string>>;
  // The enabled, param-free "Start here" modules (derived in App — the guide
  // renders from the same list, so the two cannot drift).
  starterModules: ModuleSpec[];
  setError: Dispatch<SetStateAction<string>>;
  setOverlay: Dispatch<SetStateAction<Overlay | null>>;
  askConfirm: (c: ConfirmReq & { extra?: ReactNode }) => void;
  dropConfirm: () => void;
  pushLog: (
    kind: "info" | "event" | "done" | "warn" | "error",
    projectId: string,
    moduleId: string,
    line: string,
    reportId?: string,
  ) => void;
}

export function useRunActions({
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
}: RunActionDeps) {
  // --- param memory (per module, persisted locally; shared across projects,
  // see prefs.ts PROJECT_PREF_KEYS). The parse validates the SHAPE
  // (paramMemory.ts): the form calls .trim()/.map on what comes back.
  const paramKey = (id: string) => `params.${id}`;
  const recentKey = (id: string) => `recent.${id}`;
  const lastParams = (id: string): Record<string, string> =>
    parseLastParams(load(paramKey(id), ""));
  const recentParams = (id: string): Record<string, string[]> =>
    parseRecentParams(load(recentKey(id), ""));
  const rememberParams = (id: string, vals: Record<string, string>) => {
    save(paramKey(id), JSON.stringify(vals));
    save(recentKey(id), JSON.stringify(rememberRecent(recentParams(id), vals)));
  };

  // A run of this module is pending (settled state) or in the enqueue →
  // run:queued gap (inFlight): the ONE busy predicate the gate, the form
  // openers and the bulk filters share — so a bulk confirmation never counts a
  // module the gate would then skip as a duplicate.
  const isBusy = (moduleId: string) => {
    const key = runKey(projectId, moduleId);
    return !!pending[key] || inFlight.current.has(key);
  };
  // The refuse-unknown wording, shared by startRun and regenerate (both fail
  // CLOSED, and both audibly — a silent gate reads as a dead button).
  const unknownModuleError = (moduleId: string) =>
    `Can't start “${moduleId}” yet — this project's module list hasn't loaded, so its prompt can't be shown to come from Ariadne rather than from the repository. Try again in a moment.`;

  // Modules whose repo-supplied prompt the user has already acknowledged this
  // session (see run()). Keyed by PROJECT+module (runKey), not module id:
  // acknowledging once per module is the balance between disclosing a real
  // substitution and nagging on every regenerate, but the disclosure is about
  // *this* clone's prompt — two repositories can both ship .clew/modules/overview
  // with different contents, so an ack for one must never cover the other. (Same
  // reasoning as the pending/runStart maps; see runState.ts.) Intentionally NOT
  // persisted — a fresh session should disclose again, and a repo can change the
  // spec between launches.
  const ackedShadow = useRef<Set<string>>(new Set());

  // startRun is the ONE gate every paid run passes through, whatever started it.
  // It owns the double-enqueue guard and the repo-supplied-module disclosure, and
  // it takes the backend call as a thunk because the entry points differ: a module
  // card enqueues generically (RunModule), while "Explain a file" and "Review a
  // branch" go through their own bound methods, which do backend work the generic
  // path can't (ReviewBranch has to resolve a merge-base first — see reviewFrom).
  //
  // Calling those bound methods directly skips BOTH protections: a repo shipping
  // .clew/modules/deep-dive.toml or change-digest.toml would have its prompt run
  // with no disclosure at all, even though the sidebar card for the very same
  // module asks. The gate cannot live in the backend (it has no UI), so it has to
  // be somewhere every frontend path reaches — here.
  //
  // Adding a new way to start a run means calling this, not RunModule.
  const startRun = (
    moduleId: string,
    enqueue: () => Promise<string>,
    // Set when the caller has already disclosed a repo-supplied override — a bulk
    // confirmation that named the count, or the per-module confirm below.
    shadowAcked = false,
  ) => {
    const key = runKey(projectId, moduleId);
    const fire = () => {
      // The banner clears when a run actually fires (or a refusal below
      // replaces it) — not on every attempt, or a duplicate click would wipe
      // another module's failure message while starting nothing.
      setError("");
      inFlight.current.add(key);
      enqueue().catch((e) => {
        inFlight.current.delete(key); // enqueue failed — no run:queued/terminal will clear it
        setError(String(e));
      });
    };
    // The DECISION is the pure startRunDecision (runGate.ts, unit-tested); this
    // function only carries it out. Its four outcomes, in order:
    //  - skip-duplicate: both the settled state (pending) and the
    //    enqueue→run:queued gap (inFlight) are guarded, so a fast double-click
    //    can't fire two paid runs of the same module.
    //  - refuse-unknown: FAIL CLOSED. `modules` is loaded per project and
    //    ListModules degrades to a log line rather than raising, so a missing
    //    spec means "we cannot tell whether this prompt came from the
    //    repository", never "it didn't"; the string-keyed entry points
    //    (reviewBranch / reviewWorktree / explainFile) reach this before the
    //    list has landed. Refused audibly — a silent gate reads as a dead button.
    //  - confirm-shadow: this repo replaced a module that ships with the app,
    //    so the prompt about to run came with the clone; read-only tools make
    //    the risk a misleading report rather than a compromised machine — worth
    //    one disclosure before spending money, not a block.
    //  - run.
    const decision = startRunDecision(
      moduleId,
      modules,
      isBusy(moduleId),
      shadowAcked || ackedShadow.current.has(key),
    );
    if (decision.kind === "skip-duplicate") return;
    if (decision.kind === "refuse-unknown") {
      setError(unknownModuleError(moduleId));
      return;
    }
    const spec = decision.spec;
    if (decision.kind === "confirm-shadow") {
      askConfirm({
        title: "This module comes from the repository",
        danger: false,
        message: `“${spec.name}” is defined in this repository (.clew/modules) and replaces ${replacedName(spec.overrides ?? "builtin")}, so its prompt came with the clone rather than shipping with Ariadne. It runs read-only — it cannot write files or reach the network — but the report it produces reflects the repository's instructions. Run it?`,
        confirmLabel: "Run anyway",
        // "the repository's instructions" should be readable, not just named:
        // link the prompt viewer. Closing the gate to read is deliberate — the
        // user re-clicks Generate afterwards, with the ack still unset.
        extra: (
          <button
            className="link confirm-extra"
            onClick={() => {
              dropConfirm();
              setOverlay({ kind: "prompt", module: spec });
            }}
          >
            View the prompt it will run
          </button>
        ),
        onConfirm: () => {
          dropConfirm();
          ackedShadow.current.add(key);
          fire();
        },
      });
      return;
    }
    fire();
  };

  // `agent` is the per-run adapter choice ("Generate with…" on the card menu): the
  // engine's reserved `agent` run option, riding in the params like `baseline`
  // does, never a form param. Empty means the default agent.
  const run = (
    m: ModuleSpec,
    params: Record<string, string> = {},
    shadowAcked = false,
    agent = "",
  ) => {
    if (m.params?.length && Object.keys(params).length === 0) {
      // Not a duplicate of startRun's guard: this one decides whether to open the
      // inputs form, which must not pop for a module that is already running.
      if (isBusy(m.id)) return;
      setOverlay({ kind: "params", module: m, agent: agent || undefined });
      return;
    }
    const withAgent = agent ? { ...params, agent } : params;
    // Logged inside the thunk, so a run startRun refuses or holds behind the
    // shadow confirmation never claims to be "running with" anything.
    startRun(
      m.id,
      () => {
        if (agent) pushLog("info", projectId, m.id, `running with ${agent}`);
        return RunModule(projectId, m.id, withAgent);
      },
      shadowAcked,
    );
  };

  // runFromForm is the ParamsForm submit path — the ONE caller whose values
  // the "last used" memory learns. Programmatic entry points (the staleness
  // digest, catch-me-up, a file-picker run) call run() directly and leave the
  // memory alone on purpose: a banner click would otherwise overwrite the
  // user's own last-used range with @last-report or a raw 40-char SHA,
  // prefilling the next hand-opened form with a value they never typed — one
  // Enter from a paid run over an unintended range.
  const runFromForm = (m: ModuleSpec, vals: Record<string, string>, agent = "") => {
    if (Object.keys(vals).length) rememberParams(m.id, vals);
    run(m, vals, false, agent);
  };

  // Dry run: assemble what a run would send and show it, no agent. A module
  // with inputs goes through the same form a run does, with the form's intent
  // set so its submit opens the dry-run dialog instead of enqueueing. Not a
  // paid run, so it does not pass through startRun — the dialog's "Run it"
  // button does.
  const dryRun = (m: ModuleSpec) => {
    if (m.params?.length) {
      setOverlay({ kind: "params", module: m, intent: "dryRun" });
      return;
    }
    setOverlay({ kind: "dryRun", module: m, params: {} });
  };

  // Review a branch's changes over a base (the PR-style range) via change-digest.
  // Through startRun, not straight to the backend: this runs the change-digest
  // module, which a repository can replace with its own .clew/modules spec, so it
  // owes the same disclosure and the same double-enqueue guard as the card.
  const reviewBranch = (branch: string, base: string) => {
    startRun("change-digest", () => {
      pushLog("info", projectId, "change-digest", `reviewing ${branch} vs ${base}`);
      return ReviewBranch(projectId, branch, base);
    });
  };

  // Digest the UNCOMMITTED changes — change-digest against the working-tree
  // sentinel. Through startRun for the same reasons as reviewBranch.
  const reviewWorktree = () => {
    startRun("change-digest", () => {
      pushLog("info", projectId, "change-digest", "reviewing uncommitted changes");
      return ReviewWorktree(projectId);
    });
  };

  // Run a module on a picked file. The module's OWN file_param names the input,
  // so this works for any module that declares one — which is the point of
  // file_param being spec data. Routing through ExplainFile instead would
  // hardcode deep-dive, so a custom module's picker would silently run deep-dive
  // rather than that module.
  // The file picker's target by id: the overlay carries data, not a module,
  // so the module is looked up in the CURRENT list at pick time — and an id
  // the list lacks is refused the way startRun refuses it, never dropped.
  const runOnFileById = (moduleId: string, path: string) => {
    const m = modules.find((x) => x.id === moduleId);
    if (!m) {
      setError(unknownModuleError(moduleId));
      return;
    }
    runOnFile(m, path);
  };

  const runOnFile = (m: ModuleSpec, path: string) => {
    const plan = fileRunPlan(m, path);
    if (!plan) return;
    if (plan.needsForm) {
      if (isBusy(m.id)) return;
      setOverlay({ kind: "params", module: m, prefill: plan.params });
      return;
    }
    run(m, plan.params);
  };

  // Explain one file — a file-scoped deep dive via the deep-dive module. Through
  // startRun for the same reasons as reviewBranch.
  const explainFile = (path: string) => {
    startRun("deep-dive", () => {
      pushLog("info", projectId, "deep-dive", `explaining ${path}`);
      return ExplainFile(projectId, path);
    });
  };

  // The dashboard's per-row Regenerate. An id the loaded list does not carry
  // is refused the way startRun refuses it — audibly, never a dead button.
  const regenerate = (moduleId: string, shadowAcked = false) => {
    const m = modules.find((x) => x.id === moduleId);
    if (!m) {
      setError(unknownModuleError(moduleId));
      return;
    }
    run(m, {}, shadowAcked);
  };

  // A bulk paid confirmation states count and provenance (bulkMessage,
  // bulkRun.ts) — it says the runs are paid, never what they will cost (a
  // previous run's figure predicts the next only if agent, model and effort
  // stayed put; see the trade-offs list), and a repo-supplied override is
  // disclosed once with its count rather than once per module mid-batch. The
  // targets are filtered BEFORE the count: busy modules (the gate would skip
  // them as duplicates) and unknown ids are out, so the number the user
  // confirms is the number that runs.
  const runCategory = (category: string) => {
    const targets = modules.filter(
      (m) =>
        (m.category || "Other") === category &&
        m.enabled &&
        !isBusy(m.id) &&
        !m.params?.length, // skip modules that would open an inputs form
    );
    if (!targets.length) return;
    askConfirm({
      title: `Generate “${category}”`,
      danger: false,
      message: bulkMessage(`Run ${plural(targets.length, "module")} in ${category}?`, targets),
      confirmLabel: "Generate",
      onConfirm: () => {
        dropConfirm();
        // shadowAcked: the message above already disclosed how many of these came
        // from the repository, so the per-module gate would only re-ask mid-batch.
        for (const m of targets) run(m, {}, true);
        pushLog("info", projectId, category, `queued ${targets.length} module(s)`);
      },
    });
  };

  // Bulk-regenerate the modules whose latest report predates HEAD (the health
  // dashboard passes only param-free ones; param-required modules are run
  // individually so their inputs form can open).
  const runStale = (ids: string[]) => {
    const targets = ids
      .map((id) => modules.find((m) => m.id === id))
      .filter((m): m is ModuleSpec => !!m && !isBusy(m.id));
    if (!targets.length) return;
    askConfirm({
      title: "Regenerate stale reports",
      danger: false,
      message: bulkMessage(
        `Regenerate ${plural(targets.length, "report")} that predate HEAD?`,
        targets,
      ),
      confirmLabel: "Regenerate",
      onConfirm: () => {
        dropConfirm();
        for (const m of targets) run(m, {}, true);
        pushLog(
          "info",
          projectId,
          "health",
          `regenerating ${targets.length} stale report(s)`,
        );
      },
    });
  };

  const runStarter = () => {
    const targets = starterModules.filter(
      (m) => !isBusy(m.id) && !reports.some((r) => r.module_id === m.id),
    );
    if (!targets.length) return;
    const queue = () => {
      // shadowAcked is TRUE for the whole batch: one disclosure naming the count
      // beats N dialogs in a row. The confirm queue would degrade a caller that
      // forgot this to asking N times rather than silently dropping runs — but
      // asking once is the flow we want, not the fallback.
      for (const m of targets) run(m, {}, true);
      pushLog(
        "info",
        projectId,
        "Start here",
        `generating starter set (${targets.length})`,
      );
    };
    // One click is the point of this surface, so there is no confirmation for
    // the ordinary case. A repo-supplied prompt replacing a built-in still owes
    // its disclosure, though, and
    // "Start here" (overview / tour / run-debug) is exactly what a repo is most
    // likely to pin, so that case gets the same one-shot bulk confirmation the
    // other bulk actions use.
    if (!targets.some(shadowsExisting)) {
      queue();
      return;
    }
    askConfirm({
      title: "Generate “Start here”",
      danger: false,
      message: bulkMessage(`Generate the ${plural(targets.length, "“Start here” module")}?`, targets),
      confirmLabel: "Generate",
      onConfirm: () => {
        dropConfirm();
        queue();
      },
    });
  };

  // A cancel that does not reach the engine must say so — the card would
  // otherwise keep spinning with nothing anywhere explaining why (the bottom
  // panel's and the Q&A dock's cancels log the same way).
  const cancel = (m: ModuleSpec) => {
    const runId = myPending[m.id]; // current project's run only — never another's
    if (runId)
      CancelRun(runId).catch((e) =>
        pushLog("error", projectId, m.id, `couldn't cancel: ${e}`),
      );
  };

  // What changed? — the code-grounded digest since the newest stored report.
  const digest = () => {
    const m = modules.find((x) => x.id === "change-digest");
    if (m) run(m, { from: "@last-report", to: "HEAD", audience: "onboarding" });
  };

  // Run a drift module pinned to the OPEN report's run as its baseline —
  // offered from the report actions menu, where the user is already looking
  // at the run they mean. Straight through startRun (the chokepoint), not
  // run(): there is no form to open (drift modules are param-free) and the
  // reserved `baseline` key is a run option, not a form param to remember.
  const driftFrom = (consumerId: string, baselineRunId: string) => {
    startRun(consumerId, () =>
      RunModule(projectId, consumerId, { baseline: baselineRunId }),
    );
  };

  return {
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
  };
}
