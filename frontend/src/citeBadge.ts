import type { CitationReport } from "./types";

// The citation-verification summary chip, as shown on a report header and on a
// published doc from the repo.
//
// Pure and shared because the two surfaces must not drift: they display the same
// verification result, and the moment one of them says "all N citations resolve"
// while the other counts differently, the chip stops being a trust signal and
// becomes a second thing to verify. It is also the arithmetic most likely to go
// quietly wrong — `total` is NOT the denominator for any claim about resolving,
// since it includes citations that were never checked.
export interface CiteBadgeView {
  // Maps to the .cite-badge modifier class: "ok" is the bare class.
  tone: "ok" | "warn" | "broken" | "muted";
  icon: "check" | "alert" | "none";
  label: string;
  title: string;
  // True when clicking should jump to the first unresolved citation — only
  // meaningful where there IS an unresolved one to jump to.
  jumpable: boolean;
}

// citeBadge renders a verification result, or null when there is nothing
// truthful to show (not verified yet, or the document cites nothing).
//
// `atCommit` is the phrase naming the commit checked against, which differs by
// surface — a report was generated at its commit, a published doc merely names
// one in a provenance header it wrote itself.
export function citeBadge(
  r: CitationReport | null | undefined,
  atCommit = "the commit this report was generated at",
): CiteBadgeView | null {
  if (!r) return null; // verification still in flight
  if (!r.sha_known) {
    return {
      tone: "muted",
      icon: "none",
      label: "citations unverifiable",
      title: `${capitalize(atCommit)} is no longer in history, so its citations can't be verified`,
      jumpable: false,
    };
  }
  if (r.total === 0) return null; // nothing cited — no claim to make

  // Citations past the verification budget, or ones whose resolution step could
  // not run, were never checked. They belong in neither the resolved nor the
  // broken count, so every ratio and denominator below uses `checked`.
  //
  // The titles below deliberately name no CAUSE for "not checked". There are two
  // (the per-document budget, and a failed tree listing), the status does not
  // record which, and guessing would put a false statement in a tooltip whose
  // whole job is telling the reader how much to trust the document.
  const unchecked = r.unverified;
  const checked = r.total - unchecked;

  if (r.broken > 0) {
    // Calm by default; the danger treatment is reserved for when a large share
    // of what we actually checked failed to resolve.
    const ratio = checked > 0 ? r.broken / checked : 1;
    return {
      tone: ratio >= 0.34 ? "broken" : "warn",
      icon: "alert",
      label: `${r.broken} of ${checked} unresolved`,
      title:
        `${r.broken} of the ${checked} checked file:line references don't resolve at ${atCommit}` +
        (unchecked
          ? `. ${unchecked} more were not checked, so they are neither confirmed nor broken.`
          : ""),
      jumpable: true,
    };
  }
  if (unchecked > 0) {
    return {
      tone: "muted",
      icon: "none",
      label: `${checked} of ${r.total} verified`,
      title: `${checked} of ${r.total} file:line citations resolve at ${atCommit}; the other ${unchecked} were not checked, so they are neither confirmed nor broken.`,
      jumpable: false,
    };
  }
  return {
    tone: "ok",
    icon: "check",
    label: `${r.total} citations`,
    title: `all ${r.total} file:line citations resolve at ${atCommit}`,
    jumpable: false,
  };
}

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
