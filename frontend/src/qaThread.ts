import type { AskStatus, QaTurn } from "./types";

// Addressing a single turn inside the Q&A thread map (thread key → turns; ""
// is the codebase-wide thread).
//
// A pure module because the rule these encode has a failure mode no
// other layer can reach: it only shows up when two asks in one thread overlap,
// which the Go tests never see, the preview browser cannot stage reliably, and
// a dev run reproduces only by luck. A pure function is the only place it gets
// tested at all.
//
// A turn is addressed two different ways, and the distinction is the point:
//
//   byAskId — for engine events. The engine knows only the id it handed back,
//             so that is what ask:event / ask:done can match on.
//   byUid   — for the frontend's own follow-up to a turn IT created. `uid` is
//             minted before the turn is appended, so it names that exact row
//             no matter how the array has been spliced since.
//
// byUid rather than a positional heuristic — "the last turn still waiting for
// an id" — which is only correct while at most one ask per thread is ever in
// flight. See patchTurnByUid for what goes wrong when that holds only by UI
// convention rather than by construction.
export type QaThreads = Record<string, QaTurn[]>;

// A per-process nonce, mixed into every minted uid.
//
// The counter alone is NOT enough, and the reason mirrors run.procNonce in the
// engine: it restarts at 0 on every launch, while `uid` IS PERSISTED with the
// thread — persist() in qaPersist.ts stringifies whole turn objects, so a saved
// .qa.json carries "t1", "t2", … verbatim (check one on disk; they are there).
//
// So a thread saved in an earlier session comes back holding "t1", the first
// question asked this session mints "t1" too, and patchTurnByUid's findIndex
// takes the FIRST match — the older turn. Its stored answer is then overwritten
// on ask:done and re-persisted, while the real new turn keeps askId "" and
// `asking` forever, which wedges QaDock's composer (busy = any turn asking).
// The nonce makes each session's ids disjoint from every other session's.
//
// Not a security boundary, exactly like procNonce: this only has to make two
// launches improbable to coincide, so Math.random is the right amount of
// machinery.
const uidNonce = Math.random().toString(36).slice(2, 8);
let turnUid = 0;

/**
 * Mint a stable row identity for a new Q&A turn.
 *
 * Two jobs: QaDock keys rows by it (turns are individually deletable, and an
 * index key makes React reuse a row's instance for a different turn after a
 * splice), and beginAsk names the exact row to attach the engine's askId to
 * once it replies. Minted before the turn is appended, since askId is "" until
 * then.
 */
export const nextTurnUid = () => `t${uidNonce}-${++turnUid}`;

// Returns the SAME object when there is nothing to change, so a functional
// setState updater can bail out without forcing a re-render.
function patchWhere(
  threads: QaThreads,
  key: string,
  match: (t: QaTurn) => boolean,
  patch: Partial<QaTurn>,
): QaThreads {
  const turns = threads[key];
  if (!turns) return threads;
  const i = turns.findIndex(match);
  if (i < 0) return threads;
  const next = [...turns];
  next[i] = { ...next[i], ...patch };
  return { ...threads, [key]: next };
}

/** Patch the turn an engine event names. */
export function patchTurnByAskId(
  threads: QaThreads,
  key: string,
  askId: string,
  patch: Partial<QaTurn>,
): QaThreads {
  // An in-flight turn's askId is "" until beginAsk attaches the engine's id,
  // so an event with no id would otherwise patch whichever waiting turn comes
  // first — one question's answer under another. No id, no match.
  if (!askId) return threads;
  return patchWhere(threads, key, (t) => t.askId === askId, patch);
}

/**
 * Patch the turn with this exact identity, or nothing if it is gone.
 *
 * The identity match is what makes a deleted turn a no-op instead of a
 * mis-attach. Scanning backwards for "the last turn still asking with no
 * askId" looks equivalent, because the composer blocks a second question
 * while any turn is in flight — but deleting the in-flight turn clears that
 * block while its `run()` promise is still unresolved. The next question would
 * then become the only candidate, capture the deleted turn's askId, receive
 * the deleted question's answer — and the real run's own terminal event would
 * match no turn at all, leaving a row spinning `asking` forever and re-blocking
 * the composer permanently.
 */
export function patchTurnByUid(
  threads: QaThreads,
  key: string,
  uid: string,
  patch: Partial<QaTurn>,
): QaThreads {
  return patchWhere(threads, key, (t) => t.uid === uid, patch);
}

// --- Persistence as state, not as a side effect inside an updater -----------
//
// A thread is written to disk when a turn reaches a terminal state (answered,
// failed, its citations verified) or is deleted. The obvious place for that
// write was inside the setState updater that produced the new thread — the
// updater is where `next` exists — but an updater must be pure: React may run
// one twice (StrictMode does, deliberately — and main.tsx renders under it),
// so a write there would run twice. This reducer records the INTENT to write
// as state (`pending`), holding the exact turns to persist, and useQaThreads
// flushes it
// from an effect after commit. The snapshot (turns, not just the key) keeps a
// write attributed to the thread that produced it even if the same key is
// reset for another project in the same batch.
export type QaPersistReason = "save" | "delete";

export interface QaPendingWrite {
  projId: string;
  key: string;
  turns: QaTurn[];
  reason: QaPersistReason;
}

export interface QaThreadsState {
  threads: QaThreads;
  pending: QaPendingWrite[];
}

export type QaThreadsAction =
  // Plain state change, nothing persisted (activity lines, loads, resets).
  | { type: "set"; updater: QaThreads | ((t: QaThreads) => QaThreads) }
  // Change + persist thread `key` — but only if the updater changed anything.
  // An updater that returns its input (patchWhere's no-match) queues NOTHING:
  // that is the guard against serializing a thread an event no longer belongs
  // to (see useEngineEvents' ask:done).
  | {
      type: "commit";
      projId: string;
      key: string;
      reason: QaPersistReason;
      updater: (t: QaThreads) => QaThreads;
    }
  // The first `count` pending writes have been handed to the store.
  | { type: "flushed"; count: number };

export const EMPTY_QA_THREADS: QaThreadsState = { threads: {}, pending: [] };

export function qaThreadsReducer(
  state: QaThreadsState,
  action: QaThreadsAction,
): QaThreadsState {
  switch (action.type) {
    case "set": {
      const next =
        typeof action.updater === "function"
          ? action.updater(state.threads)
          : action.updater;
      return next === state.threads ? state : { ...state, threads: next };
    }
    case "commit": {
      const next = action.updater(state.threads);
      if (next === state.threads) return state;
      return {
        threads: next,
        pending: [
          ...state.pending,
          {
            projId: action.projId,
            key: action.key,
            reason: action.reason,
            turns: next[action.key] ?? [],
          },
        ],
      };
    }
    case "flushed":
      return action.count <= 0
        ? state
        : { ...state, pending: state.pending.slice(action.count) };
  }
}

/**
 * One write per thread out of a pending list: the LAST snapshot for each
 * (project, key) wins, since it is the state the screen shows. Two saves of
 * the same thread in one flush would otherwise race with only the later one
 * correct.
 */
export function latestWrites(pending: QaPendingWrite[]): QaPendingWrite[] {
  const byThread = new Map<string, QaPendingWrite>();
  for (const w of pending) byThread.set(`${w.projId} ${w.key}`, w);
  return [...byThread.values()];
}

// --- Restoring a saved thread ------------------------------------------------
//
// A thread is persisted whenever ANY of its turns reaches a terminal state, so
// the snapshot can hold another turn still `asking` — and after a relaunch no
// process is answering it. Restored verbatim, QaDock's busy rule ("any turn
// asking") kept the composer disabled behind a spinner until the user found and
// deleted the row. The shape is validated too (the store only backstops size):
// a sidecar holding anything but an array of {q: string} objects reaches
// .some/.filter in the dock and throws at render.
export const RELAUNCH_INTERRUPTED = "Interrupted by a relaunch — ask again.";

export function parseSavedTurns(json: string, mint: () => string = nextTurnUid): QaTurn[] {
  let v: unknown;
  try {
    v = JSON.parse(json);
  } catch {
    return [];
  }
  if (!Array.isArray(v)) return [];
  const out: QaTurn[] = [];
  for (const raw of v) {
    if (!raw || typeof raw !== "object") continue;
    const t = raw as Record<string, unknown>;
    if (typeof t.q !== "string") continue;
    const turn: QaTurn = {
      // A legacy turn saved before uids existed gets one now, so rows key and
      // delete by identity like every other turn.
      uid: typeof t.uid === "string" && t.uid ? t.uid : mint(),
      // An askId from another process can match nothing in this one.
      askId: "",
      q: t.q,
      asking: false,
    };
    if (typeof t.a === "string") turn.a = t.a;
    if (typeof t.cost === "number") turn.cost = t.cost;
    if (typeof t.tokens === "number") turn.tokens = t.tokens;
    if (typeof t.model === "string") turn.model = t.model;
    if (typeof t.error === "string") turn.error = t.error;
    if (t.citeStatus && typeof t.citeStatus === "object")
      turn.citeStatus = t.citeStatus as QaTurn["citeStatus"];
    if (t.asking === true && !turn.a) turn.error = RELAUNCH_INTERRUPTED;
    out.push(turn);
  }
  return out;
}

// --- Terminal ask events -----------------------------------------------------
//
// The patch a terminal ask event applies to its turn, shared by the live
// handler (useEngineEvents) and the late replay (useQaActions.beginAsk): the
// engine emits from a goroutine started BEFORE Ask returns, so a terminal
// event can in principle reach the frontend before the askId is attached to
// its turn — matching nothing, and leaving the turn asking forever. The event
// layer remembers recent terminals by askId; beginAsk replays one it finds.
export function askTerminalPatch(s: AskStatus, kind: "done" | "error"): Partial<QaTurn> {
  if (kind === "error") return { error: s.error ?? "failed", asking: false, activity: undefined };
  return {
    a: s.answer ?? "",
    cost: s.cost_usd,
    model: s.model,
    tokens: (s.tokens_in ?? 0) + (s.tokens_out ?? 0) + (s.tokens_cached ?? 0),
    asking: false,
    activity: undefined,
  };
}

export interface RecentAskTerminal {
  kind: "done" | "error";
  status: AskStatus;
  // The answer's verified citations, attached when VerifyText resolves while
  // the terminal is still remembered — i.e. before beginAsk's replay. The
  // live commit of that result matched no turn then (the askId was not yet
  // attached), so the replay applies it from here (lateAskPatch).
  citeStatus?: QaTurn["citeStatus"];
}

/** Attach a verification result to a remembered terminal; false when the
 * terminal is no longer remembered (already replayed, or evicted). */
export function attachAskCiteStatus(
  recent: Map<string, RecentAskTerminal>,
  askId: string,
  citeStatus: NonNullable<QaTurn["citeStatus"]>,
): boolean {
  const late = recent.get(askId);
  if (!late) return false;
  late.citeStatus = citeStatus;
  return true;
}

/** The patch beginAsk's replay applies: the terminal's own patch plus the
 * citations verified in the meantime, when there are any. */
export function lateAskPatch(late: RecentAskTerminal): Partial<QaTurn> {
  const patch = askTerminalPatch(late.status, late.kind);
  return late.citeStatus ? { ...patch, citeStatus: late.citeStatus } : patch;
}

// Where the turn an ask event names stands in the thread map, read by the
// event layer BEFORE it starts the answer's citation sweep (a git subprocess
// fan-out, VerifyText):
//   attached    — a turn carries this askId: the live commits will match it.
//   awaiting-id — no turn carries it yet, but one in this thread is still
//                 asking with no id: beginAsk has not attached the engine's
//                 id (the event outran the Ask round trip). Worth verifying —
//                 the replay applies the result.
//   gone        — neither: the thread was reset (a project switch) or the
//                 turn deleted. Nothing will ever show the result, so the
//                 sweep is not started.
export type AskTurnState = "attached" | "awaiting-id" | "gone";
export function askTurnState(threads: QaThreads, key: string, askId: string): AskTurnState {
  const turns = threads[key];
  if (!turns || !askId) return "gone";
  if (turns.some((t) => t.askId === askId)) return "attached";
  if (turns.some((t) => t.asking && !t.askId)) return "awaiting-id";
  return "gone";
}

// Bounded memory of recent terminal ask events, newest kept (a Map preserves
// insertion order, so the oldest key is the first). Small: the window it
// covers is one IPC round trip.
export const RECENT_ASK_TERMINALS = 50;
export function rememberAskTerminal(
  recent: Map<string, RecentAskTerminal>,
  kind: "done" | "error",
  status: AskStatus,
): void {
  recent.delete(status.ask_id);
  recent.set(status.ask_id, { kind, status });
  while (recent.size > RECENT_ASK_TERMINALS) {
    const oldest = recent.keys().next().value;
    if (oldest === undefined) break;
    recent.delete(oldest);
  }
}

