import { GitPullRequest } from "lucide-react";
import type { Commit, RepoInfo } from "../types";
import { Select } from "./Select";

// The Repository tab's body: the branch picker, "Review a branch…", and the
// recent commits after Sidebar's text filter (the backend's most-recent
// window — the empty text names it, the footer counts it). Checkout of a
// commit row goes through onCheckoutCommit, which the shell confirms; the
// branch dropdown's onCheckout stays immediate (a deliberate two-step act).
export function RepoTab({
  repo,
  headSHA,
  q,
  shownCommits,
  reportSHAs,
  onCheckout,
  onCheckoutCommit,
  onReviewBranch,
}: {
  repo: RepoInfo;
  headSHA: string;
  q: string; // the active text filter, lower-cased
  shownCommits: Commit[]; // repo.commits after the filter
  reportSHAs: Set<string>; // commits that have stored reports
  onCheckout: (ref: string) => void;
  onCheckoutCommit: (sha: string, short: string) => void;
  onReviewBranch: () => void;
}) {
  return (
    <section className="side-section">
      <div className="repo-branch">
        <Select
          className="hdr-select"
          ariaLabel="Branch"
          title="Switch branch"
          value={repo.branches.includes(repo.current) ? repo.current : ""}
          options={[
            ...(repo.branches.includes(repo.current)
              ? []
              : [{ value: "", label: `detached @ ${headSHA.slice(0, 7)}` }]),
            ...repo.branches.map((b) => ({ value: b })),
          ]}
          onChange={(v) => v && onCheckout(v)}
        />
      </div>
      {/* Wrapper carries the "why disabled" tooltip: a native title on a
          disabled button doesn't fire hover (esp. WKWebView), so the disabled
          button is pointer-events:none and hover falls through to this span. */}
      <span
        className="repo-review-wrap"
        title={repo.branches.length <= 1 ? "Needs a second local branch to compare against" : undefined}
      >
        <button
          className="repo-review-btn"
          title={repo.branches.length > 1 ? "Review the changes a branch adds over a base" : undefined}
          disabled={repo.branches.length <= 1}
          onClick={onReviewBranch}
        >
          <GitPullRequest size={13} /> Review a branch…
        </button>
      </span>
      <div className="commits">
        {q && shownCommits.length === 0 && (
          <div className="muted small-text side-empty">
            No match in the latest {repo.commits.length} commits.
          </div>
        )}
        {shownCommits.map((c: Commit) => (
          <button
            key={c.sha}
            className={`commit-row ${c.sha === headSHA ? "head" : ""}`}
            title={`${c.subject}\n${c.author} — ${new Date(c.date).toLocaleString()}${reportSHAs.has(c.sha) ? "\nHas stored reports" : ""}${c.sha === headSHA ? "\nCurrent HEAD" : "\nClick to check out this commit (asks first)"}`}
            onClick={() => c.sha !== headSHA && onCheckoutCommit(c.sha, c.short)}
          >
            <span className="mono commit-sha">{c.short}</span>
            <span className="commit-subject">{c.subject}</span>
            {reportSHAs.has(c.sha) && <span className="commit-doc" title="Has stored reports" />}
          </button>
        ))}
      </div>
    </section>
  );
}
