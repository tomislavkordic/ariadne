import { useEffect, useState } from "react";
import { GitPullRequest, X } from "lucide-react";
import { useModal } from "../useModal";
import { ReviewRange } from "../api";
import { Select } from "./Select";
import type { ReviewRange as ReviewRangeT } from "../types";

// The base to review against, best-guess: the remote's default branch when the
// repository knows it (origin/HEAD → "origin/main", preferring the local
// branch of that name when one exists), else the conventional main/master,
// else any branch other than the one being reviewed.
export function pickBase(branches: string[], exclude: string, defaultBase = ""): string {
  const candidates: string[] = [];
  if (defaultBase) {
    const local = defaultBase.slice(defaultBase.indexOf("/") + 1);
    candidates.push(local, defaultBase);
  }
  candidates.push("main", "master");
  for (const b of candidates) {
    if (branches.includes(b) && b !== exclude) return b;
  }
  return branches.find((b) => b !== exclude) ?? exclude;
}

// Picks a branch and a base, shows the range that pick would digest (commits
// over the base, from the merge-base), then hands the pair to reviewBranch —
// which goes through startRun, so the shadow disclosure and the double-enqueue
// guard apply, which is why this dialog never calls the bound method itself.
// The backend refuses an empty range before billing; the dialog disables
// Review on the same fact so the refusal is rarely needed.
export function ReviewBranchDialog({
  projectId,
  branches,
  current,
  defaultBase,
  onReview,
  onClose,
}: {
  projectId: string;
  // Local and remote-tracking refs (origin/<name>), from RepoInfo.
  branches: string[];
  current: string;
  defaultBase: string;
  onReview: (branch: string, base: string) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  const initial = current || branches[0] || "";
  const [branch, setBranch] = useState(initial);
  const [base, setBase] = useState(() => pickBase(branches, initial, defaultBase));
  // The live range: null while loading, "" error, else the count and the
  // commit the digest would start from.
  const [range, setRange] = useState<ReviewRangeT | null>(null);
  const [rangeError, setRangeError] = useState("");

  useEffect(() => {
    if (!branch || !base || branch === base) {
      setRange(null);
      setRangeError("");
      return;
    }
    let live = true;
    setRange(null);
    setRangeError("");
    ReviewRange(projectId, branch, base)
      .then((r) => live && setRange(r))
      .catch((e) => live && setRangeError(String(e)));
    return () => {
      live = false;
    };
  }, [projectId, branch, base]);

  const distinct = !!branch && !!base && branch !== base;
  const canReview = distinct && !!range && range.count > 0;
  const submit = () => {
    if (canReview) {
      onReview(branch, base);
      onClose();
    }
  };

  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog review-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Review a branch"
        onClick={(e) => e.stopPropagation()}
        // No dialog-wide Enter: the trap focuses a control, so every Enter
        // lands on one, and each control's own Enter does what it does — the
        // Review button starts the paid run, Cancel cancels, a Select opens.
        // A dialog-wide Enter handler fires the paid review from whichever
        // control holds focus — Cancel included — so there is none.
      >
        <div className="prompt-head">
          <h2>Review a branch</h2>
          <button className="icon-btn" title="Close (Esc)" aria-label="Cancel" onClick={onClose}>
            <X size={14} />
          </button>
        </div>
        <p className="muted small-text">
          Runs the reviewer digest — a paid agent run — on the changes the branch
          adds over the base, from their merge-base: the same range a pull request
          shows. Remote branches appear as <code>origin/…</code>.
        </p>

        <div className="review-fields">
          <label>
            <span className="side-title" id="review-branch-lbl">
              Review branch
            </span>
            <Select
              className="hdr-select"
              ariaLabelledBy="review-branch-lbl"
              value={branch}
              options={branches.map((b) => ({ value: b }))}
              onChange={setBranch}
            />
          </label>
          <label>
            <span className="side-title" id="review-base-lbl">
              against base
            </span>
            <Select
              className="hdr-select"
              ariaLabelledBy="review-base-lbl"
              value={base}
              options={branches.map((b) => ({ value: b }))}
              onChange={setBase}
            />
          </label>
        </div>

        {/* The range, stated before the click: what Review would cover. */}
        <p className="muted small-text mono review-range">
          {!distinct
            ? "Pick two different branches."
            : rangeError
              ? `Couldn't compute the range: ${rangeError}`
              : range === null
                ? "Counting commits…"
                : range.count === 0
                  ? `${branch} adds no commits over ${base} — nothing to review.`
                  : `${range.count} commit${range.count === 1 ? "" : "s"} over ${base}, from ${range.from.slice(0, 7)}.`}
        </p>

        <div className="dialog-actions">
          <button onClick={onClose}>Cancel</button>
          <button className="primary" disabled={!canReview} onClick={submit}>
            <GitPullRequest size={13} /> Review
          </button>
        </div>
      </div>
    </div>
  );
}
