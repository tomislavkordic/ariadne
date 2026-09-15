import { ChevronDown, ChevronRight, Trash2 } from "lucide-react";
import type { PublishedReport, ReportMeta, Review } from "../types";
import type { ReportGroupBy, ReportSection } from "../reportGroup";

import { CatHeader } from "./CategorySection";
import { ReportRow } from "./ReportRow";

// One report identity in the list: all its runs (newest first), the runs the
// text filter kept (`matched`), and the earlier ones of those (`older`).
export interface ReportGroupRow {
  rid: string;
  runs: ReportMeta[];
  matched: ReportMeta[];
  older: ReportMeta[];
}

// The Reports tab's local library: the unread chips, then the sorted groups
// (one per report identity, newest run first) under their optional section
// headers, each group expandable to its earlier runs. Sidebar derives the
// list (its reportList memo — filter, sort, sections, and the render order
// ⌘] / ⌘[ step through) and keeps the collapse/expand state; this renders it.
export function ReportsList({
  latest,
  sections,
  groupsShown,
  q,
  groupBy,
  unreadOnly,
  onUnreadOnly,
  onMarkAllRead,
  readReports,
  collapsedSections,
  onToggleSection,
  expandedRuns,
  onToggleRuns,
  onDeleteEarlierRuns,
  activeReportId,
  pinned,
  reviews,
  staleSet,
  published,
  identitiesPerReportId,
  onOpenReport,
  onTogglePin,
  onDeleteReport,
}: {
  latest: ReportMeta[]; // the current run of every report group (the chip counts)
  sections: ReportSection<ReportGroupRow>[]; // over the SORTED groups; "none" is one header-less section
  groupsShown: number; // groups left after the text and unread filters
  q: string; // the active text filter, lower-cased; overrides collapse
  groupBy: ReportGroupBy;
  unreadOnly: boolean;
  onUnreadOnly: (v: boolean) => void;
  onMarkAllRead: () => void;
  readReports: Set<string>;
  collapsedSections: Set<string>; // `${groupBy}:${section.key}`
  onToggleSection: (id: string) => void;
  expandedRuns: Set<string>; // group ids whose earlier runs are shown
  onToggleRuns: (rid: string) => void;
  onDeleteEarlierRuns: (latest: ReportMeta, earlier: ReportMeta[]) => void;
  activeReportId: string;
  pinned: Set<string>;
  reviews: Record<string, Review>;
  staleSet: Set<string>;
  published: PublishedReport[];
  identitiesPerReportId: Map<string, number>;
  onOpenReport: (id: string) => void;
  onTogglePin: (r: ReportMeta) => void;
  onDeleteReport: (r: ReportMeta) => void;
}) {
  // Chip counts derive from the current run of each report group, so they
  // match the banner and the row dots exactly.
  const unread = latest.filter((r) => !readReports.has(r.id)).length;
  const filtering = unreadOnly;
  // Keep the unread chip visible whenever it's ON — even at count 0 — so the
  // filter is always toggleable and can never strand the list (turning on
  // "unread only" then reading everything).
  const showChips = unread > 0 || unreadOnly;
  const row = (r: ReportMeta, compact: boolean) => (
    <ReportRow
      key={r.id}
      r={r}
      compact={compact}
      activeReportId={activeReportId}
      readReports={readReports}
      pinned={pinned}
      reviews={reviews}
      staleSet={staleSet}
      published={published}
      identityCount={identitiesPerReportId.get(r.report_id) ?? 1}
      onOpenReport={onOpenReport}
      onTogglePin={onTogglePin}
      onDeleteReport={onDeleteReport}
    />
  );
  return (
    <section className="side-section">
      {showChips && (
        <div className="rlist-chips">
          {(unread > 0 || unreadOnly) && (
            <button
              className={`rlist-chip unread ${unreadOnly ? "active" : ""}`}
              title="Show only reports you haven't opened since they last changed"
              onClick={() => onUnreadOnly(!unreadOnly)}
            >
              <span className="rlist-dot" aria-hidden="true" /> {unread} unread
            </button>
          )}
          {unread > 0 && (
            <button className="rlist-markread" title="Mark every report read" onClick={onMarkAllRead}>
              Mark all read
            </button>
          )}
        </div>
      )}
      {groupsShown === 0 ? (
        <div className="muted small-text side-empty">
          {filtering ? "No reports match the current filter." : "No reports match your search."}
          {filtering && (
            <button className="rlist-clearfilter" onClick={() => onUnreadOnly(false)}>
              Show all reports
            </button>
          )}
        </div>
      ) : (
        sections.map((section) => {
          const sid = `${groupBy}:${section.key}`;
          // An active text filter overrides collapse so matches stay visible
          // — the Modules tab's rule.
          const isCollapsed = !q && collapsedSections.has(sid);
          return (
            <div key={sid} className="rlist-section">
              {section.label && (
                <CatHeader
                  className="rlist-section-header"
                  title={section.label}
                  collapsed={isCollapsed}
                  count={section.items.length}
                  onToggle={() => onToggleSection(sid)}
                />
              )}
              {!isCollapsed &&
                section.items.map(({ rid, matched, older }) => {
                  const open = expandedRuns.has(rid);
                  return (
                    <div key={rid} className="rlist-group">
                      {row(matched[0], false)}
                      {older.length > 0 && (
                        <>
                          <div className="rlist-expand-row">
                            <button
                              className="rlist-expand"
                              onClick={() => onToggleRuns(rid)}
                              aria-expanded={open}
                            >
                              {open ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                              {older.length} earlier run
                              {older.length === 1 ? "" : "s"}
                            </button>
                            <button
                              className="rlist-del-earlier"
                              title={`Delete ${older.length} earlier run${older.length === 1 ? "" : "s"} (keeps the latest)`}
                              onClick={() => onDeleteEarlierRuns(matched[0], older)}
                            >
                              <Trash2 size={11} />
                            </button>
                          </div>
                          {open && older.map((r) => row(r, true))}
                        </>
                      )}
                    </div>
                  );
                })}
            </div>
          );
        })
      )}
    </section>
  );
}
