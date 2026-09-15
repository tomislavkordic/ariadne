import type { PublishedReport, ReportMeta } from "./types";

// Publish status for a Reports-list row: whether a copy of this report exists
// in <project>/.clew/reports and, if so, how its commit relates to the local
// latest run's. Facts only — "same commit" / "different commit" / "no readable
// provenance" — never "up to date" (docs/invariants/12, /18): a published copy
// at another commit may be newer OR older than the local one, and the file's
// header is a claim the repo makes, not something this app verified.
//
// A pure module because the matching rule has edges worth pinning
// (publishStatus.test.ts) and the sidebar has no component tests.

// publishName mirrors app_export.go's publishName: the published file is named
// after the REPORT id (not the run, not the subject), sanitised to a safe
// basename. Report ids already satisfy the loader's idRe, so for real ids this
// is the identity plus ".md"; the sanitising is kept so the two never disagree.
export function publishName(reportId: string): string {
  let name = reportId.split(/[\\/]/).pop() ?? "";
  name = name.replace(/[^A-Za-z0-9._-]/g, "-");
  if (name === "" || name === "." || name === "..") name = "report";
  return name + ".md";
}

export type PublishStatusKind =
  | "same" // the published copy names the commit of the local latest run
  | "differs" // it names another commit (no claim about which is newer)
  | "unknown"; // its provenance header did not parse, or is unreadable

export interface PublishStatus {
  kind: PublishStatusKind;
  published: PublishedReport;
  title: string; // tooltip text, stating the facts
}

// publishStatusFor returns the status for a group's LATEST run, or null when no
// published file corresponds to it.
//
// `sharedReportId` says how many report identities in the list share this
// run's report_id — more than one means a subject-scoped module (deep-dive
// topics), whose subjects all publish to the same `<report_id>.md`. Then the
// file can only be attributed to THIS group when its commit matches this
// group's; a differing commit could belong to any sibling, so no status is
// shown rather than a possibly-wrong one.
export function publishStatusFor(
  latest: ReportMeta,
  published: readonly PublishedReport[],
  sharedReportId = 1,
): PublishStatus | null {
  const name = publishName(latest.report_id);
  const p = published.find((x) => x.name === name);
  if (!p) return null;
  const file = p.path || `.clew/reports/${p.name}`;
  if (p.unreadable || !p.provenance_ok || !p.sha) {
    if (sharedReportId > 1) return null;
    return {
      kind: "unknown",
      published: p,
      title: `Published in the repo (${file}), but the copy's provenance header could not be read, so how it relates to this report is unknown.`,
    };
  }
  // The header carries a short SHA; the local run carries the full one.
  const same =
    latest.sha.startsWith(p.sha) || p.sha.startsWith(latest.sha.slice(0, 7));
  if (same) {
    return {
      kind: "same",
      published: p,
      title: `Published in the repo (${file}) at this report's commit ${latest.sha.slice(0, 7)}.`,
    };
  }
  if (sharedReportId > 1) return null;
  return {
    kind: "differs",
    published: p,
    title: `Published in the repo (${file}) from commit ${p.sha.slice(0, 7)}; this report is from ${latest.sha.slice(0, 7)}. Re-publish to replace it.`,
  };
}
