import type { QaTurn } from "../types";
import { useEffect, useRef, useState } from "react";
import { Check, Copy, Download, RotateCcw, Send, Trash2, X } from "lucide-react";
import { Markdown } from "../render/Markdown";
import { formatTokens } from "../usage";
import { dragPointer } from "../dragPointer";
import { uiZoom } from "../uiScale";
import { load, save } from "../prefs";
import { draftFor, setDraft } from "../qaDrafts";
import { copyText } from "../copyText";

// Height bounds for the drag-resized dock. The floor keeps the composer and at
// least a line of thread visible; the ceiling stops a drag from swallowing the
// report it is docked under. Mirrors BottomPanel's clampH, which solves the
// same problem for the activity panel.
const DEFAULT_H = 320;
const clampH = (h: number) => Math.min(720, Math.max(180, h));

// A report-scoped follow-up Q&A panel docked below the report: read-only,
// grounded in the report and the repo, and CONVERSATIONAL — useQaActions.ts passes the
// thread's recent answered turns back with each question (historyFor →
// run.conversation), so a follow-up can resolve "it" / "that function" against
// what was already said. Each ask is still one stateless agent invocation; the
// thread lives in the prompt, not in a session. Answers render as Markdown so
// their citations are clickable too.
//
// The composer owns Escape: a draft is cleared first, an empty composer closes
// the dock — and the key never reaches the shell, whose Escape closes the
// REPORT (and with it the dock and whatever was being typed). The draft itself
// lives in qaDrafts.ts per thread, because the two docks share one keyed JSX
// slot and a swap unmounts this component.
export function QaDock({
  threadKey,
  turns,
  showCost = true,
  onAsk,
  onCancel,
  onDeleteTurn,
  onExportAnswer,
  onOpenCitation,
  onNotice,
  onClose,
  takeFocus,
  title = "Ask about this report",
  placeholder = "Ask a question about this report…",
  emptyText = "Ask a follow-up — answered read-only from this report and the repository. Follow-ups keep the thread, so you can build on the last answer. Each question is a paid agent call.",
}: {
  /** The thread this dock shows: a report id, or "" for the codebase-wide one. */
  threadKey: string;
  turns: QaTurn[];
  // Whether a turn's dollar figure renders (Settings → Activity).
  showCost?: boolean;
  onAsk: (q: string) => void;
  onCancel: (askId: string) => void;
  // By uid, never by index: the answered case is confirmed first, and the
  // thread can change under an open confirmation.
  onDeleteTurn: (uid: string) => void;
  // Save one answer as a Markdown file (App.ExportAnswer) — answers are the
  // only knowledge the app produces that otherwise cannot be kept.
  onExportAnswer: (question: string, answer: string) => void;
  onOpenCitation: (file: string, line: number) => void;
  onNotice: (msg: string, kind: "ok" | "err") => void;
  onClose: () => void;
  // Returns true ONCE when the dock was opened by the user's own action (the
  // header toggle, ⌘⇧A, the palette), so the composer takes focus then — and
  // not on the keyed remount that happens when a report is switched with the
  // dock already open, which must leave focus on the report.
  takeFocus?: () => boolean;
  title?: string;
  placeholder?: string;
  emptyText?: string;
}) {
  // Transient "copied" feedback per answer (uid-keyed, like the rows).
  const [copied, setCopied] = useState<string | null>(null);
  // The shared clipboard path (copyText.ts: async API, then the selection
  // fallback); feedback only when a copy actually happened, and a failed one
  // is said — a copy button that silently does nothing is the worst outcome.
  const copyAnswer = (key: string, text: string) => {
    void copyText(text).then((ok) => {
      if (!ok) {
        onNotice("Couldn't copy — clipboard unavailable.", "err");
        return;
      }
      setCopied(key);
      setTimeout(() => setCopied((c) => (c === key ? null : c)), 1500);
    });
  };
  const [q, setQState] = useState(() => draftFor(threadKey));
  const setQ = (text: string) => {
    setQState(text);
    setDraft(threadKey, text);
  };
  const threadRef = useRef<HTMLDivElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (takeFocus?.()) composerRef.current?.focus();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // What assistive tech hears when a turn settles. The activity line patches
  // on every tool event, so it is not a live region; the ANSWER landing is the
  // one change worth announcing.
  const busy = turns.some((t) => t.asking);
  const wasBusy = useRef(busy);
  const [status, setStatus] = useState("");
  useEffect(() => {
    if (wasBusy.current && !busy) {
      const last = turns[turns.length - 1];
      setStatus(last?.error ? "The question failed." : "Answer ready.");
    }
    wasBusy.current = busy;
  }, [busy, turns]);
  // Whether the user is reading the bottom of the thread, sampled on every
  // scroll (user AND programmatic — the autoscroll below keeps it true).
  // Measured BEFORE content grows: reading the distance inside the effect
  // would include the just-appended answer's height and read as "scrolled up".
  const atBottom = useRef(true);
  // Shared by both docks (report and project) under one pref: the preferred
  // reading height is a property of the user, not of which thread is open.
  const [height, setHeight] = useState(() =>
    clampH(Number(load("qaheight", "")) || DEFAULT_H),
  );
  const [dragging, setDragging] = useState(false);

  // Drag the top edge; height grows as the pointer moves up. Mechanics live in
  // dragPointer (shared with the bottom panel and sidebar); this owns the
  // clamp and the qaheight persistence.
  const startResize = (e: React.PointerEvent<HTMLDivElement>) => {
    e.stopPropagation();
    const startY = e.clientY;
    const startH = height;
    let last = startH;
    setDragging(true);
    dragPointer(e, {
      cursor: "row-resize",
      onMove: (ev) => {
        last = clampH(startH + (startY - ev.clientY) / uiZoom()); // zoomed delta → layout px
        setHeight(last);
      },
      onEnd: () => {
        setDragging(false);
        save("qaheight", String(last));
      },
    });
  };

  // Keep the newest turn in view as the thread grows / an answer streams —
  // but only while the user is already at the bottom: the activity line
  // patches on every tool event, and an unconditional scroll pins the thread
  // for the whole ask, making earlier answers unreadable mid-stream.
  useEffect(() => {
    const el = threadRef.current;
    if (el && atBottom.current) el.scrollTop = el.scrollHeight;
  }, [turns]);

  const submit = () => {
    const text = q.trim();
    if (!text || busy) return;
    // Your own question always comes into view, wherever you were reading.
    atBottom.current = true;
    onAsk(text);
    setQ("");
  };

  // A failed turn's question back into the composer, ready to send again.
  const askAgain = (question: string) => {
    setQ(question);
    composerRef.current?.focus();
  };

  return (
    <section className="qa-dock" style={{ height }} aria-label={title}>
      <span className="sr-only" role="status">
        {status}
      </span>
      <div
        className={`qa-resize ${dragging ? "dragging" : ""}`}
        title="Drag to resize"
        onPointerDown={startResize}
      />
      <div className="qa-head">
        <span className="side-title">{title}</span>
        <button className="icon-btn" title="Close Q&A" onClick={onClose}>
          <X size={13} />
        </button>
      </div>

      <div
        className="qa-thread"
        ref={threadRef}
        onScroll={(e) => {
          const el = e.currentTarget;
          atBottom.current =
            el.scrollHeight - el.scrollTop - el.clientHeight < 60;
        }}
      >
        {turns.length === 0 && (
          <p className="muted small-text qa-empty">{emptyText}</p>
        )}
        {/* Keyed by identity, not index: turns are individually deletable, and an
            index key makes React reuse a row's instance for a different turn
            after a splice. */}
        {turns.map((t, i) => (
          <div className="qa-turn" key={t.uid}>
            <div className="qa-q-row">
              <button
                className="qa-del"
                title="Delete this Q&A"
                onClick={() => onDeleteTurn(t.uid)}
              >
                <Trash2 size={12} />
              </button>
              <div className="qa-q">{t.q}</div>
            </div>
            {t.a != null ? (
              <div className="qa-a">
                <Markdown
                  source={t.a}
                  onOpenCitation={onOpenCitation}
                  citeStatus={t.citeStatus}
                />
                <div className="qa-answer-actions">
                  <button
                    className="icon-btn"
                    title="Copy answer"
                    onClick={() => copyAnswer(t.uid, t.a!)}
                  >
                    {copied === t.uid ? (
                      <Check size={12} />
                    ) : (
                      <Copy size={12} />
                    )}
                  </button>
                  <button
                    className="icon-btn"
                    title="Save answer as Markdown…"
                    onClick={() => onExportAnswer(t.q, t.a!)}
                  >
                    <Download size={12} />
                  </button>
                </div>
              </div>
            ) : t.error ? (
              <div className="qa-a qa-err">
                {t.error}
                <div className="qa-answer-actions">
                  <button
                    className="icon-btn"
                    title="Ask again — puts the question back in the composer"
                    onClick={() => askAgain(t.q)}
                  >
                    <RotateCcw size={12} />
                  </button>
                </div>
              </div>
            ) : (
              <div className="qa-working">
                <span className="mono small-text">{t.activity || "working…"}</span>
                {t.askId && (
                  <button className="link" onClick={() => onCancel(t.askId)}>
                    Cancel
                  </button>
                )}
              </div>
            )}
            {/* What the turn consumed. Each part is gated on its own, so an
                agent that reports tokens but not money still shows its tokens
                and model instead of the whole line vanishing with the cost. */}
            {((showCost && (t.cost ?? 0) > 0) || (t.tokens ?? 0) > 0 || t.model) && (
              <div
                className="qa-cost mono muted small-text"
                title="What this answer cost — the agent CLI's API-rate equivalent; on subscription auth, a consumption meter, not a bill."
              >
                {[
                  showCost && (t.cost ?? 0) > 0 ? `$${t.cost!.toFixed(3)}` : "",
                  (t.tokens ?? 0) > 0 ? `${formatTokens(t.tokens!)} tok` : "",
                  t.model ?? "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
            )}
          </div>
        ))}
      </div>

      <div className="qa-composer">
        <textarea
          ref={composerRef}
          value={q}
          placeholder={placeholder}
          aria-label={placeholder}
          rows={2}
          onChange={(e) => setQ(e.currentTarget.value)}
          onKeyDown={(e) => {
            // Enter sends; Shift+Enter inserts a newline. isComposing: the
            // Enter that confirms an IME conversion must not fire a PAID ask
            // with a half-composed question.
            if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              submit();
            } else if (e.key === "Escape") {
              // Consumed here (stopPropagation reaches the document listener):
              // the shell's Escape closes the REPORT. A draft clears first; an
              // empty composer closes the dock.
              e.preventDefault();
              e.stopPropagation();
              if (q) setQ("");
              else onClose();
            }
          }}
        />
        <button className="primary" disabled={!q.trim() || busy} onClick={submit}>
          <Send size={13} /> Ask
        </button>
      </div>
    </section>
  );
}
