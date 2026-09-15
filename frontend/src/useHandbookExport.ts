// The onboarding-handbook export (docs/invariants/22): the candidate sections,
// the curation dialog's open gate, and the export itself. App owns the inputs
// (reports, modules, the project) and the overlay slot; this hook owns the
// busy flag and returns the handlers.
import { useMemo, useState } from "react";
import type { Dispatch, SetStateAction } from "react";
import {
  CommitsSince,
  ExportHandbook,
  ExportHandbookPDF,
  ReadReport,
} from "./api";
import type { ModuleSpec, ProjectInfo, ReportMeta } from "./types";
import type { Overlay } from "./overlay";
import { handbookCandidates as computeHandbookCandidates } from "./handbookCandidates";
import {
  buildHandbookHtml,
  renderReportContentHtml,
  type HandbookSection,
} from "./render/exportHtml";
import type {
  HandbookCandidate,
  HandbookFormat,
} from "./components/ExportHandbookDialog";
import { MOD } from "./platform";
import { mapLimit } from "./asyncPool";

// Concurrent CommitsSince calls during an export: each is a git subprocess.
const FRESHNESS_CONCURRENCY = 4;

export interface HandbookExportDeps {
  projectId: string;
  projects: ProjectInfo[];
  reports: ReportMeta[];
  modules: ModuleSpec[];
  // The project's HEAD, "" while unknown — per-section freshness is skipped then.
  headSha: string;
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >;
  setOverlay: Dispatch<SetStateAction<Overlay | null>>;
  closeOverlayIf: (kind: Overlay["kind"]) => void;
}

export function useHandbookExport({
  projectId,
  projects,
  reports,
  modules,
  headSha,
  setNotice,
  setOverlay,
  closeOverlayIf,
}: HandbookExportDeps) {
  const [handbookBusy, setHandbookBusy] = useState(false);

  // The handbook's candidate sections: the latest report per area
  // (reportIdentity; reports arrive newest-first), ordered by category (Start
  // here first) — a reading order a new hire can follow. Shared by the curation
  // dialog (what to offer) and the export (filter by the user's picks), so the
  // two never drift.
  const handbookCandidates = useMemo<HandbookCandidate[]>(
    () => computeHandbookCandidates(reports, modules),
    [reports, modules],
  );

  const openHandbook = () => {
    if (!projectId) return;
    if (!handbookCandidates.length) {
      // A status, not an error: nothing failed, there is nothing to act on.
      setNotice({
        msg: "No reports to export yet — generate some first.",
        kind: "ok",
      });
      return;
    }
    setOverlay({ kind: "handbook" });
  };

  // Bundle the chosen sections into one self-contained onboarding handbook and
  // save it as HTML or PDF. Each report is rendered through the same markdown +
  // mermaid pipeline as the in-app viewer (headless). The native save dialog can
  // be cancelled (status ""), in which case we keep the curation dialog open.
  const exportHandbook = async (ids: string[], format: HandbookFormat) => {
    const projId = projectId;
    if (!projId || handbookBusy) return;
    const chosen = handbookCandidates.filter((c) => ids.includes(c.meta.id));
    if (!chosen.length) return;
    const projName = projects.find((p) => p.id === projId)?.name ?? projId;
    setHandbookBusy(true);
    try {
      // Per-section freshness: how far each section's commit trails HEAD, so the
      // handbook is honest about what's stale. Deduped per distinct SHA (areas
      // often share a commit) and BOUNDED (mapLimit): each call is a git
      // subprocess, and a full handbook over reports from many commits would
      // otherwise spawn them all at once. CommitsSince answers a SHA gone from
      // history as a NEGATIVE count with no error (the builder renders "not in
      // this clone's history"); only a REJECTED call — an infrastructure
      // failure — stays UNSET, which the builder renders as "freshness
      // unverified" rather than guessing a cause.
      const head = headSha;
      const behindBySha = new Map<string, number>();
      if (head) {
        await mapLimit(
          [...new Set(chosen.map((c) => c.meta.sha))],
          FRESHNESS_CONCURRENCY,
          (sha) =>
            CommitsSince(projId, sha)
              .then((n) => behindBySha.set(sha, n))
              .catch(() => {}),
        );
      }
      const sections: HandbookSection[] = [];
      for (const c of chosen) {
        const rep = await ReadReport(projId, c.meta.id);
        sections.push({
          title: c.meta.title,
          category: c.category,
          meta: c.meta,
          contentHtml: await renderReportContentHtml(rep.body, c.meta.kind),
          behind: behindBySha.get(c.meta.sha),
        });
      }
      const html = buildHandbookHtml(projName, sections, head);
      const status =
        format === "pdf"
          ? await ExportHandbookPDF(projId, html)
          : await ExportHandbook(projId, html);
      if (status === "saved") {
        setNotice({
          msg: `Onboarding handbook exported (${sections.length} section${sections.length === 1 ? "" : "s"}).`,
          kind: "ok",
        });
        closeOverlayIf("handbook");
      } else if (status === "browser") {
        setNotice({
          msg: `No headless Chromium found — opened the handbook in your browser (${MOD}P to save as PDF).`,
          kind: "ok",
        });
        closeOverlayIf("handbook");
      }
    } catch (e) {
      setNotice({ msg: `Couldn't export handbook: ${e}`, kind: "err" });
    } finally {
      setHandbookBusy(false);
    }
  };

  return { handbookCandidates, handbookBusy, openHandbook, exportHandbook };
}
