import type { PublishedReport } from "../types";

// The Reports tab's "From the repo" section: reports the team committed under
// .clew/reports, kept below the local library — they are not ours, so they
// never mix into the run-grouped list (no history, no unread marks, no cost).
// Each row states a fact about its commit (behind / at HEAD / not in history /
// freshness unverified / provenance unknown), never a verdict (invariant 12).
export function PublishedRows({
  published,
  activePublished,
  onOpenPublished,
}: {
  published: PublishedReport[];
  activePublished: string; // file name of the open one, "" when none
  onOpenPublished: (p: PublishedReport) => void;
}) {
  return (
    <section className="side-section pub-section">
      <div className="cat-header">
        <span
          className="cat-title"
          title="Committed under .clew/reports in this repository — shared by whoever published them"
        >
          From the repo
        </span>
        <span className="cat-count">{published.length}</span>
        {!!published[0]?.skipped && (
          <span
            className="cat-count warn"
            title={`${published[0].skipped} more published file(s) in this repo are not shown (listing cap). Open .clew/reports to see them all.`}
          >
            +{published[0].skipped} not shown
          </span>
        )}
      </div>
      {published.map((p) => (
        // The wrapper carries the tooltip: a disabled button's own title never
        // fires in WKWebView, and unreadable is exactly when the row needs
        // explaining. Disabled rather than an error banner on click — the row
        // is still LISTED, so the file never vanishes.
        <span
          key={p.name}
          className="pub-row-wrap"
          title={
            p.unreadable
              ? `${p.path} · present in the repo but could not be read (restrictive file mode, a symlink, or not a regular file)`
              : undefined
          }
        >
          <button
            className={`rlist-row pub-row ${activePublished === p.name ? "active" : ""}`}
            disabled={!!p.unreadable}
            onClick={() => onOpenPublished(p)}
            title={
              p.unreadable
                ? undefined
                : `${p.path}${p.provenance_ok ? ` · ${p.module_id} @ ${p.sha}` : " · provenance unknown"}`
            }
          >
            <span className="rlist-title">{p.title}</span>
            <span className={`rlist-sub mono${p.unreadable ? " warn" : ""}`}>
              {p.unreadable
                ? "couldn't read"
                : !p.provenance_ok
                  ? "provenance unknown"
                  : p.unverified
                    ? "freshness unverified"
                    : !p.sha_known
                      ? "commit not in history"
                      : p.behind > 0
                        ? `${p.behind} behind`
                        : "at HEAD"}
            </span>
          </button>
        </span>
      ))}
    </section>
  );
}
