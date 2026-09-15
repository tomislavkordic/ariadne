// Persistence for Q&A threads — the write half of the frontend's ownership of
// the .qa.json payload format (the store only backstops size; see
// docs/invariants/11-qa-statelessness.md). Called from ONE place — the flush
// effect in useQaThreads — never from inside a state updater: the handlers
// that decide a thread should be written (useEngineEvents' terminal ask
// events, useQaActions' delete) record that decision as state, and this runs
// after commit (see qaThreadsReducer in qaThread.ts).
import { SaveProjectQA, SaveQA } from "./api";
import type { QaTurn } from "./types";

// Newest turns kept on disk per thread. Bounds the otherwise-unbounded
// .qa.json / _ask.qa.json sidecars (reports have retention; Q&A had none) —
// generous enough never to bite real use; older turns slide off on save.
export const MAX_QA_TURNS = 200;
// How many recent exchanges a follow-up carries back to the agent. The engine
// byte-bounds the history too (qaHistoryBudget); this just avoids shipping a
// 200-turn transcript over the bridge to have most of it trimmed there.
export const QA_HISTORY_TURNS = 20;

// One write in flight per thread. The flush dedupes commits within a batch
// (latestWrites), but two flushes in a row start two saves for the same
// thread, and Wails runs bound calls concurrently — so an OLDER snapshot could
// finish last and win on disk. Each thread's writes chain on the previous one;
// different threads still write side by side. Test: qaPersist.test.ts.
const inflight = new Map<string, Promise<void>>();

export function persist(
  projId: string,
  reportId: string,
  turns: QaTurn[],
  onError: (msg: string) => void,
): void {
  const capped =
    turns.length > MAX_QA_TURNS ? turns.slice(turns.length - MAX_QA_TURNS) : turns;
  const data = JSON.stringify(capped);
  // reportId "" is the project-wide "ask the codebase" thread. A rejection
  // (disk error, the store's 8 MiB backstop) must be surfaced: the screen
  // shows a state the disk doesn't hold. onError gets the bare cause — the
  // CALLER states the consequence, because it differs by direction: a failed
  // answer save means the answer won't survive a relaunch, a failed DELETE
  // means the turn will reappear, and one shared sentence here would state
  // the inverse for one of them.
  const key = `${projId}\u0000${reportId}`;
  const prev = inflight.get(key) ?? Promise.resolve();
  const next: Promise<void> = prev.then(() =>
    (reportId ? SaveQA(projId, reportId, data) : SaveProjectQA(projId, data)).then(
      () => undefined,
      (e) => onError(String(e)),
    ),
  );
  inflight.set(key, next);
  void next.then(() => {
    if (inflight.get(key) === next) inflight.delete(key);
  });
}
