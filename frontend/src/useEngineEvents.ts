// The shell's engine/watcher event layer: every EventsOn subscription and the
// state each event patches, one module so cause (event) and effect (state
// transition) stay readable in one place. App OWNS the state — this hook
// receives the setters and stable helpers and wires them to the bridge once;
// it holds no state of its own.
import { eventLine, isProgressEvent } from "./eventLine";
import { useEffect } from "react";
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import mermaid from "mermaid";
import "./render/mermaidInit";
import { EventsEmit, EventsOn, Notify, VerifyText } from "./api";
import { runNotification, type RunNotifyKind } from "./runNotification";
import { mermaidVerdict } from "./mermaidCheck";
import { runKey } from "./runState";
import {
  askTerminalPatch,
  askTurnState,
  attachAskCiteStatus,
  patchTurnByAskId,
  rememberAskTerminal,
  type QaThreads,
  type RecentAskTerminal,
} from "./qaThread";
import type { CommitQaThread } from "./useQaThreads";
import type { QaTurn } from "./types";
import type {
  AskStatus,
  HeadEvent,
  QueueState as QueueStateT,
  RunStatus,
} from "./types";

export interface EngineEventDeps {
  // Refs — current-value reads inside handlers that outlive renders.
  projectIdRef: MutableRefObject<string>;
  inFlight: MutableRefObject<Set<string>>;
  // State setters (stable for the component's lifetime, like every setState).
  setPending: Dispatch<SetStateAction<Record<string, string>>>;
  setRunStart: Dispatch<SetStateAction<Record<string, number>>>;
  setRunTurns: Dispatch<
    SetStateAction<Record<string, { n: number; budget: number }>>
  >;
  setParked: Dispatch<SetStateAction<Record<string, RunStatus>>>;
  setActivity: Dispatch<SetStateAction<Record<string, string>>>;
  setToast: Dispatch<
    SetStateAction<{ reportId: string; projId: string; label: string } | null>
  >;
  setError: Dispatch<SetStateAction<string>>;
  setQaThreads: Dispatch<SetStateAction<Record<string, QaTurn[]>>>;
  // Patch a thread AND persist it after commit — the terminal ask events go
  // through this; the activity stream goes through setQaThreads (never saved).
  commitQaThread: CommitQaThread;
  // Recent terminal ask events by askId (bounded, qaThread.ts): a terminal
  // that arrives before beginAsk has attached the id matches no turn, and
  // beginAsk replays it from here.
  recentAskTerminals: MutableRefObject<Map<string, RecentAskTerminal>>;
  // The thread map as of the latest render — read, never written, by ask:done
  // to decide whether the answer's citation sweep has a turn to land on
  // (askTurnState). The map cannot be read back from the commit itself: the
  // updater runs in the reducer, and an updater must stay pure.
  qaThreadsRef: MutableRefObject<QaThreads>;
  setQueuePaused: Dispatch<SetStateAction<QueueStateT | null>>;
  // Stable callbacks (useCallback'd in App).
  // The display name of a project by id (its id when unknown) — for a toast
  // or notification about a run in a project OTHER than the open one.
  projectName: (projectId: string) => string;
  pushLog: (
    kind: "info" | "event" | "done" | "warn" | "error",
    projectId: string,
    moduleId: string,
    line: string,
    reportId?: string,
  ) => void;
  refreshSpend: () => void;
  refreshProjectSoon: () => void;
}

export function useEngineEvents({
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
}: EngineEventDeps) {
  // Subscribed once: every dependency is identity-stable — refs, setState
  // functions, and helpers whose useCallback lists hold only more of the same
  // (refreshProjectSoon → refreshProject → setters + pushLog, all with empty
  // or ref-only lists) — so the array below never changes. Were one to
  // change, the effect would unsubscribe and resubscribe synchronously, so
  // no event could slip through; the claim is about cost, not correctness.
  useEffect(() => {
    const mine = (s: RunStatus) => s.project_id === projectIdRef.current;
    // "in <project>" for a run that is not the open project's — the log line
    // resolves the name already (pushLog); the toast and the notification
    // must too, or two projects generating the same module read as one.
    const elsewhere = (s: RunStatus) =>
      mine(s) ? undefined : projectName(s.project_id);
    // Keyed by project+module (runState.ts) and ungated by `mine`, so a run's
    // state is tracked and torn down against its OWN project even after you've
    // switched away — no false spinner or cross-project Cancel in the sidebar.
    const mark = (s: RunStatus) =>
      setPending((p) => ({ ...p, [runKey(s.project_id, s.module_id)]: s.run_id }));
    const clear = (s: RunStatus) => {
      const k = runKey(s.project_id, s.module_id);
      inFlight.current.delete(k);
      setPending((p) => {
        const n = { ...p };
        delete n[k];
        return n;
      });
      setRunTurns((m) => {
        const n = { ...m };
        delete n[k];
        return n;
      });
      // A canceled parked run terminates through run:error — its chip must go.
      setParked((p) => {
        if (!p[s.run_id]) return p;
        const n = { ...p };
        delete n[s.run_id];
        return n;
      });
      setRunStart((r) => {
        const n = { ...r };
        delete n[k];
        return n;
      });
      setActivity((a) => {
        const n = { ...a };
        delete n[k];
        return n;
      });
    };
    // A system notification for a run reaching done/failed/parked while the
    // window is NOT focused — the frontend owns that fact, the backend sends
    // (App.Notify, which also honours the Settings toggle). Ungated on
    // project: another project's run finishing is still yours. Logged, not
    // thrown, on rejection: a notification is a convenience.
    const notify = (kind: RunNotifyKind, s: RunStatus) => {
      if (document.hasFocus()) return;
      const n = runNotification(kind, s, elsewhere(s));
      Notify(n.title, n.body).catch((e) =>
        pushLog("warn", s.project_id, s.module_id, `notification failed: ${e}`),
      );
    };
    const off = [
      EventsOn("run:queued", (s: RunStatus) => {
        mark(s);
        pushLog("info", s.project_id, s.module_id, "queued");
      }),
      EventsOn("run:started", (s: RunStatus) => {
        mark(s);
        setRunStart((r) => ({
          ...r,
          [runKey(s.project_id, s.module_id)]: Date.now(),
        }));
        pushLog("info", s.project_id, s.module_id, "started");
      }),
      EventsOn("run:event", (s: RunStatus) => {
        if (s.turns) {
          const k = runKey(s.project_id, s.module_id);
          const n = s.turns;
          const budget = s.turn_budget ?? 0;
          // Functional update only when the meter moved — this fires per agent
          // event, and a no-op set per tool call would re-render the shell.
          setRunTurns((m) =>
            m[k]?.n === n && m[k]?.budget === budget ? m : { ...m, [k]: { n, budget } },
          );
        }
        const e = s.event;
        if (!e) return;
        const line = eventLine(e);
        // Progress ("writing… 24 KB") replaces the card's line only — one
        // event per KB would otherwise fill the log with nothing (eventLine.ts).
        if (!isProgressEvent(e))
          pushLog(e.type === "error" ? "warn" : "event", s.project_id, s.module_id, line);
        if (e.type !== "error")
          setActivity((a) => ({
            ...a,
            [runKey(s.project_id, s.module_id)]: line,
          }));
      }),
      EventsOn("run:done", (s: RunStatus) => {
        notify("done", s);
        clear(s); // ungated: tear down the run's own project state even if you switched away
        if (mine(s)) refreshProjectSoon(); // debounced — a bulk regenerate lands N of these
        refreshSpend(); // ungated like clear(): another project's run spent the same money
        const rid = s.reports?.[0]?.id;
        pushLog(
          "done",
          s.project_id,
          s.module_id,
          `done ✓ ${(s.reports ?? []).length} report(s)`,
          rid,
        );
        if (rid) {
          const where = elsewhere(s);
          setToast({
            reportId: rid,
            projId: s.project_id,
            label: `${s.module_id} ready${where ? ` in ${where}` : ""}`,
          });
        }
      }),
      EventsOn("run:error", (s: RunStatus) => {
        // A cancel terminates through run:error too, but it is something the
        // user asked for: no failure notification, no red banner, an info line.
        // "canceled" is the engine's own wording (terminalError), the same
        // string the run history classifies on.
        const canceled = s.error === "canceled";
        if (!canceled) notify("error", s);
        clear(s); // ungated — see run:done
        // A failed run was still billed for whatever it did before failing (the
        // engine's recordUsage runs per attempt), and run:error carries no cost
        // field to add up — which is exactly why the total is read from the engine
        // rather than accumulated from these events.
        refreshSpend();
        // The run history behind the card's failure marker is a project
        // read; debounced like run:done's refresh.
        if (mine(s)) refreshProjectSoon();
        if (canceled) {
          pushLog("info", s.project_id, s.module_id, "canceled");
          return;
        }
        if (mine(s)) setError(`${s.module_id}: ${s.error}`);
        pushLog("error", s.project_id, s.module_id, s.error ?? "failed");
      }),
      EventsOn("project:head", (h: HeadEvent) => {
        pushLog("info", h.project_id, "git", `HEAD → ${h.head_sha.slice(0, 7)}`);
        if (h.project_id === projectIdRef.current) {
          // The banner reflects the new behind-count once staleness refreshes;
          // regeneration is the user's call (no auto-offer). Debounced — the
          // watcher polls every 5s, and a rebase moves HEAD repeatedly.
          refreshProjectSoon();
        }
      }),
      // --- report follow-up Q&A ---
      EventsOn("ask:event", (s: AskStatus) => {
        const e = s.event;
        if (!e) return;
        // An error-typed agent event (a Codex stream error, say) is logged
        // like the run path's — a warning, never the turn's activity line —
        // rather than dropped: until the ask fails or finishes it would
        // otherwise leave no trace at all.
        if (e.type === "error") {
          pushLog("warn", s.project_id, "qa", eventLine(e));
          return;
        }
        const line = eventLine(e, "thinking…");
        // The turn meter rides the activity line (one mutable line per turn,
        // not a log), same n/N contract as the run cards.
        const meter =
          s.turns && s.turn_budget ? ` · ${s.turns}/${s.turn_budget}` : "";
        setQaThreads((prev) =>
          patchTurnByAskId(prev, s.report_id, s.ask_id, {
            activity: line + meter,
          }),
        );
      }),
      EventsOn("ask:done", (s: AskStatus) => {
        refreshSpend(); // a Q&A turn is a billed agent invocation like any run
        rememberAskTerminal(recentAskTerminals.current, "done", s);
        // Persisted after commit (useQaThreads), and only when the patch
        // matched a turn. No matching turn → the thread this ask belonged to
        // is no longer in memory (the project-wide "" thread is reset on
        // project switch, and this ask outlived it). Persisting anyway would
        // serialize the CURRENT project's thread into s.project_id's file —
        // overwriting the OLD project's saved history with another project's
        // turns. The reducer's commit queues nothing for an unchanged map.
        commitQaThread(s.project_id, s.report_id, "save", (prev) =>
          patchTurnByAskId(prev, s.report_id, s.ask_id, askTerminalPatch(s, "done")),
        );
        // Verify the answer's own file:line citations against HEAD, then
        // annotate them — same trust treatment reports get. Not started for
        // a turn that is GONE (askTurnState: the thread was reset or the turn
        // deleted): the sweep is a git subprocess fan-out whose result
        // nothing would show. A turn still awaiting its askId IS verified —
        // the result lands on the turn once the id is attached, or rides the
        // remembered terminal into beginAsk's replay (attachAskCiteStatus).
        if (
          s.answer &&
          askTurnState(qaThreadsRef.current, s.report_id, s.ask_id) !== "gone"
        ) {
          VerifyText(s.project_id, s.answer)
            .then((cr) => {
              const map: Record<string, { status: string; resolved?: string }> =
                {};
              for (const r of cr.results)
                map[`${r.file}:${r.line}`] = {
                  status: r.status,
                  resolved: r.resolved,
                };
              // Both homes: the remembered terminal, for a replay that has
              // not happened yet (a no-op once it has), and the live turn.
              attachAskCiteStatus(recentAskTerminals.current, s.ask_id, map);
              // Same no-match guard as ask:done above — never persist a
              // thread this event's turn is no longer part of.
              commitQaThread(s.project_id, s.report_id, "save", (prev) =>
                patchTurnByAskId(prev, s.report_id, s.ask_id, {
                  citeStatus: map,
                }),
              );
            })
            // Unannotated citations are an acceptable rendering of "didn't
            // check"; the failure still gets a log line (see ReportView's
            // citation-check catch).
            .catch((e) =>
              pushLog("warn", s.project_id, "qa", `citation check failed: ${e}`),
            );
        }
      }),
      EventsOn("ask:error", (s: AskStatus) => {
        refreshSpend(); // billed for what it did before failing — see run:error
        rememberAskTerminal(recentAskTerminals.current, "error", s);
        // Same no-match guard as ask:done above.
        commitQaThread(s.project_id, s.report_id, "save", (prev) =>
          patchTurnByAskId(prev, s.report_id, s.ask_id, askTerminalPatch(s, "error")),
        );
      }),
      // The engine holds the queue after a provider usage-limit refusal — every
      // queued run would burn its slot against the same wall. Resume is a click
      // (BottomPanel), never automatic.
      EventsOn("queue:paused", (q: QueueStateT) => {
        setQueuePaused(q);
        pushLog("warn", "", "queue", `paused — ${q.reason ?? "agent usage limit"}`);
      }),
      EventsOn("queue:resumed", () => {
        setQueuePaused(null);
        pushLog("info", "", "queue", "resumed");
      }),
      // A run parked at the turn ceiling: keep it in pending (it is not
      // terminal) and surface the chip; Resume is a click on purpose.
      EventsOn("run:paused", (s: RunStatus) => {
        notify("paused", s);
        setParked((p) => ({ ...p, [s.run_id]: s }));
        // A parked run has no agent process: drop its runStart so the elapsed
        // clock stops. The card's spinner and the "N running" count read
        // `parked` directly (Sidebar's `running`, runState.runCounts), so they
        // stop on the setParked above. `pending` stays — the run is not terminal.
        setRunStart((r) => {
          const k = runKey(s.project_id, s.module_id);
          if (!(k in r)) return r;
          const n = { ...r };
          delete n[k];
          return n;
        });
        pushLog(
          "warn",
          s.project_id,
          s.module_id,
          s.event?.text ?? "parked — ran out of turns",
        );
      }),
      EventsOn("run:resumed", (s: RunStatus) => {
        setParked((p) => {
          const n = { ...p };
          delete n[s.run_id];
          return n;
        });
        // The continuation is a fresh invocation: elapsed (like the turn
        // meter) is per-invocation, so the clock restarts rather than
        // silently including however long the run sat parked.
        setRunStart((r) => ({
          ...r,
          [runKey(s.project_id, s.module_id)]: Date.now(),
        }));
        // The meter resets with it, to 0 of the fresh budget (run:resumed
        // carries it). Without this the card keeps the pre-park count — a
        // frozen "40/40" — through the continuation's whole replay stretch,
        // which on a large session is minutes with no tool events to
        // overwrite it: a running meter that never moves reads as the count
        // being broken, not as a session replaying.
        setRunTurns((m) => ({
          ...m,
          [runKey(s.project_id, s.module_id)]: {
            n: 0,
            budget: s.turn_budget ?? 0,
          },
        }));
        pushLog("info", s.project_id, s.module_id, "resumed with a fresh turn budget");
      }),
      // The engine's real-mermaid gate: Go-side Validate is prefix-only, so
      // the engine round-trips mermaid-kind bodies through the parser that
      // will actually render them — this one. Parse only, no DOM, no render;
      // a rejection's message feeds the run's retry prompt (mermaidCheck.ts).
      // The parse is synchronous on the main thread over agent-sized input —
      // bounded by the adapter's stdout cap, and no larger than what the pane
      // would render anyway, so it is accepted rather than moved off-thread.
      EventsOn("mermaid:check", (p: { id: string; source: string }) => {
        void mermaidVerdict((s) => mermaid.parse(s), p.source).then((v) =>
          EventsEmit("mermaid:verdict", { id: p.id, ok: v.ok, error: v.error }),
        );
      }),
    ];
    return () => off.forEach((f) => f());
  }, [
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
  ]);
}
