import { CircleHelp, X } from "lucide-react";
import type { Staleness } from "../types";

// "What changed?" runs immediately (no "…"): the tooltip is where a paid run
// says so, as the sidebar's and the dashboard's run buttons do.
const DIGEST_TITLE =
  "Generates a digest of the commits since the newest report — a paid agent run";

// Reports carry the SHA they were generated at; this compares it to HEAD and
// offers the "What changed?" digest. It states facts (how far behind), never a verdict
// on whether that staleness matters — that judgment is the reader's.
//
// The stale variants are dismissible — but only for the exact (latest report,
// HEAD) pair they state (staleDismiss.ts): a new report or a moved HEAD brings
// the banner back, and "What changed?" stays reachable from ⌘K meanwhile.
//
// When the check itself FAILED (`stale` null, `error` set) the line says so:
// an empty slot here reads as "current", the one rendering of "we don't know"
// this surface must never produce (docs/invariants/18).
export function StaleBanner({
  stale,
  error = "",
  onDigest,
  onDismiss,
}: {
  stale: Staleness | null;
  error?: string;
  onDigest: () => void;
  onDismiss: () => void;
}) {
  if (!stale) {
    return (
      <div className="banner unverified" role="status" title={error}>
        <CircleHelp size={14} />
        <span className="banner-msg">
          Freshness unverified — the reports could not be compared with HEAD.
          See the activity log for why.
        </span>
      </div>
    );
  }
  const dismiss = (
    <button
      className="icon-btn banner-dismiss"
      title="Dismiss — comes back when a report is generated or HEAD moves"
      aria-label="Dismiss this notice until the reports or HEAD change"
      onClick={onDismiss}
    >
      <X size={13} />
    </button>
  );
  if (!stale.latest_sha) {
    return (
      <div className="banner fresh">
        <span className="stamp" title="HEAD">
          {stale.head_sha.slice(0, 7)}
        </span>
        <span>No reports yet — generate the core set below.</span>
      </div>
    );
  }
  // A neutral fact: some reports predate HEAD. No claim about whether it
  // matters — "What changed?" is there if you want to judge for yourself.
  // "unverified" is the third state (app_staleness.go): runs git could not
  // date at all — said apart from stale, never folded into it.
  const unverified = stale.unverified_reports ?? 0;
  const vintageHint =
    stale.stale_reports > 0 || unverified > 0 ? (
      <span className="muted small-text">
        {stale.stale_reports > 0 && (
          <>
            {stale.stale_reports} of {stale.total_reports} report
            {stale.total_reports === 1 ? "" : "s"} predate
            {stale.stale_reports === 1 ? "s" : ""} HEAD
          </>
        )}
        {stale.stale_reports > 0 && unverified > 0 && " · "}
        {unverified > 0 && (
          <span title="git could not date these reports' commits (a timeout or a wedged repository) — not a verdict; the next refresh asks again">
            {unverified} freshness unverified
          </span>
        )}
      </span>
    ) : null;

  if (stale.latest_gone) {
    // Git does not know the newest report's commit: a rewrite or force-push
    // since it was generated. Stale, stated as the fact it is — behind/ahead
    // are 0 here and would read as current. No "What changed?": the digest
    // ranges from @last-report, which expands to this very SHA, so the diff
    // feed would refuse it before anything ran; the remedy is a fresh report.
    return (
      <div className="banner stale" role="status">
        <span className="stamp" title="The newest report's commit">
          {stale.latest_sha.slice(0, 7)}
        </span>
        <span
          className="banner-msg"
          title="The commit the newest report was generated at cannot be found in this clone — history was rewritten or force-pushed since. Regenerate to compare against HEAD again."
        >
          Newest report&apos;s commit is not in this clone&apos;s history — HEAD is{" "}
          {stale.head_sha.slice(0, 7)}.
        </span>
        {vintageHint}
        {dismiss}
      </div>
    );
  }
  if (stale.behind === 0 && stale.ahead === 0) {
    // The healthy steady state: a quiet status line, not a full banner, so it
    // doesn't compete with the report below. Any vintage hint (older reports
    // that predate HEAD) still renders — that part is worth noticing.
    return (
      <div className="banner current">
        <span className="stamp" title="HEAD">
          {stale.head_sha.slice(0, 7)}
        </span>
        <span className="muted">Current with HEAD</span>
        {vintageHint}
      </div>
    );
  }
  if (stale.ahead > 0 && stale.behind === 0) {
    // HEAD was checked out to an older commit than the newest report.
    return (
      <div className="banner stale" role="status">
        <span className="stamp" title="The newest report's commit">
          {stale.latest_sha.slice(0, 7)}
        </span>
        <span className="banner-msg">
          Reports are{" "}
          <strong>
            {stale.ahead} commit{stale.ahead === 1 ? "" : "s"}
          </strong>{" "}
          ahead of HEAD ({stale.head_sha.slice(0, 7)}) — the checkout is
          older than the reports.
        </span>
        {dismiss}
      </div>
    );
  }
  if (stale.ahead > 0 && stale.behind > 0) {
    return (
      <div className="banner stale" role="status">
        <span className="stamp" title="The newest report's commit">
          {stale.latest_sha.slice(0, 7)}
        </span>
        <span className="banner-msg">
          Reports diverged from HEAD ({stale.head_sha.slice(0, 7)}):{" "}
          <strong>{stale.ahead} ahead</strong> /{" "}
          <strong>{stale.behind} behind</strong>
        </span>
        <button className="primary small" onClick={onDigest} title={DIGEST_TITLE}>
          What changed?
        </button>
        {dismiss}
      </div>
    );
  }
  return (
    <div className="banner stale" role="status">
      <span className="stamp" title="The newest report's commit">
        {stale.latest_sha.slice(0, 7)}
      </span>
      <span className="banner-msg">
        Reports are{" "}
        <strong>
          {stale.behind} commit{stale.behind === 1 ? "" : "s"}
        </strong>{" "}
        behind HEAD ({stale.head_sha.slice(0, 7)})
      </span>
      {vintageHint}
      <button className="primary small" onClick={onDigest} title={DIGEST_TITLE}>
        What changed?
      </button>
      {dismiss}
    </div>
  );
}
