import { BadgeCheck, FileUp, History, Pin, PinOff, Trash2 } from "lucide-react";
import type { PublishedReport, ReportMeta, Review } from "../types";
import { reportIdentity } from "../reportIdentity";
import { publishStatusFor } from "../publishStatus";

// One row in the Reports list. `compact` (an earlier run inside an expanded
// group) drops the repeated title and just shows sha + date. Unread (never
// opened), the pin and the publish mark are only meaningful for the group's
// current run, so they render on the non-compact row only.
export function ReportRow({
  r,
  compact,
  activeReportId,
  readReports,
  pinned,
  reviews,
  staleSet,
  published,
  identityCount,
  onOpenReport,
  onTogglePin,
  onDeleteReport,
}: {
  r: ReportMeta;
  compact: boolean;
  activeReportId: string;
  readReports: Set<string>;
  pinned: Set<string>; // pinned report identities
  reviews: Record<string, Review>;
  staleSet: Set<string>;
  published: PublishedReport[];
  // How many report identities share this row's report_id (>1 for a
  // subject-scoped module): the publish mark then attributes the shared file
  // only on a matching commit (publishStatus.ts).
  identityCount: number;
  onOpenReport: (id: string) => void;
  onTogglePin: (r: ReportMeta) => void;
  onDeleteReport: (r: ReportMeta) => void;
}) {
  const unread = !compact && !readReports.has(r.id);
  const isPinned = !compact && pinned.has(reportIdentity(r));
  // Whether a copy of this run's report sits in the repo's .clew/reports, and
  // how its commit relates to this run's — a fact per row, never a verdict.
  const pub = compact ? null : publishStatusFor(r, published, identityCount);
  return (
    // Wrapper (not the button itself) hosts the hover delete control, so we
    // never nest a <button> inside the row <button>.
    <div className="rlist-row-wrap">
      <button
        className={`rlist-row${compact ? " rlist-subrow" : ""}${r.id === activeReportId ? " active" : ""}${unread ? " unread" : ""}`}
        title={`${r.title} — ${r.module_id}\n${new Date(r.created_at).toLocaleString()}${unread ? "\nUnread — not opened yet" : ""}`}
        onClick={() => onOpenReport(r.id)}
      >
        {!compact && (
          <span className="rlist-title">
            {unread && <span className="rlist-dot" aria-hidden="true" />}
            {isPinned && <Pin size={10} className="rlist-pin-mark" aria-label="Pinned" />}
            {r.title}
          </span>
        )}
        <span className="rlist-meta">
          <span className="stamp-group">
            {reviews[r.id]?.reviewed && (
              <span className="reviewed-mark" title="Reviewed — checked & trusted by a human">
                <BadgeCheck size={10} />
              </span>
            )}
            {staleSet.has(r.sha) && (
              <span className="vintage-mark" title="Generated before the current HEAD">
                <History size={10} />
              </span>
            )}
            {pub && (
              <span className={`published-mark ${pub.kind}`} title={pub.title}>
                <FileUp size={10} />
              </span>
            )}
            <span className="mono">{r.sha.slice(0, 7)}</span>
          </span>
          <span>
            {new Date(r.created_at).toLocaleString(undefined, {
              dateStyle: "short",
              timeStyle: "short",
            })}
          </span>
        </span>
      </button>
      {!compact && (
        <button
          className="rlist-pin"
          title={isPinned ? "Unpin" : "Pin to the top of the list"}
          aria-pressed={isPinned}
          onClick={(e) => {
            e.stopPropagation();
            onTogglePin(r);
          }}
        >
          {isPinned ? <PinOff size={12} /> : <Pin size={12} />}
        </button>
      )}
      <button
        className="rlist-del"
        title="Delete this report"
        onClick={(e) => {
          e.stopPropagation();
          onDeleteReport(r);
        }}
      >
        <Trash2 size={12} />
      </button>
    </div>
  );
}
