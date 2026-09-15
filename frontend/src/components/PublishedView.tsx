import { useEffect, useRef, useState } from "react";
import {
  Check,
  Copy,
  ExternalLink,
  FoldHorizontal,
  FolderOpen,
  GitBranch,
  MoreVertical,
  RefreshCw,
  Search,
  TriangleAlert,
  UnfoldHorizontal,
  X,
} from "lucide-react";
import { Markdown } from "../render/Markdown";
import { citeBadge } from "../citeBadge";
import { DiagramModal } from "./DiagramModal";
import { useFindInDoc } from "../useFindInDoc";
import { FindBar } from "./FindBar";
import { useHeadings } from "../useHeadings";
import { SectionsMenu } from "./SectionsMenu";
import { jumpToBrokenCite } from "../citeJump";
import { menuKeyNav } from "../menuKeyNav";
import { useMenuFocusReturn } from "../menuFocusReturn";
import { usePopoverClose } from "../usePopoverClose";
import { copyText } from "../copyText";
import { MOD, revealLabel, UA } from "../platform";
import type { CitationReport, PublishedReport } from "../types";

// The provenance header's date is "YYYY-MM-DD"; shown the way the report
// header shows its date, with the raw text as the fallback for anything else.
const showDate = (raw: string) => {
  const d = new Date(raw);
  return /^\d{4}-\d{2}-\d{2}$/.test(raw) && !Number.isNaN(d.getTime())
    ? d.toLocaleDateString([], { month: "short", day: "numeric", year: "numeric" })
    : raw;
};

// Reader for a report a teammate committed into the repo's .clew/reports/.
//
// Deliberately NOT ReportView: that view offers history, export, publish, review
// marks and Q&A, all of which assume the report is ours — generated here, cost
// known, citations verified against a commit we resolved. A published file is
// untrusted repo content with a provenance line we parsed on a best-effort
// basis, so it gets a smaller surface and says plainly where it came from. The
// body still goes through the shared Markdown pipeline (marked → DOMPurify), so
// it is sanitized exactly like any agent output.
export function PublishedView({
  report,
  readable,
  onReadable,
  cites,
  citeStatus,
  onOpenCitation,
  onClose,
  onOpenInEditor,
  onReveal,
  regenerate,
  onNotice,
  onLog,
  modeKey,
}: {
  report: PublishedReport;
  readable: boolean;
  // Keys the body (and the expanded diagram) on light/dark, the same remount
  // ReportView uses — mermaid renders theme colors into the SVG, so without it
  // an embedded diagram keeps the previous mode's palette.
  modeKey: string;
  // The same global width pref ReportView sets (one setReadablePref in
  // app.tsx) — a published doc is read the same way, so it offers the same
  // toggle rather than trapping the reader in whichever width was last set.
  onReadable: (v: boolean) => void;
  // The verification result, for the summary chip. This is the surface most
  // likely to be reading content from a repository nobody here wrote, so the
  // aggregate ("N of M verified", "K unresolved") is exactly the signal a reader
  // needs before trusting it — the per-citation marks alone make you audit the
  // whole document to learn what the chip says at a glance.
  cites?: CitationReport | null;
  // Verification of this doc's file:line citations against the commit its
  // provenance names, and the click handler — both undefined when that commit
  // could not be resolved, which is what leaves the citations as plain text.
  citeStatus?: Record<string, { status: string; resolved?: string }>;
  onOpenCitation?: (file: string, line: number) => void;
  onClose: () => void;
  onOpenInEditor: (path: string) => void;
  // Select the file in the OS file manager (App.RevealPublished).
  onReveal: () => void;
  // Close the loop: run the module this document came from, HERE — offered by
  // the shell only when the provenance names a module this build has. A paid
  // run; the result is a local report, the repo file is untouched.
  regenerate?: { label: string; title: string; onRun: () => void };
  onNotice: (msg: string, kind: "ok" | "err") => void;
  // Activity-panel warn line for a render-time failure too quiet for a notice
  // (an inline diagram that did not render).
  onLog: (msg: string) => void;
}) {
  const p = report;
  const bodyRef = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState<{ source: string; caption: string } | null>(null);
  // The same document tools the report pane has — ⌘F and Sections — because a
  // team's published overview is often the longest document in the app, and
  // the Help dialog promises ⌘F "in the open document", not only in ours.
  const body = p.body ?? "";
  const find = useFindInDoc(bodyRef, body, modeKey);
  const { headings, jump } = useHeadings(bodyRef, body, modeKey);
  // The component is reused across docs: drop the expanded diagram on switch.
  useEffect(() => setExpanded(null), [p.path]);

  // The actions menu — the same kebab the report pane has, holding what
  // applies to a file we did not produce: width, copy, open, reveal, and the
  // way back into the loop (regenerate locally). Owns its Escape and outside
  // click like the report's; the find bar stands down on `.report-menu`.
  const [menuOpen, setMenuOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const menuBtnRef = useRef<HTMLButtonElement>(null);
  useMenuFocusReturn(menuOpen, menuBtnRef);
  usePopoverClose(menuOpen, ".report-menu-wrap", () => setMenuOpen(false));
  const copyRaw = async () => {
    const ok = await copyText(body);
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } else {
      onNotice("Couldn't copy — clipboard unavailable.", "err");
    }
    setMenuOpen(false);
  };

  return (
    // Same base classes as ReportView so a published doc gets the report pane's
    // centring and the user's readable-width preference — it is prose meant to
    // be read the same way. `published-pane` only adds the from-the-repo marks.
    <div
      className={`report ${readable ? "readable" : "fullwidth"} published-pane`}
    >
      {/* Same two-part header as ReportView: .report-head is a space-between
          flex row (title left, actions right), the provenance row follows it.
          Nesting the meta INSIDE .report-head would make it a third flex item
          and scatter the row. */}
      <div className="report-head">
        <div className="pub-title">
          <h1>{p.title}</h1>
          <span
            className="pub-badge"
            title="Committed in this repository, not generated on this machine"
          >
            <GitBranch size={12} /> From the repo
          </span>
        </div>
        <div className="report-actions">
          <SectionsMenu headings={headings} onJump={jump} />
          <button
            className={`icon-btn ${find.open ? "active" : ""}`}
            title={`Find in document (${MOD}F)`}
            aria-pressed={find.open}
            onClick={find.toggle}
          >
            <Search size={15} />
          </button>
          <div className="report-menu-wrap">
            <button
              ref={menuBtnRef}
              className={`icon-btn ${menuOpen ? "active" : ""}`}
              title="Document actions"
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={() => setMenuOpen((v) => !v)}
            >
              <MoreVertical size={15} />
            </button>
            {menuOpen && (
              <div className="report-menu" role="menu" onKeyDown={menuKeyNav}>
                {/* Order mirrors the report's menu: view · copy/open · the loop
                    back to a local run. Nothing here exports, publishes or
                    deletes — the file is the team's, not ours. */}
                <button
                  className="report-menu-item"
                  role="menuitem"
                  autoFocus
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
                <button className="report-menu-item" role="menuitem" onClick={copyRaw}>
                  {copied ? <Check size={13} /> : <Copy size={13} />}
                  {copied ? "Copied" : "Copy raw source"}
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  title={`Open ${p.path} in your editor`}
                  onClick={() => {
                    setMenuOpen(false);
                    onOpenInEditor(p.path);
                  }}
                >
                  <ExternalLink size={13} />
                  Open in editor
                </button>
                <button
                  className="report-menu-item"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    onReveal();
                  }}
                >
                  <FolderOpen size={13} />
                  {revealLabel(UA)}
                </button>
                {regenerate && (
                  <>
                    <div className="report-menu-sep" />
                    <button
                      className="report-menu-item"
                      role="menuitem"
                      title={regenerate.title}
                      onClick={() => {
                        setMenuOpen(false);
                        regenerate.onRun();
                      }}
                    >
                      <RefreshCw size={13} />
                      {regenerate.label}
                    </button>
                  </>
                )}
              </div>
            )}
          </div>
          <button className="icon-btn" onClick={onClose} title="Close document (Esc)">
            <X size={15} />
          </button>
        </div>
      </div>
      <FindBar find={find} />
      <div className="report-meta">
        <span className="mono" title="Where this file lives in the repository">
          {p.path}
        </span>
        {p.provenance_ok ? (
          <>
            <span className="mono">{p.module_id}</span>
            {/* Wrapped, mirroring the report header's .stamp-group: the row's
                "·" separator is an ::after on each child, and on a bare .stamp
                it renders INSIDE that element's dashed border box. */}
            <span className="stamp-group">
              <span className="stamp">{p.sha}</span>
            </span>
            <span className="mono" title={p.date}>
              {showDate(p.date)}
            </span>
          </>
        ) : (
          <span
            className="mono warn"
            title="No Ariadne provenance header — this file may have been hand-edited, or written by another tool. Its module and commit are unknown."
          >
            provenance unknown
          </span>
        )}
        {/* Staleness is the reason to surface these at all: a team's published
            overview can be hundreds of commits behind, and the reader needs
            that before trusting it. An unresolvable commit is unknowable
            rather than current; zero behind reads "at HEAD" — the fact, in the
            words the rest of the app uses, never "up to date". */}
        {/* Three states, worded apart: a commit this clone does not have (git's
            own refusal — a verdict), a check that FAILED (a timeout, a wedged
            repository — nothing was learned), and a known commit's distance. */}
        {p.provenance_ok &&
          (p.unverified ? (
            <span
              className="mono warn"
              title="The commit could not be compared with HEAD (git did not answer — see the activity log), so its age is unknown for now"
            >
              freshness unverified
            </span>
          ) : !p.sha_known ? (
            <span
              className="mono warn"
              title="The commit in the provenance header is not in this clone's history (rewritten, or from a fork), so its age can't be measured"
            >
              commit not in history
            </span>
          ) : p.behind > 0 ? (
            <span className="mono warn">
              {p.behind} commit{p.behind === 1 ? "" : "s"} behind
            </span>
          ) : (
            <span className="mono">at HEAD</span>
          ))}
        {p.truncated && (
          <span className="mono warn" title="This file is very large and was cut for display; open it in your editor to read it all">
            truncated
          </span>
        )}
        {/* Same rule as the report header (citeBadge.ts). Rendered only when the
            named commit resolved: when it didn't, "provenance unknown" or
            "commit not in history" above already says so, and a second chip
            repeating it would just be noise. Jumps to the first unresolved
            citation like the report's chip — "1 of 17 unresolved" with no way
            to find the one meant auditing the whole document. */}
        {p.provenance_ok &&
          p.sha_known &&
          (() => {
            const badge = citeBadge(
              cites,
              "the commit this document's provenance header names",
            );
            if (!badge) return null;
            const cls = `cite-badge${badge.tone === "ok" ? "" : ` ${badge.tone}`}`;
            const inner = (
              <>
                {badge.icon === "check" && <Check size={13} />}
                {badge.icon === "alert" && <TriangleAlert size={13} />}
                {badge.label}
              </>
            );
            return badge.jumpable ? (
              <button
                className={cls}
                title={`${badge.title} — click to jump to the first`}
                onClick={() => jumpToBrokenCite(bodyRef.current)}
              >
                {inner}
              </button>
            ) : (
              <span className={cls} title={badge.title}>
                {inner}
              </span>
            );
          })()}
      </div>
      {/* Keyed on modeKey like ReportView's body: mermaid renders theme colors
          into the SVG, so a light/dark switch must remount and re-render the
          embedded diagrams. */}
      <div className="report-body" key={`${p.path}-${modeKey}`} ref={bodyRef}>
        {/* Citations become clickable only once they have been checked against
            the commit the header names (see VerifyPublishedReport). When that
            commit is missing from this clone the props are undefined and Markdown
            leaves them as plain text — a click that silently landed on HEAD would
            show a different revision than the author cited. */}
        <Markdown
          source={p.body ?? ""}
          citeStatus={citeStatus}
          onOpenCitation={onOpenCitation}
          onExpandDiagram={(source, caption) => setExpanded({ source, caption })}
          onLog={onLog}
        />
      </div>
      {expanded != null && (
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
