import { useCallback, useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { tabKeyNav } from "../tabKeyNav";
import { useMenuFocusReturn } from "../menuFocusReturn";
import { usePopoverClose } from "../usePopoverClose";
import {
  BadgeCheck,
  Check,
  Circle,
  Copy,
  Download,
  FileDown,
  FilePen,
  FileUp,
  FoldHorizontal,
  FolderOpen,
  Globe,
  History,
  MessageSquare,
  MoreVertical,
  GitCompareArrows,
  Pin,
  PinOff,
  RefreshCw,
  Search,
  StickyNote,
  Trash2,
  TriangleAlert,
  UnfoldHorizontal,
  X,
} from "lucide-react";
import {
  ExportPDF,
  ExportReport,
  ExportStatic,
  RevealReport,
  VerifyCitations,
} from "../api";
import type {
  CitationReport,
  ReportBody,
  ReportMeta,
  Review,
} from "../types";
import { Markdown } from "../render/Markdown";
import { Mermaid } from "../render/Mermaid";
import { Json } from "../render/Json";
import { ago } from "../ago";
import {
  formatDuration,
  formatTokens,
  tokensTooltip,
  totalUsage,
} from "../usage";
import { buildStaticHtml } from "../render/exportHtml";
import { citeBadge } from "../citeBadge";
import { menuKeyNav } from "../menuKeyNav";
import { MOD, revealLabel, UA } from "../platform";
import { DiagramModal } from "./DiagramModal";
import { reportOriginBadge } from "../moduleOrigin";
import { load, save } from "../prefs";
import { copyText } from "../copyText";
import { useFindInDoc } from "../useFindInDoc";
import { FindBar } from "./FindBar";
import { useHeadings } from "../useHeadings";
import { SectionsMenu } from "./SectionsMenu";
import { jumpToBrokenCite } from "../citeJump";

// The report pane: header (stamp, usage chips, citation badge, review mark,
// history/sections/find, actions menu), sibling tabs for a multi-output run, and
// the body rendered by kind. It owns only view-local state — find bar, menus,
// note draft, citation verification — while every fact it shows and every action
// it triggers arrives as a prop from app.tsx, which remains the state owner.
// Focus return for the header menus (Select.tsx's backstop, generalized):
// each menu autofocuses an item on open (menuKeyNav needs focus inside the
// menu), so closing it — Escape, or activating an item — unmounts the focused
// node and drops focus to <body>, losing the reader's Tab position. Deferred
// past the browser's default mousedown focusing: checked synchronously it
// wins races it must lose — a click on another focusable control focuses
// that control only after this effect has run.

export function ReportView({
  report,
  showCost,
  vintage,
  history,
  siblings,
  onOpenReport,
  review,
  onSetReview,
  findSeed,
  onFindSeedUsed,
  readable,
  onReadable,
  onClose,
  onDelete,
  onRegenerate,
  onPublish,
  onMarkUnread,
  pinned,
  onTogglePin,
  baselineActions,
  onOpenCode,
  onNotice,
  onLog,
  qaOpen,
  onToggleQa,
  modeKey,
}: {
  report: ReportBody;
  vintage: boolean;
  history: ReportMeta[]; // all runs of this module, newest-first
  siblings: ReportMeta[]; // other outputs from the same run (architecture → context + container)
  onOpenReport: (id: string) => void;
  review: Review;
  onSetReview: (reviewed: boolean, note: string) => Promise<boolean>;
  findSeed: string; // when set, open the find bar pre-filled with this text
  onFindSeedUsed: () => void;
  readable: boolean;
  onReadable: (v: boolean) => void;
  onClose: () => void;
  onDelete: (m: ReportMeta) => void;
  onRegenerate: (moduleId: string) => void;
  // Publish to the repo — the SHELL owns it, because it knows whether a
  // published copy already exists at another commit and confirms before
  // overwriting a teammate's file (invariant 12).
  onPublish: (m: ReportMeta) => void;
  // Clears the read mark(s) for this report's identity — "come back to this
  // later". The report stays open; the sidebar dot and unread count return.
  onMarkUnread: () => void;
  // Whether the header's cost chip renders at all (Settings → Activity).
  showCost: boolean;
  // Whether this report's identity is pinned to the top of the sidebar list,
  // and the toggle (the same pin the sidebar row offers on hover).
  pinned: boolean;
  onTogglePin: () => void;
  // Drift modules that can baseline on THIS report's run ("<name> from this
  // baseline") — computed by the shell from spec data; empty hides the entries.
  baselineActions: { label: string; onRun: () => void }[];
  // Opens the in-app source viewer for a cited file:line; the report passes its
  // own SHA so the cited line is shown at the commit the report reflects.
  onOpenCode: (file: string, line: number, sha: string) => void;
  onNotice: (msg: string, kind: "ok" | "err") => void;
  // Activity-panel warn line for background failures too quiet for a notice
  // (currently the citation check).
  onLog: (msg: string) => void;
  qaOpen: boolean;
  onToggleQa: () => void;
  modeKey: string;
}) {
  const m = report.meta;
  // What this report cost to produce. Each figure renders only when the agent
  // reported it, so an older report — or one from an agent that reports tokens
  // but not money — simply shows less, never "$0.00" or "0 tok".
  const usage = useMemo(() => totalUsage([m]), [m]);
  // Citation clicks open the source viewer at this report's own commit, so the
  // cited line matches the report — not whatever the working tree holds now.
  const openCite = useCallback(
    (file: string, line: number) => onOpenCode(file, line, m.sha),
    [onOpenCode, m.sha],
  );
  const [menuOpen, setMenuOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState<{ source: string; caption: string } | null>(null);
  const [citeReport, setCiteReport] = useState<CitationReport | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [noteOpen, setNoteOpen] = useState(false);
  const [noteDraft, setNoteDraft] = useState(review.note ?? "");
  const bodyRef = useRef<HTMLDivElement>(null);
  // ⌘F and the Sections menu are the shared document tools (useFindInDoc,
  // useHeadings + SectionsMenu) — the published pane mounts the same ones.
  const find = useFindInDoc(bodyRef, report.body, modeKey, {
    seed: findSeed,
    onSeedUsed: onFindSeedUsed,
  });
  const { headings, jump } = useHeadings(bodyRef, report.body, modeKey);

  // The two header menus' toggles, for the focus-return backstop above.
  const historyBtnRef = useRef<HTMLButtonElement>(null);
  const menuBtnRef = useRef<HTMLButtonElement>(null);
  useMenuFocusReturn(historyOpen, historyBtnRef);
  useMenuFocusReturn(menuOpen, menuBtnRef);
  // The header popovers close on an outside press and own their Escape (the
  // find bar does too, in useFindInDoc): the shell's document-level handler
  // stands down on their classes (`.report-menu`, `.history-menu`), then
  // these close them — without that, Escape would close the whole report
  // under a still-painted menu. Both can be open at once (keyboard), and one
  // Escape closes both.
  usePopoverClose(menuOpen, ".report-menu-wrap", () => setMenuOpen(false));
  usePopoverClose(historyOpen, ".history-wrap", () => setHistoryOpen(false));

  // Re-seed the note editor from the loaded review — on report change AND when
  // the review arrives/changes later (reviews load async and independently of
  // the report body, so a report can mount before its review is known). Skip
  // while the panel is open so a late load can't clobber an in-progress edit.
  useEffect(() => {
    if (!noteOpen) setNoteDraft(review.note ?? "");
  }, [m.id, review.note, noteOpen]);

  // ReportView is reused across reports; close the note panel on report change.
  useEffect(() => {
    setNoteOpen(false);
  }, [m.id]);

  // onLog rides in a ref so the verify effect below depends only on the
  // report's identity: the shell passes an inline arrow, so its identity
  // changes on every App render — and App re-renders once a second while a
  // run is in flight (the elapsed clock). With onLog in the dep array the
  // effect would re-fire each tick, clearing and re-verifying the citations
  // pill in a visible flicker — and each re-verification is a fresh git
  // sweep (up to maxVerifiedFiles subprocesses).
  const onLogRef = useRef(onLog);
  useEffect(() => {
    onLogRef.current = onLog;
  });

  // Verify this report's file:line citations against the commit it was
  // generated at (markdown only). The result feeds status classes baked
  // into the rendered html so broken citations stand out.
  useEffect(() => {
    setCiteReport(null);
    if (m.kind !== "markdown") return;
    let live = true;
    VerifyCitations(m.project_id, m.id)
      .then((r) => live && setCiteReport(r))
      // The chip staying absent is the right UI for "didn't check" (invariant
      // 09), but the failure must not be invisible everywhere: a systematically
      // failing verifier would otherwise be undiagnosable.
      .catch((e) => onLogRef.current(`citation check failed for ${m.id}: ${e}`));
    return () => {
      live = false;
    };
  }, [m.id, m.kind, m.project_id]);

  // Stable identity so Markdown's html memo only re-bakes when results change.
  const citeStatus = useMemo(() => {
    const map: Record<string, { status: string; resolved?: string }> = {};
    for (const r of citeReport?.results ?? [])
      map[`${r.file}:${r.line}`] = { status: r.status, resolved: r.resolved };
    return map;
  }, [citeReport]);

  // The shared clipboard path (copyText.ts) — the same two routes the Q&A
  // dock's Copy takes, so the two cannot succeed and fail differently.
  const copyRaw = async () => {
    const ok = await copyText(report.body);
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } else {
      // Reports its outcome like every other action in this menu.
      onNotice("Couldn't copy — clipboard unavailable.", "err");
    }
    setMenuOpen(false);
  };

  return (
    <div className={`report ${readable ? "readable" : "fullwidth"}`}>
      <div className="report-head">
        <h1>{m.title}</h1>
        <div className="report-actions">
          {history.length > 1 && (
            <div className="history-wrap">
              <button
                ref={historyBtnRef}
                className={`icon-btn ${historyOpen ? "active" : ""}`}
                title={`History — ${history.length} runs`}
                aria-haspopup="menu"
                aria-expanded={historyOpen}
                onClick={() => setHistoryOpen((v) => !v)}
              >
                <History size={14} />
              </button>
              {historyOpen && (
                <div className="history-menu" role="menu" onKeyDown={menuKeyNav}>
                  {history.map((r) => (
                    <div
                      key={r.id}
                      role="presentation"
                      className={`history-row ${r.id === m.id ? "current" : ""}`}
                    >
                      <button
                        className="history-open"
                        role="menuitem"
                        // Focus must land INSIDE the menu on open: menuKeyNav
                        // listens on the container, so with focus still on the
                        // toggle the promised arrow keys do nothing.
                        autoFocus={r.id === m.id}
                        title={r.id === m.id ? "Current run" : "Open this run"}
                        onClick={() => {
                          setHistoryOpen(false);
                          if (r.id !== m.id) onOpenReport(r.id);
                        }}
                      >
                        <span className="stamp mono">{r.sha.slice(0, 7)}</span>
                        {r.dirty && (
                          <span
                            className="dirty-mark"
                            title="Generated from a working tree with uncommitted changes"
                          >
                            <FilePen size={11} />
                          </span>
                        )}
                        <span
                          className="mono muted small-text"
                          title={new Date(r.created_at).toLocaleString()}
                        >
                          {new Date(r.created_at).toLocaleString([], {
                            month: "short",
                            day: "numeric",
                            hour: "2-digit",
                            minute: "2-digit",
                          })}
                        </span>
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
          <SectionsMenu headings={headings} onJump={jump} />
          <button
            className={`icon-btn ${find.open ? "active" : ""}`}
            title={`Find in report (${MOD}F)`}
            aria-pressed={find.open}
            onClick={find.toggle}
          >
            <Search size={14} />
          </button>
          {m.kind === "markdown" && (
            <button
              className={`icon-btn ${qaOpen ? "active" : ""}`}
              title="Ask about this report"
              aria-pressed={qaOpen}
              onClick={onToggleQa}
            >
              <MessageSquare size={14} />
            </button>
          )}
          <button
            className={`icon-btn ${noteOpen || review.note ? "active" : ""}`}
            title={review.note ? "Reviewer note" : "Add a reviewer note"}
            aria-pressed={noteOpen}
            onClick={() => setNoteOpen((v) => !v)}
          >
            <StickyNote size={14} />
          </button>
          <button
            className={`icon-btn reviewed-btn ${review.reviewed ? "reviewed" : ""}`}
            title={
              review.reviewed
                ? `Reviewed ${ago(review.reviewed_at)} — click to unmark`
                : "Mark reviewed (checked & trusted)"
            }
            aria-pressed={review.reviewed}
            onClick={() => onSetReview(!review.reviewed, review.note ?? "")}
          >
            <BadgeCheck size={14} />
          </button>
          <div className="report-menu-wrap">
            <button
              ref={menuBtnRef}
              className={`icon-btn ${menuOpen ? "active" : ""}`}
              title="Report actions"
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={() => setMenuOpen((v) => !v)}
            >
              <MoreVertical size={14} />
            </button>
            {menuOpen && (
              <div className="report-menu" role="menu" onKeyDown={menuKeyNav}>
                {vintage && (
                  <button
                    className="report-menu-item"
                    role="menuitem"
                    autoFocus
                    title="Run this module again at the current commit — a paid agent run"
                    onClick={() => {
                      onRegenerate(m.module_id);
                      setMenuOpen(false);
                    }}
                  >
                    <RefreshCw size={13} />
                    Regenerate at HEAD
                  </button>
                )}
                {baselineActions.map((a, i) => (
                  <button
                    key={a.label}
                    className="report-menu-item"
                    role="menuitem"
                    autoFocus={!vintage && i === 0}
                    title="Measure drift from this run's commit to the working tree — a paid agent run"
                    onClick={() => {
                      a.onRun();
                      setMenuOpen(false);
                    }}
                  >
                    <GitCompareArrows size={13} />
                    {a.label}
                  </button>
                ))}
                {/* Menu order, by what the item DOES to the report: generate
                    (paid — regenerate, drift from this baseline) · curate (pin,
                    unread) · view (width, a global preference) · then the
                    export/publish/delete groups below. Each group is separated
                    so a paid action never sits flush against a free mark. */}
                {(vintage || baselineActions.length > 0) && (
                  <div className="report-menu-sep" />
                )}
                <button
                  className="report-menu-item"
                  role="menuitem"
                  autoFocus={!vintage && baselineActions.length === 0}
                  title={
                    pinned
                      ? "Remove this report from the top of the sidebar list"
                      : "Keep this report at the top of the sidebar list, whatever the sort"
                  }
                  onClick={() => {
                    onTogglePin();
                    setMenuOpen(false);
                  }}
                >
                  {pinned ? <PinOff size={13} /> : <Pin size={13} />}
                  {pinned ? "Unpin" : "Pin to top"}
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  title="Bring back the unread dot so this report resurfaces later. It stays open now; opening it again marks it read as usual."
                  onClick={() => {
                    onMarkUnread();
                    setMenuOpen(false);
                  }}
                >
                  <Circle size={13} />
                  Mark as unread
                </button>
                <div className="report-menu-sep" />
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    onReadable(!readable);
                    setMenuOpen(false);
                  }}
                >
                  {readable ? (
                    <UnfoldHorizontal size={13} />
                  ) : (
                    <FoldHorizontal size={13} />
                  )}
                  {readable ? "Full width" : "Readable width"}
                </button>
                <div className="report-menu-sep" />
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={copyRaw}
                >
                  {copied ? <Check size={13} /> : <Copy size={13} />}
                  {copied ? "Copied" : "Copy raw source"}
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    // Reports its outcome like every other action in this menu.
                    // Fire-and-forget here turns a failed write (a read-only
                    // volume, a full disk) into an unhandled rejection the user
                    // never hears about.
                    ExportReport(m.project_id, m.id)
                      .then((status) => {
                        if (status === "saved")
                          onNotice("Exported report source.", "ok");
                        // "" means the save dialog was cancelled — say nothing.
                      })
                      .catch((e) => onNotice(`Couldn't export: ${e}`, "err"));
                  }}
                >
                  <Download size={13} />
                  Export source…
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  title="Write this report to .clew/reports in the repository, for the team to commit"
                  onClick={() => {
                    setMenuOpen(false);
                    onPublish(m);
                  }}
                >
                  <FileUp size={13} />
                  Publish to repo…
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    const el = bodyRef.current;
                    if (el)
                      ExportStatic(m.project_id, m.id, buildStaticHtml(report, el, showCost))
                        .then((status) => {
                          if (status === "saved")
                            onNotice("Exported as web page.", "ok");
                          // "" means the save dialog was cancelled — say nothing.
                        })
                        .catch((e) =>
                          onNotice(`Couldn't export: ${e}`, "err"),
                        );
                  }}
                >
                  <Globe size={13} />
                  Export as web page…
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    // WKWebView ignores window.print(); render the same
                    // self-contained HTML to PDF out of process (Go →
                    // headless Chromium), with a save dialog.
                    const el = bodyRef.current;
                    if (el)
                      ExportPDF(m.project_id, m.id, buildStaticHtml(report, el, showCost))
                        .then((status) => {
                          if (status === "saved")
                            onNotice("Exported as PDF.", "ok");
                          else if (status === "browser")
                            onNotice(
                              `No Chromium browser found — opened the page in your browser; press ${MOD}P to save as PDF.`,
                              "ok",
                            );
                          // "" means the save dialog was cancelled — say nothing.
                        })
                        .catch((e) =>
                          onNotice(`Couldn't export PDF: ${e}`, "err"),
                        );
                  }}
                >
                  <FileDown size={13} />
                  Export as PDF…
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    RevealReport(m.project_id, m.id).catch((e) =>
                      onNotice(`Couldn't reveal: ${e}`, "err"),
                    );
                  }}
                >
                  <FolderOpen size={13} />
                  {revealLabel(UA)}
                </button>
                <div className="report-menu-sep" />
                <button
                  className="report-menu-item danger"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    onDelete(m);
                  }}
                >
                  <Trash2 size={13} />
                  Delete report…
                </button>
              </div>
            )}
          </div>
          <button className="icon-btn" title="Close report" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
      </div>
      <div className="report-provenance">
        <span className="stamp-group">
          {vintage && (
            <span className="vintage-mark" title="Generated before the current HEAD">
              <History size={13} />
            </span>
          )}
          <span className="stamp">{m.sha.slice(0, 7)}</span>
          {/* The stamp says which commit; this says the commit isn't the whole
              story. The agent reads the working tree, so a dirty run also
              reflects uncommitted work — and a citation can point at a line that
              exists only in a working copy, which the source viewer (reading the
              object store at this SHA) won't show. Sits inside .stamp-group so
              it reads as a qualifier ON the stamp rather than a separate fact. */}
          {m.dirty && (
            <span
              className="dirty-mark"
              title="Generated from a working tree with uncommitted changes, so this report may describe work that isn't in this commit"
            >
              <FilePen size={13} />
            </span>
          )}
        </span>
        <span
          className="mono"
          title={new Date(m.created_at).toLocaleString()}
        >
          {new Date(m.created_at).toLocaleString([], {
            month: "short",
            day: "numeric",
            hour: "2-digit",
            minute: "2-digit",
          })}
        </span>
        {m.model && (
          <span className="mono" title="Model that generated this report">
            {m.model}
          </span>
        )}
        {showCost && m.cost_usd > 0 && (
          <span
            className="mono"
            title="What this report cost to generate — the agent CLI's API-rate equivalent; on subscription auth, a consumption meter, not a bill."
          >
            ${m.cost_usd.toFixed(3)}
          </span>
        )}
        {/* Tokens are this report's share of its run; the duration is the whole
            run's elapsed time, not a share (see report.Usage). */}
        {usage.tokensTotal > 0 && (
          <span className="mono" title={tokensTooltip(usage)}>
            {formatTokens(usage.tokensTotal)} tok
          </span>
        )}
        {usage.durationMS > 0 && (
          <span
            className="mono"
            title="How long the agent run took (the whole run, if it produced several reports)"
          >
            {formatDuration(usage.durationMS)}
          </span>
        )}
        {/* Where the PROMPT behind this report came from. A report generated by a
            repo-supplied module carries the same commit stamp, cost figures and
            "reviewed" affordance as any other, so without this it reads as
            something the app authored — see moduleOrigin.ts. */}
        {(() => {
          const badge = reportOriginBadge(m);
          if (!badge) return null;
          return (
            <span
              className={`origin-badge${badge.warn ? " warn" : ""}`}
              title={badge.title}
            >
              {badge.label}
            </span>
          );
        })()}
        {/* One shared rule with the published-doc reader (citeBadge.ts), so the
            two surfaces can never disagree about the same verification result —
            and so the counting, where `total` is deliberately NOT the
            denominator, is unit-tested rather than living in JSX. */}
        {(() => {
          const badge = citeBadge(citeReport);
          if (!badge) return null;
          const body = (
            <>
              {badge.icon === "check" && <Check size={13} />}
              {badge.icon === "alert" && <TriangleAlert size={13} />}
              {badge.label}
            </>
          );
          const cls = `cite-badge${badge.tone === "ok" ? "" : ` ${badge.tone}`}`;
          return badge.jumpable ? (
            <button
              className={cls}
              title={`${badge.title} — click to jump to the first`}
              onClick={() => jumpToBrokenCite(bodyRef.current)}
            >
              {body}
            </button>
          ) : (
            <span className={cls} title={badge.title}>
              {body}
            </span>
          );
        })()}
      </div>
      {noteOpen && (
        <div className="report-note">
          <div className="report-note-head">
            <StickyNote size={13} />
            <span>Reviewer note</span>
            {review.reviewed && (
              <span
                className="report-note-badge"
                title={`Reviewed ${ago(review.reviewed_at)}`}
              >
                <BadgeCheck size={12} /> reviewed
              </span>
            )}
          </div>
          <textarea
            className="report-note-input"
            placeholder="Add a correction, caveat, or 'see also' — saved with the report and visible to teammates."
            value={noteDraft}
            onChange={(e) => setNoteDraft(e.currentTarget.value)}
            onKeyDown={(e) => {
              // Consumed here (stopPropagation reaches the document listener):
              // the shell's Escape closes the REPORT, and the draft with it.
              // Escape is the Cancel button — the draft reverts to the saved
              // note and the panel closes. isComposing: an IME's Escape
              // cancels the composition, not the panel.
              if (e.key !== "Escape" || e.nativeEvent.isComposing) return;
              e.preventDefault();
              e.stopPropagation();
              setNoteDraft(review.note ?? "");
              setNoteOpen(false);
            }}
          />
          <div className="report-note-actions">
            <button
              className="primary"
              disabled={noteDraft === (review.note ?? "")}
              onClick={() =>
                onSetReview(review.reviewed, noteDraft).then((ok) => {
                  if (!ok) return;
                  onNotice(
                    noteDraft.trim()
                      ? "Reviewer note saved."
                      : "Reviewer note cleared.",
                    "ok",
                  );
                  setNoteOpen(false);
                })
              }
            >
              Save note
            </button>
            <button
              onClick={() => {
                setNoteDraft(review.note ?? "");
                setNoteOpen(false);
              }}
            >
              Cancel
            </button>
          </div>
        </div>
      )}
      <FindBar find={find} />
      {siblings.length > 1 &&
        (() => {
          const outs = [...siblings].sort((a, b) =>
            (a.created_at || "").localeCompare(b.created_at || ""),
          );
          const labels = outputLabels(outs.map((o) => o.title));
          return (
            <div className="report-tabs" role="tablist" onKeyDown={tabKeyNav}>
              {outs.map((sib, i) => (
                <button
                  key={sib.id}
                  role="tab"
                  aria-selected={sib.id === m.id}
                  className={`report-tab ${sib.id === m.id ? "active" : ""}`}
                  title={sib.title}
                  onClick={() => sib.id !== m.id && onOpenReport(sib.id)}
                >
                  {labels[i]}
                </button>
              ))}
            </div>
          );
        })()}
      <div className="report-body" key={`${m.id}-${modeKey}`} ref={bodyRef}>
        {m.kind === "markdown" && (
          <Markdown
            source={report.body}
            onExpandDiagram={(source, caption) => setExpanded({ source, caption })}
            onOpenCitation={openCite}
            onLog={onLog}
            citeStatus={citeStatus}
          />
        )}
        {/* A whole-report diagram is the biggest thing this app renders (the
            architecture diagrams measure ~3000px square) and the inline viewport is 60vh, so it is
            the surface that most needs the expand overlay. */}
        {m.kind === "mermaid" && (
          <Mermaid
            source={report.body}
            onExpand={() => setExpanded({ source: report.body, caption: m.title })}
          />
        )}
        {m.kind === "json" && <Json source={report.body} />}
      </div>

      {expanded && (
        <DiagramModal
          source={expanded.source}
          caption={expanded.caption}
          modeKey={modeKey}
          onClose={() => setExpanded(null)}
        />
      )}

    </div>
  );
}

// Shorten the output-tab labels by dropping the title prefix shared by all of a
// run's reports — so architecture's "C4 — system context" / "C4 — containers" tabs read
// "System context" / "Containers". Falls back to full titles when stripping the
// shared prefix would empty a label (e.g. one title is a prefix of another).
function outputLabels(titles: string[]): string[] {
  if (titles.length < 2) return titles;
  let lcp = titles[0];
  for (const t of titles) {
    let i = 0;
    while (i < lcp.length && i < t.length && lcp[i] === t[i]) i++;
    lcp = lcp.slice(0, i);
  }
  let cut = -1;
  for (const s of [" ", "—", ":", "/", "-", "|"]) cut = Math.max(cut, lcp.lastIndexOf(s));
  if (cut < 0) return titles;
  const prefix = lcp.slice(0, cut + 1);
  const stripped = titles.map((t) => t.slice(prefix.length).trim());
  if (stripped.some((s) => !s)) return titles;
  return stripped.map((s) => s.charAt(0).toUpperCase() + s.slice(1));
}


