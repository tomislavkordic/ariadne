// The published-report pane (docs/invariants/12): the team's committed
// `.clew/reports` files as UNTRUSTED content — listed, opened on demand, and
// verified at the commit their provenance names. Kept apart from `reports`
// (ours: generated here, with cost and verified citations) so a teammate's
// file can never be shown as though we produced it.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { ReadPublishedReport, VerifyPublishedReport } from "./api";
import type { CitationReport, PublishedReport } from "./types";

export interface PublishedDocDeps {
  projectId: string;
  projectIdRef: MutableRefObject<string>;
  reportId: string;
  setReportId: Dispatch<SetStateAction<string>>;
  setError: Dispatch<SetStateAction<string>>;
  setNotice: Dispatch<
    SetStateAction<{ msg: string; kind: "ok" | "err" } | null>
  >;
  pushLog: (
    kind: "info" | "event" | "done" | "warn" | "error",
    projectId: string,
    moduleId: string,
    line: string,
    reportId?: string,
  ) => void;
}

export function usePublishedDoc({
  projectId,
  projectIdRef,
  reportId,
  setReportId,
  setError,
  setNotice,
  pushLog,
}: PublishedDocDeps) {
  const [published, setPublished] = useState<PublishedReport[]>([]);
  // Why the LISTING has no answer ("" when it does): while set, `published`
  // is the last good list — stale, not authoritative — so the reconcile
  // effect below stands down rather than closing a doc as "no longer
  // published" on the strength of a failed read.
  const [publishedError, setPublishedError] = useState("");
  const [openPublished, setOpenPublished] = useState<PublishedReport | null>(
    null,
  );
  // The project the open doc belongs to. On a project switch `projectId`
  // changes before the switch effect clears `openPublished`, and the verify
  // effect below would otherwise check the OLD doc against the NEW project —
  // one spurious "citation check failed: this repository publishes no reports"
  // warning per switch.
  const [openFor, setOpenFor] = useState("");

  // Verification of the open published doc's citations, against the commit its
  // provenance names — not HEAD. Fetched after open (like ReportView's, so the
  // doc appears immediately and the badges fill in), and cleared first so a
  // previous doc's statuses can never annotate this one.
  const [pubCites, setPubCites] = useState<CitationReport | null>(null);
  useEffect(() => {
    setPubCites(null);
    const name = openPublished?.name;
    if (!name || openFor !== projectId) return;
    const projId = projectId;
    let live = true;
    VerifyPublishedReport(projId, name)
      .then((r) => live && setPubCites(r))
      // The chip staying absent is right for "didn't check"; the failure still
      // gets a log line so a broken verifier is diagnosable (see the same
      // catch in ReportView).
      .catch((e) =>
        pushLog("warn", projId, "verify", `citation check failed for ${name}: ${e}`),
      );
    return () => {
      live = false;
    };
  }, [openPublished?.name, openFor, projectId, pushLog]);

  // Same shape ReportView bakes into its html, and a stable identity so
  // Markdown's memo only re-renders when the statuses actually change.
  const pubCiteStatus = useMemo(() => {
    const map: Record<string, { status: string; resolved?: string }> = {};
    for (const r of pubCites?.results ?? [])
      map[`${r.file}:${r.line}`] = { status: r.status, resolved: r.resolved };
    return map;
  }, [pubCites]);

  // The pane shows a published doc in preference to a local report, so opening a
  // local report from ANY entry point (sidebar, history, ⌘K, the activity log,
  // the mentions dialog) has to dismiss it. Expressed once as an invariant on
  // reportId rather than patched into every `onOpenReport` call site, where the
  // next new entry point would forget it.
  useEffect(() => {
    if (reportId) {
      setOpenPublished(null);
      setOpenFor(""); // the two move together (closePublished, resetPublished)
    }
  }, [reportId]);

  // Reads are sequenced: two quick clicks on different rows fire two reads,
  // and without this the FIRST doc could land on screen if its read resolved
  // last. Only the newest read's result applies — the same rule
  // refreshProject uses for its listings.
  const openSeq = useRef(0);
  const readInto = useCallback(
    (name: string, onOpen: (full: PublishedReport) => void) => {
      const projId = projectId;
      const seq = ++openSeq.current;
      // One predicate for both branches: a read that lost the race (a newer
      // click, or a project switch) must neither land its doc NOR raise its
      // error — a failure about the project the user just left, over the new
      // project's pane, is the same wrong result as its success would be.
      const stillWanted = () => projId === projectIdRef.current && seq === openSeq.current;
      ReadPublishedReport(projId, name)
        .then((full) => {
          if (stillWanted()) onOpen(full);
        })
        .catch((e) => {
          if (stillWanted()) setError(String(e));
        });
    },
    [projectId, projectIdRef, setError],
  );

  // Open a report the team published into the repo. Reads the body on demand
  // (the listing carries only headers) and closes any local report, since the
  // two are different kinds of thing and must not appear open at once.
  const openPublishedReport = (p: PublishedReport) => {
    const projId = projectId;
    setError("");
    readInto(p.name, (full) => {
      setReportId("");
      setOpenFor(projId);
      setOpenPublished(full);
    });
  };

  // The open doc follows the LIST. `published` reloads on every refresh (a
  // `git pull` moves HEAD, the watcher fires, the listing re-reads the files),
  // but the open doc was a snapshot taken at open time — so after a pull the
  // sidebar row could say "3 behind" over a pane still saying "1 behind", or
  // show a new commit over the old body. Reconcile: a doc whose file is gone
  // closes (with a notice — the reader was looking at it); one whose header
  // changed is re-read, so the pane and the row agree. Keyed on `published`
  // only: the re-read changes `openPublished`, never the list, so this cannot
  // ping-pong.
  useEffect(() => {
    const open = openPublished;
    if (!open || openFor !== projectId || publishedError) return;
    const row = published.find((p) => p.name === open.name);
    if (!row) {
      setOpenPublished(null);
      setOpenFor("");
      setNotice({
        msg: `${open.name} is no longer published in this repository — the document was closed.`,
        kind: "ok",
      });
      return;
    }
    const changed =
      row.sha !== open.sha ||
      row.behind !== open.behind ||
      row.sha_known !== open.sha_known ||
      row.unverified !== open.unverified ||
      row.provenance_ok !== open.provenance_ok ||
      row.date !== open.date;
    if (changed) readInto(open.name, (full) => setOpenPublished(full));
    // openPublished/openFor/projectId are read, not reacted to: this effect is
    // about the LIST changing under an open doc, and reacting to the doc itself
    // would re-run (and re-read) on the very update it makes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [published]);

  const closePublished = useCallback(() => {
    setOpenPublished(null);
    setOpenFor("");
  }, []);
  // A repo's published files are scoped to that repo: drop both on switch.
  const resetPublished = useCallback(() => {
    setPublished([]);
    setPublishedError("");
    setOpenPublished(null);
    setOpenFor("");
  }, []);

  return {
    published,
    setPublished,
    publishedError,
    setPublishedError,
    openPublished,
    pubCites,
    pubCiteStatus,
    openPublishedReport,
    closePublished,
    resetPublished,
  };
}
