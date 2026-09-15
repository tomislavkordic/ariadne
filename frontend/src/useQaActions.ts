// The shell's Q&A actions: asking (report-scoped and codebase-wide),
// cancelling, deleting and exporting turns, plus loading a report's persisted
// thread when it opens. useQaThreads owns the thread state — this hook
// receives it with the setters and returns the handlers; the project-wide
// thread's load stays in App's project-switch effect, which owns the epoch
// guard it depends on. The streamed ask:* events land in useEngineEvents.
import { useEffect, useRef } from "react";
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { AskProject, AskReport, CancelRun, ExportAnswer, LoadQA } from "./api";
import {
  lateAskPatch,
  nextTurnUid,
  parseSavedTurns,
  patchTurnByAskId,
  patchTurnByUid,
  type RecentAskTerminal,
} from "./qaThread";
import { QA_HISTORY_TURNS } from "./qaPersist";
import type { CommitQaThread } from "./useQaThreads";
import type { QaTurn } from "./types";
import type { ConfirmReq } from "./overlay";

export interface QaActionDeps {
  projectId: string;
  reportId: string;
  qaThreads: Record<string, QaTurn[]>;
  setQaThreads: Dispatch<SetStateAction<Record<string, QaTurn[]>>>;
  // Change a thread and persist it after commit (the delete path).
  commitQaThread: CommitQaThread;
  // Turn uids deleted before their askId landed — beginAsk cancels them the
  // moment the id arrives (see deleteQaTurn).
  pendingCancels: MutableRefObject<Set<string>>;
  // Terminal ask events by askId, kept by useEngineEvents: one that landed
  // before beginAsk could attach the id is replayed there (qaThread.ts,
  // askTerminalPatch).
  recentAskTerminals: MutableRefObject<Map<string, RecentAskTerminal>>;
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >;
  // The confirmation queue (invariant 20): deleting an ANSWERED turn is gated,
  // like deleting a report — the answer was a paid agent call.
  askConfirm: (c: ConfirmReq) => void;
  dropConfirm: () => void;
}

export function useQaActions({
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
}: QaActionDeps) {
  // The thread map as of the latest render, for handlers that run later than
  // the render that created them (a delete confirmed after other turns moved).
  // The other readers below (historyFor, deleteQaTurn's answered check) read
  // the render closure's `qaThreads` on purpose: each runs synchronously in
  // the click that created it, so the closure IS the latest render. Only
  // removeQaTurn can run after a confirmation, which is why it alone reads
  // the ref.
  const threadsRef = useRef(qaThreads);
  threadsRef.current = qaThreads;
  // Load a report's persisted Q&A when it opens — but never clobber a thread
  // already in memory (e.g. one with an in-flight question), so switching
  // away and back mid-answer doesn't drop it.
  useEffect(() => {
    if (!reportId || !projectId) return;
    let live = true;
    LoadQA(projectId, reportId)
      .then((json) => {
        if (!live || !json) return;
        // Validated and settled (parseSavedTurns): a turn saved mid-ask comes
        // back as failed, not as `asking` — which would keep the composer
        // disabled behind a spinner nothing is answering.
        const turns = parseSavedTurns(json);
        setQaThreads((t) => (t[reportId] ? t : { ...t, [reportId]: turns }));
      })
      // Covers a failed read. Silent, this renders an EMPTY thread over saved
      // history — and re-asking an already-answered question is a billed agent
      // invocation. (A corrupt sidecar is not an error here: parseSavedTurns
      // keeps what it can and drops the rest.)
      .catch((e) => {
        if (live)
          setNotice({
            msg: `Couldn't load this report's saved Q&A thread: ${e}`,
            kind: "err",
          });
      });
    return () => {
      live = false;
    };
  }, [reportId, projectId, setQaThreads, setNotice]);

  // Add a question turn to thread `key`, then attach the engine's askId once it
  // returns so streamed ask:* events can find it. `key` is a reportId for a
  // report follow-up, or "" for the codebase-wide thread.
  const beginAsk = async (
    key: string,
    question: string,
    run: () => Promise<string>,
  ) => {
    // uid is minted HERE — before the append, and outside the updater — for two
    // reasons: QaDock keys rows by it (turns are individually deletable, and an
    // index key makes React reuse a row's instance for a different turn after a
    // splice), and `attach` below needs to name this exact row once the engine
    // replies. It is not derived from askId, which is "" until then.
    const uid = nextTurnUid();
    setQaThreads((t) => ({
      ...t,
      [key]: [...(t[key] ?? []), { uid, askId: "", q: question, asking: true }],
    }));
    const attach = (patch: Partial<QaTurn>) =>
      setQaThreads((t) => patchTurnByUid(t, key, uid, patch));
    try {
      const askId = await run();
      // The turn can be deleted during this round trip, and deleteQaTurn cannot
      // cancel what has no askId yet — so it parks the uid and the cancellation
      // happens here. Without it the run finishes and bills with nothing on
      // screen left to stop it.
      if (pendingCancels.current.delete(uid)) {
        // A FAILED cancel must be audible: the turn is already gone from the
        // screen, so a silently surviving run keeps billing with nothing left
        // to stop it.
        CancelRun(askId).catch((e) =>
          setNotice({
            msg: `Couldn't cancel the deleted question's run: ${e}`,
            kind: "err",
          }),
        );
        return;
      }
      attach({ askId });
      // The engine emits from a goroutine started before Ask returned, so a
      // terminal event can already have arrived and matched nothing. Replay it
      // (the event layer remembers recent terminals by askId) — persisted like
      // the live path, since the live path could not have. The patch carries
      // the answer's verified citations too when that sweep has already
      // resolved (lateAskPatch); a sweep still running finds the id attached
      // by the time it commits.
      const late = recentAskTerminals.current.get(askId);
      if (late) {
        recentAskTerminals.current.delete(askId);
        commitQaThread(late.status.project_id, key, "save", (prev) =>
          patchTurnByAskId(prev, key, askId, lateAskPatch(late)),
        );
      }
    } catch (e) {
      pendingCancels.current.delete(uid);
      attach({ asking: false, error: String(e) });
    }
  };

  // The thread's completed exchanges, as the backend's QATurn shape, so a
  // follow-up can resolve "it"/"that" against what was already said. Only
  // answered turns count — one still streaming, or one that errored, is not
  // history. Capped here as well as byte-bounded server-side: a long thread
  // would otherwise ship the whole transcript over the bridge on every ask,
  // and the engine only injects the newest turns anyway.
  const historyFor = (key: string) =>
    (qaThreads[key] ?? [])
      .filter((t) => !t.asking && !t.error && t.a)
      .slice(-QA_HISTORY_TURNS)
      .map((t) => ({ q: t.q, a: t.a ?? "" }));

  // Follow-up about the open report (grounded in that report + the repo).
  const askQuestion = (question: string) => {
    const rid = reportId;
    const projId = projectId;
    if (!rid) return;
    const history = historyFor(rid);
    // Cannot reject: beginAsk catches its own failure into the turn.
    void beginAsk(rid, question, () => AskReport(projId, rid, question, history));
  };

  // Codebase-wide question (grounded in all of the project's reports + the repo).
  const askProject = (question: string) => {
    const projId = projectId;
    if (!projId) return;
    const history = historyFor("");
    void beginAsk("", question, () => AskProject(projId, question, history));
  };

  const cancelAsk = (askId: string) => {
    if (askId)
      CancelRun(askId).catch((e) =>
        setNotice({ msg: `Couldn't cancel: ${e}`, kind: "err" }),
      );
  };

  // Delete one Q&A turn (question + answer) from a thread, then persist the
  // trimmed thread. Cancels the turn first if it's still in flight. A turn
  // that HAS an answer is confirmed first: the answer is a paid, unrecoverable
  // artefact, and the button that removes it is a hover-revealed icon.
  // By uid (the turn's own identity, minted at creation), never by index: the
  // answered case waits on a confirmation, and the thread can change under it
  // — an in-flight turn above failing and being removed, a load landing.
  const deleteQaTurn = (key: string, uid: string) => {
    const turn = qaThreads[key]?.find((t) => t.uid === uid);
    if (turn?.a) {
      askConfirm({
        title: "Delete this Q&A?",
        message:
          "Removes the question and its answer from the thread. The answer was a paid agent call and cannot be recovered — save it as Markdown first if you want to keep it.",
        confirmLabel: "Delete",
        onConfirm: () => {
          dropConfirm();
          removeQaTurn(key, uid);
        },
      });
      return;
    }
    removeQaTurn(key, uid);
  };

  const removeQaTurn = (key: string, uid: string) => {
    const projId = projectId;
    if (!projId) return;
    // Read the thread as it is NOW, not as it was when the confirmation opened.
    const turn = threadsRef.current[key]?.find((t) => t.uid === uid);
    if (turn?.asking) {
      // Already has an id: cancel it outright. Doesn't yet (the AskReport call
      // is still in flight): park the uid so beginAsk cancels it the moment the
      // id lands. Deleting the row is not enough — the engine registered the
      // ask before returning, so it keeps running and keeps billing.
      if (turn.askId) cancelAsk(turn.askId);
      else pendingCancels.current.add(turn.uid);
    }
    // "delete" so a failed write surfaces as a notice (the turn will
    // reappear), not the save path's log line — see useQaThreads.
    commitQaThread(projId, key, "delete", (prev) => {
      const turns = prev[key] ?? [];
      const next = turns.filter((t) => t.uid !== uid);
      return next.length === turns.length ? prev : { ...prev, [key]: next };
    });
  };

  // Save a Q&A answer as a Markdown file. Reports its outcome like every
  // exporter: "saved" notices, "" (canceled dialog) stays silent.
  const exportAnswer = (question: string, answer: string) => {
    ExportAnswer(projectId, question, answer)
      .then((status) => {
        if (status === "saved") setNotice({ msg: "Answer exported.", kind: "ok" });
      })
      .catch((e) => setNotice({ msg: String(e), kind: "err" }));
  };

  return { askQuestion, askProject, cancelAsk, deleteQaTurn, exportAnswer };
}
