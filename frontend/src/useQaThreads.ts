// The shell's Q&A thread state — one reducer over qaThreadsReducer (qaThread.ts)
// plus the effect that flushes its pending writes to disk.
//
// Why a reducer with a `pending` list rather than useState with persist()
// inside the updaters: a setState updater must be pure. React may run one
// twice (StrictMode does so deliberately, and main.tsx renders under it), so
// a disk write inside an updater would land twice. The reducer records the
// INTENT to write as state; this hook performs
// the write after commit, where a side effect belongs. The message for a
// failed write depends on the direction (a save that didn't stick vs. a delete
// that didn't stick — see qaPersist.persist), so the reason rides with the
// pending entry and is resolved here, once.
import { useCallback, useEffect, useReducer } from "react";
import type { Dispatch, SetStateAction } from "react";
import {
  EMPTY_QA_THREADS,
  latestWrites,
  qaThreadsReducer,
  type QaPersistReason,
  type QaThreads,
} from "./qaThread";
import { persist } from "./qaPersist";

/**
 * Apply `updater` to the thread map and, if it changed anything, persist
 * thread `key` for project `projId` after commit. Unchanged → nothing is
 * written: that is the no-match guard the terminal ask events rely on (an
 * event for a thread no longer in memory must not serialize the CURRENT
 * project's thread into another project's file).
 */
export type CommitQaThread = (
  projId: string,
  key: string,
  reason: QaPersistReason,
  updater: (threads: QaThreads) => QaThreads,
) => void;

export interface QaThreadsDeps {
  pushLog: (
    kind: "info" | "event" | "done" | "warn" | "error",
    projectId: string,
    moduleId: string,
    line: string,
    reportId?: string,
  ) => void;
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >;
}

export function useQaThreads({ pushLog, setNotice }: QaThreadsDeps) {
  const [state, dispatch] = useReducer(qaThreadsReducer, EMPTY_QA_THREADS);

  // The plain setter: same contract as useState's, for the patches that must
  // NOT persist (activity lines, loads, the project-switch reset).
  const setQaThreads = useCallback<Dispatch<SetStateAction<QaThreads>>>(
    (updater) => dispatch({ type: "set", updater }),
    [],
  );
  const commitQaThread = useCallback<CommitQaThread>(
    (projId, key, reason, updater) =>
      dispatch({ type: "commit", projId, key, reason, updater }),
    [],
  );

  // Flush after every commit that queued a write. One write per thread per
  // flush (latestWrites): two commits to the same thread in one batch would
  // otherwise race two saves of which only the later is right.
  const pending = state.pending;
  useEffect(() => {
    if (!pending.length) return;
    for (const w of latestWrites(pending)) {
      persist(w.projId, w.key, w.turns, (msg) => {
        if (w.reason === "delete") {
          // A user-initiated delete that didn't stick deserves a notice, not
          // a log line.
          setNotice({
            msg: `Couldn't persist the deletion — the turn will reappear after a relaunch: ${msg}`,
            kind: "err",
          });
        } else {
          pushLog(
            "warn",
            w.projId,
            "qa",
            `couldn't save the Q&A thread — the update won't survive a relaunch: ${msg}`,
          );
        }
      });
    }
    dispatch({ type: "flushed", count: pending.length });
  }, [pending, pushLog, setNotice]);

  return { qaThreads: state.threads, setQaThreads, commitQaThread };
}
