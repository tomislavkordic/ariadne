import { useEffect, useMemo, useState } from "react";
import { Search, X } from "lucide-react";
import type {
  ModuleSpec,
  PublishedReport,
  RepoInfo,
  ReportMeta,
  Review,
} from "../types";
import { reportIdentity } from "../reportIdentity";
import {
  REPORT_SORTS,
  parseReportSort,
  sortReportGroups,
  type ReportSort,
} from "../reportSort";
import {
  REPORT_GROUPINGS,
  groupReportGroups,
  parseReportGroupBy,
  type ReportGroupBy,
} from "../reportGroup";
import { orderCategories } from "../categoryOrder";
import { tabKeyNav } from "../tabKeyNav";
import { Select } from "./Select";
import { ModuleCard } from "./ModuleCard";
import { CategorySection } from "./CategorySection";
import { ReportsList } from "./ReportsList";
import { PublishedRows } from "./PublishedRows";
import { RepoTab } from "./RepoTab";
import { totalUsage } from "../usage";
import { dragPointer } from "../dragPointer";
import { uiZoom } from "../uiScale";
import { load, save } from "../prefs";
import { usePopoverClose } from "../usePopoverClose";

export type SideTab = "modules" | "reports" | "repository";

const SIDE_TABS: { id: SideTab; label: string }[] = [
  { id: "modules", label: "Modules" },
  { id: "reports", label: "Reports" },
  { id: "repository", label: "Repository" },
];

const FILTER_PLACEHOLDER: Record<SideTab, string> = {
  modules: "Filter modules…",
  reports: "Filter reports…",
  repository: "Filter commits…",
};

// A stable empty list for cards with no parked run, so the prop identity does
// not change on every render.
const NO_PARKS: { runId: string; budget: number; message: string }[] = [];

const DEFAULT_WIDTH = 300;
const clampWidth = (w: number) => Math.min(520, Math.max(220, w));

// Left rail: the module launcher, the report library and the git explorer.
// This component keeps the STATE (filter, open menus, collapse/expand sets,
// sort and grouping prefs, width) and the derivations (the report groups,
// the render order ⌘] / ⌘[ step through, the footer figures); the rows render
// in ModuleCard / CategorySection / ReportsList (+ ReportRow) / PublishedRows
// / RepoTab, which take every fact and handler as a prop. Category order is
// spec data resolved by orderCategories (categoryOrder.ts).
export function Sidebar({
  modules,
  reports,
  reportsError = "",
  showCost,
  pending,
  runStart,
  runTurns,
  parkedMods,
  onResumeParked,
  onCancelParked,
  headSHA,
  repo,
  activeReportId,
  staleSHAs,
  activity,
  tab,
  onTab,
  onRun,
  onCancel,
  onRunCategory,
  onToggleModule,
  onViewPrompt,
  onEditModule,
  onReportOrder,
  canPickAgent,
  onGenerateWith,
  onDryRun,
  lastRunMarks,
  onOpenReport,
  onCheckout,
  onCheckoutCommit,
  onReviewBranch,
  onPickFile,
  readReports,
  reviews,
  unreadOnly,
  onUnreadOnly,
  onMarkAllRead,
  onDeleteReport,
  onDeleteEarlierRuns,
  pinned,
  onTogglePin,
  published,
  publishedError = "",
  activePublished,
  onOpenPublished,
}: {
  modules: ModuleSpec[];
  reports: ReportMeta[];
  // Set when the report listing FAILED: the empty state then says so instead
  // of "No reports yet" (an unreadable store is not an empty one).
  reportsError?: string;
  pending: Record<string, string>;
  runStart: Record<string, number>; // module_id -> run start epoch ms
  // module_id -> the live turn meter; absent or budget 0 means "not reported"
  // (the same never-invent rule every usage readout follows).
  runTurns: Record<string, { n: number; budget: number }>;
  // module_id -> park message, for runs waiting at the turn ceiling: the card
  // must say "parked", not keep a spinner running for a run that is waiting
  // for the USER. The card rows and the activity panel's chips offer the same
  // Resume/Cancel pair (one shared handler set in app.tsx); the chips remain
  // the only surface for parks in OTHER projects and hidden/off-tab modules.
  parkedMods: Record<
    string,
    { runId: string; budget: number; message: string }[]
  >;
  onResumeParked: (runId: string) => void;
  onCancelParked: (runId: string) => void;
  headSHA: string;
  repo: RepoInfo | null;
  activeReportId: string;
  staleSHAs: string[];
  activity: Record<string, string>;
  tab: SideTab;
  onTab: (t: SideTab) => void;
  onRun: (m: ModuleSpec) => void;
  onCancel: (m: ModuleSpec) => void;
  onRunCategory: (category: string) => void;
  onToggleModule: (m: ModuleSpec, enabled: boolean) => void;
  onViewPrompt: (m: ModuleSpec) => void;
  // "Edit module…": opens the spec's file (a built-in is copied first).
  onEditModule: (m: ModuleSpec) => void;
  // The Reports list's render order (the ids its rows open), for ⌘] / ⌘[.
  // Called whenever the order changes; the shell keeps it in a ref.
  onReportOrder?: (ids: string[]) => void;
  // "Generate with…" — offered when this build registers more than one agent; the
  // pick itself happens in GenerateWithDialog (the reserved per-run option).
  canPickAgent: boolean;
  onGenerateWith: (m: ModuleSpec) => void;
  // Whether the Reports summary states dollars (Settings → Activity).
  showCost: boolean;
  // Dry run: the assembled prompt, no agent (useRunActions.dryRun).
  onDryRun: (m: ModuleSpec) => void;
  // module id → tooltip for a "last run failed" marker (runHistory.ts);
  // absent when the newest run finished or a newer report exists.
  lastRunMarks: Record<string, string>;
  onOpenReport: (id: string) => void;
  onCheckout: (ref: string) => void;
  // Separate from onCheckout because the risk is different: picking a branch from
  // the dropdown is a deliberate two-step act, while a commit row sits in a list
  // the user also scans to READ (the row tooltip carries the subject and author),
  // one stray click from detaching HEAD. useProjectData.ts routes this one through a
  // confirmation; the dropdown stays immediate.
  onCheckoutCommit: (sha: string, short: string) => void;
  onReviewBranch: () => void;
  // Takes the module, because the picker runs THAT module via its own
  // file_param — a zero-arg callback would lose the identity of the card it is
  // on and run deep-dive for everyone.
  onPickFile: (m: ModuleSpec) => void;
  readReports: Set<string>; // report ids the user has opened
  reviews: Record<string, Review>; // report id -> human review (reviewed mark + note)
  unreadOnly: boolean;
  onUnreadOnly: (v: boolean) => void;
  onMarkAllRead: () => void;
  onDeleteReport: (r: ReportMeta) => void;
  onDeleteEarlierRuns: (latest: ReportMeta, earlier: ReportMeta[]) => void;
  // Pinned report IDENTITIES (reportIdentity — a pin survives regeneration),
  // persisted per project in app.tsx. Pinned groups sort first under every
  // order (reportSort.ts).
  pinned: Set<string>;
  onTogglePin: (r: ReportMeta) => void;
  // Reports committed in the repo (not ours) — see the "From the repo" section.
  published: PublishedReport[];
  // Set when the LISTING failed: the rows above may be stale, and a stale row
  // is not "no longer published" (invariant 12 — never a failure as a verdict).
  publishedError?: string;
  activePublished: string; // file name of the open one, "" when none
  onOpenPublished: (p: PublishedReport) => void;
}) {
  const staleSet = useMemo(() => new Set(staleSHAs), [staleSHAs]);
  const reportSHAs = useMemo(
    () => new Set(reports.map((r) => r.sha)),
    [reports],
  );
  const byModule = useMemo(() => {
    const map = new Map<string, ReportMeta[]>();
    for (const r of reports) {
      const l = map.get(r.module_id) ?? [];
      l.push(r);
      map.set(r.module_id, l);
    }
    return map;
  }, [reports]);
  // The Reports summary's spend figure. Memoized and computed once: calling
  // totalUsage(reports) inline costs a full pass over every stored report on
  // every sidebar render, and twice over when both the count and the spend read
  // it — share this value rather than re-summing.
  const usage = useMemo(() => totalUsage(reports), [reports]);
  // Group by report identity (report_id + subject — see reportIdentity), so a
  // multi-report module like architecture keeps context and container as separate
  // run-histories, and deep-dive keeps each topic/file distinct.
  const byReport = useMemo(() => {
    const map = new Map<string, ReportMeta[]>();
    for (const r of reports) {
      const key = reportIdentity(r);
      const l = map.get(key) ?? [];
      l.push(r);
      map.set(key, l);
    }
    return map;
  }, [reports]);

  // The current run of every report group, for the Reports tab's unread
  // chip: counts derive from runs[0], the same run the row dot reads.
  const latestRuns = useMemo(
    () => [...byReport.values()].map((runs) => runs[0]).filter(Boolean),
    [byReport],
  );

  // How many report identities share each report_id: >1 means a subject-scoped
  // module, whose subjects all publish to one `<report_id>.md` — the publish
  // mark then attributes that file only on a matching commit (publishStatus.ts).
  const identitiesPerReportId = useMemo(() => {
    const n = new Map<string, number>();
    for (const runs of byReport.values()) {
      const rid = runs[0]?.report_id;
      if (rid) n.set(rid, (n.get(rid) ?? 0) + 1);
    }
    return n;
  }, [byReport]);

  const [filter, setFilter] = useState("");
  useEffect(() => setFilter(""), [tab]); // each tab starts unfiltered
  const q = filter.trim().toLowerCase();
  // The Modules tab's text filter, at component scope because two surfaces
  // apply it: the list (each category's rows, the Hidden section) and the
  // footer summary, which must count the same rows the list shows.
  const moduleMatches = (m: ModuleSpec) =>
    !q ||
    m.name.toLowerCase().includes(q) ||
    m.description.toLowerCase().includes(q);

  const [menuFor, setMenuFor] = useState("");
  usePopoverClose(!!menuFor, ".mod-menu-wrap", () => setMenuFor(""));

  // category action menu (kebab on the category header), keyed by title
  const [catMenuFor, setCatMenuFor] = useState("");
  usePopoverClose(!!catMenuFor, ".cat-menu-wrap", () => setCatMenuFor(""));

  const [collapsedCats, setCollapsedCats] = useState<Set<string>>(() => {
    try {
      return new Set<string>(JSON.parse(load("collapsedcats", "[]")));
    } catch {
      return new Set<string>();
    }
  });
  // Computed from the current state and persisted OUTSIDE the setState call:
  // updaters must stay pure (StrictMode may invoke them twice), and a click is
  // a discrete event, so reading `collapsedCats` directly is not a stale read.
  const toggleCat = (c: string) => {
    const next = new Set(collapsedCats);
    if (next.has(c)) next.delete(c);
    else next.add(c);
    setCollapsedCats(next);
    save("collapsedcats", JSON.stringify([...next]));
  };

  // Reports-list sort order — a sidebar-local pref like collapsedcats/sidewidth
  // (global, not per project: a preferred ordering belongs to the reader). The
  // persisted string is validated on load; see reportSort.ts.
  const [sort, setSort] = useState<ReportSort>(() =>
    parseReportSort(load("reportsort", "")),
  );
  const changeSort = (v: string) => {
    const s = parseReportSort(v);
    setSort(s);
    save("reportsort", s);
  };
  // Reports-list grouping, persisted the same way. Collapsed sections are
  // session-only (like expandedRuns): keyed `${groupBy}:${section}` so a
  // category and a module that share a name never share a toggle.
  const [groupBy, setGroupBy] = useState<ReportGroupBy>(() =>
    parseReportGroupBy(load("reportgroup", "")),
  );
  const changeGroupBy = (v: string) => {
    const g = parseReportGroupBy(v);
    setGroupBy(g);
    save("reportgroup", g);
  };
  const [collapsedSections, setCollapsedSections] = useState<Set<string>>(
    new Set(),
  );
  const toggleSection = (id: string) =>
    setCollapsedSections((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  // Which modules have their earlier runs expanded in the Reports list.
  const [expandedRuns, setExpandedRuns] = useState<Set<string>>(new Set());
  const toggleRuns = (mid: string) =>
    setExpandedRuns((prev) => {
      const next = new Set(prev);
      if (next.has(mid)) next.delete(mid);
      else next.add(mid);
      return next;
    });

  const [width, setWidth] = useState(() =>
    clampWidth(Number(load("sidewidth", "")) || DEFAULT_WIDTH),
  );
  const [dragging, setDragging] = useState(false);

  const saveWidth = (w: number) => save("sidewidth", String(w));

  // Drag the right edge; mechanics live in dragPointer (shared with the two
  // height-resized panels) — this owns the clamp and the sidewidth persistence.
  const startResize = (e: React.PointerEvent<HTMLDivElement>) => {
    const startX = e.clientX;
    const startW = width;
    let last = startW;
    setDragging(true);
    dragPointer(e, {
      cursor: "col-resize",
      onMove: (ev) => {
        // Pointer deltas arrive zoomed; the width is a layout length (uiScale.ts).
        last = clampWidth(startW + (ev.clientX - startX) / uiZoom());
        setWidth(last);
      },
      onEnd: () => {
        setDragging(false);
        saveWidth(last);
      },
    });
  };

  const resetWidth = () => {
    setWidth(DEFAULT_WIDTH);
    saveWidth(DEFAULT_WIDTH);
  };

  const groups = useMemo(() => {
    const map = new Map<string, ModuleSpec[]>();
    for (const m of modules) {
      const c = m.category || "Other";
      map.set(c, [...(map.get(c) ?? []), m]);
    }
    return orderCategories(map.keys()).map((c) => ({
      category: c,
      mods: map.get(c)!,
    }));
  }, [modules]);

  // The Reports list after the search box + the unread filter, and what those
  // filters leave visible for the summary. Computed here rather than inside
  // the list's IIFE because the summary renders in the sidebar's FOOTER,
  // outside the scroller, and the list and the footer must read one set of
  // figures.
  const reportList = useMemo(() => {
        const unsorted = [...byReport.entries()].flatMap(([rid, runs]) => {
          const matched = runs.filter(
            (r) =>
              !q ||
              r.title.toLowerCase().includes(q) ||
              r.module_id.toLowerCase().includes(q) ||
              r.sha.startsWith(q),
          );
          if (!matched.length) return [];
          // The group's TRUE latest (runs[0]), not the newest run
          // surviving the text filter: the unread chip counts from
          // runs[0], and the two surfaces must agree when a sha/text
          // filter happens to match only an older run.
          if (unreadOnly && readReports.has(runs[0].id)) return [];
          return [{ rid, runs, matched, older: matched.slice(1) }];
        });
        // What the filters leave visible, for the summary line: every run
        // that survived the text filter inside every group that survived
        // the unread filter. Summed only while a filter is active — the
        // unfiltered total is the memoized `usage`, and this component
        // re-renders once a second during a run.
        const narrowed = !!q || unreadOnly;
        const shown = unsorted.flatMap((g) => g.matched);
        const shownUsage = narrowed ? totalUsage(shown) : usage;
    // The sort (keyed on each group's TRUE latest run, runs[0] — the same run
    // the unread chip and the row dot read, so the three agree), then sections
    // over the sorted groups; "none" is one header-less section, so the
    // ungrouped list renders exactly as before. Computed here, not in the
    // list's render, because ⌘] / ⌘[ step through this same order
    // (onReportOrder → reportNav.ts) and the two must not disagree.
    const groups = sortReportGroups(unsorted, sort, {
      staleSHAs: staleSet,
      modules,
      pinned,
      identity: reportIdentity,
    });
    const sections = groupReportGroups(groups, groupBy, {
      modules,
      staleSHAs: staleSet,
    });
    // The ids the rows open, in render order: every group's latest run.
    const order = sections.flatMap((sec) => sec.items.map((g) => g.runs[0].id));
    return { unsorted, narrowed, shown, shownUsage, groups, sections, order };
  }, [byReport, q, unreadOnly, readReports, usage, sort, staleSet, modules, pinned, groupBy]);
  useEffect(() => {
    onReportOrder?.(reportList.order);
  }, [reportList.order, onReportOrder]);

  // The Repository tab's commits after the text filter. The backend loads the
  // most recent N (App.RepoInfo's Commits), so the filter searches only those —
  // the footer says how many, and the empty text names the window, so a miss
  // on an older subject never reads as "no such commit".
  const shownCommits = useMemo(
    () =>
      (repo?.commits ?? []).filter(
        (c) =>
          !q ||
          c.subject.toLowerCase().includes(q) ||
          c.short.startsWith(q) ||
          c.author.toLowerCase().includes(q),
      ),
    [repo, q],
  );

  return (
    <aside className="sidebar" style={{ width }}>
      <div
        className={`side-resize ${dragging ? "dragging" : ""}`}
        title="Drag to resize — double-click to reset"
        onPointerDown={startResize}
        onDoubleClick={resetWidth}
      />
      {/* A real tab set, like Help/Settings/the report's sibling outputs — the
          same UI pattern should not be three buttons here and a tablist there.
          One shared panel serves all three, so each tab points at it and the
          panel names the active tab back. */}
      <div
        className="side-tabs"
        role="tablist"
        aria-label="Sidebar sections"
        onKeyDown={tabKeyNav}
      >
        {SIDE_TABS.map((t) => (
          <button
            key={t.id}
            id={`side-tab-${t.id}`}
            role="tab"
            aria-selected={tab === t.id}
            aria-controls="side-panel"
            className={`side-tab ${tab === t.id ? "active" : ""}`}
            onClick={() => onTab(t.id)}
          >
            {t.label}
          </button>
        ))}
      </div>
      <div className="side-filter">
        <Search size={12} />
        <input
          value={filter}
          placeholder={FILTER_PLACEHOLDER[tab]}
          aria-label={FILTER_PLACEHOLDER[tab]}
          onChange={(e) => setFilter(e.currentTarget.value)}
          onKeyDown={(e) => {
            // Escape is "clear the filter" here, and it must not reach the
            // shell's document listener, whose Escape closes the open REPORT.
            if (e.key !== "Escape") return;
            e.preventDefault();
            e.stopPropagation();
            if (filter) setFilter("");
            else e.currentTarget.blur();
          }}
        />
        {filter && (
          <button
            className="icon-btn"
            title="Clear filter"
            onClick={() => setFilter("")}
          >
            <X size={11} />
          </button>
        )}
      </div>
      {/* Reports-tab sort + group pickers: pinned beside the filter, outside
          the scroller, so they stay put while the list scrolls. Two
          fixed-width triggers that wrap at narrow sidebar widths. */}
      {tab === "reports" && reports.length > 0 && (
        <div className="rlist-controls">
          <Select
            className="rlist-sort"
            ariaLabel="Sort reports"
            value={sort}
            options={REPORT_SORTS}
            onChange={changeSort}
            title="Sort reports"
          />
          <Select
            className="rlist-sort"
            ariaLabel="Group reports"
            value={groupBy}
            options={REPORT_GROUPINGS}
            onChange={changeGroupBy}
            title="Group reports"
          />
        </div>
      )}
      <div className="side-scroll-wrap">
        <div className="side-fade" />
        <div
          className="side-scroll"
          id="side-panel"
          role="tabpanel"
          aria-labelledby={`side-tab-${tab}`}
        >
        {tab === "modules" &&
          (() => {
            const moduleRow = (m: ModuleSpec) => (
              <ModuleCard
                key={m.id}
                m={m}
                runs={byModule.get(m.id) ?? []}
                pending={!!pending[m.id]}
                parked={parkedMods[m.id] ?? NO_PARKS}
                runStart={runStart[m.id]}
                turns={runTurns[m.id]}
                activity={activity[m.id]}
                failedMark={lastRunMarks[m.id]}
                staleSet={staleSet}
                menuOpen={menuFor === m.id}
                onMenu={(open) => setMenuFor(open ? m.id : "")}
                canPickAgent={canPickAgent}
                onRun={onRun}
                onCancel={onCancel}
                onToggleModule={onToggleModule}
                onViewPrompt={onViewPrompt}
                onEditModule={onEditModule}
                onGenerateWith={onGenerateWith}
                onDryRun={onDryRun}
                onPickFile={onPickFile}
                onOpenReport={onOpenReport}
                onResumeParked={onResumeParked}
                onCancelParked={onCancelParked}
              />
            );
            const hidden = modules.filter((m) => !m.enabled && moduleMatches(m));
            const catSection = (
              title: string,
              mods: ModuleSpec[],
              canRun = true,
              // The synthetic "Hidden" section passes its own id: a user spec
              // may legitimately declare category = "Hidden" (categories are
              // free-form spec data), and sharing the title as key/collapse id
              // would give React duplicate sibling keys and yoke the two
              // sections to one collapse toggle. Two accepted residuals: a
              // collapse stored under the bare title "Hidden" is ignored (one
              // cosmetic pref, re-collapsible in a click), and a spec declaring
              // category = "__hidden__" still collides — categories are
              // free-form, so NO id is collision-proof; this one is merely not
              // a name anyone writes.
              sectionId = title,
            ) => (
              <CategorySection
                key={sectionId}
                title={title}
                // an active filter overrides collapse so matches stay visible
                collapsed={!q && collapsedCats.has(sectionId)}
                mods={mods}
                pending={pending}
                canRun={canRun}
                menuOpen={catMenuFor === title}
                onMenu={(open) => setCatMenuFor(open ? title : "")}
                onToggle={() => toggleCat(sectionId)}
                onRunCategory={onRunCategory}
              >
                {mods.map(moduleRow)}
              </CategorySection>
            );
            const visible = groups
              .map(({ category, mods }) => ({
                category,
                mods: mods.filter((m) => m.enabled && moduleMatches(m)),
              }))
              .filter(({ mods }) => mods.length > 0);
            if (!visible.length && !hidden.length)
              return (
                <div className="muted small-text side-empty">
                  No modules match “{filter}”.
                </div>
              );
            return (
              <>
                {visible.map(({ category, mods }) => catSection(category, mods))}
                {hidden.length > 0 &&
                  catSection("Hidden", hidden, false, "__hidden__")}
              </>
            );
          })()}

        {tab === "reports" && !reports.length && (
          <div className="muted small-text side-empty" title={reportsError || undefined}>
            {reportsError
              ? "Stored reports couldn't be read — the error banner says why; the list is not empty, it is unknown."
              : "No reports yet — generate one from the Modules tab."}
          </div>
        )}
        {tab === "reports" && reports.length > 0 && (
          <ReportsList
            latest={latestRuns}
            sections={reportList.sections}
            groupsShown={reportList.groups.length}
            q={q}
            groupBy={groupBy}
            unreadOnly={unreadOnly}
            onUnreadOnly={onUnreadOnly}
            onMarkAllRead={onMarkAllRead}
            readReports={readReports}
            collapsedSections={collapsedSections}
            onToggleSection={toggleSection}
            expandedRuns={expandedRuns}
            onToggleRuns={toggleRuns}
            onDeleteEarlierRuns={onDeleteEarlierRuns}
            activeReportId={activeReportId}
            pinned={pinned}
            reviews={reviews}
            staleSet={staleSet}
            published={published}
            identitiesPerReportId={identitiesPerReportId}
            onOpenReport={onOpenReport}
            onTogglePin={onTogglePin}
            onDeleteReport={onDeleteReport}
          />
        )}
        {/* Reports the team committed into the repo, kept in their own section
            below the local library — they are not ours, so they never mix into
            the run-grouped list above (no history, no unread marks, no cost). */}
        {tab === "reports" && publishedError && (
          <div className="muted small-text side-empty" title={publishedError}>
            Published reports couldn't be read — the rows below may be stale.
          </div>
        )}
        {tab === "reports" && published.length > 0 && (
          <PublishedRows
            published={published}
            activePublished={activePublished}
            onOpenPublished={onOpenPublished}
          />
        )}
        {tab === "repository" && !repo && (
          <div className="muted small-text side-empty">
            No repository information for this project.
          </div>
        )}
        {tab === "repository" && repo && (
          <RepoTab
            repo={repo}
            headSHA={headSHA}
            q={q}
            shownCommits={shownCommits}
            reportSHAs={reportSHAs}
            onCheckout={onCheckout}
            onCheckoutCommit={onCheckoutCommit}
            onReviewBranch={onReviewBranch}
          />
        )}
        </div>
      </div>
      {/* The Reports summary, anchored under the list: what the filters leave
          visible and what it cost, always in view while the list scrolls.
          Gated on a positive total, like every other cost readout: 0 means "the
          agent did not report a cost", never "free", and an adapter that
          reports tokens but not money (Codex) would otherwise label every
          project "$0.00 total". A filtered subset whose runs reported no cost
          shows no figure, never "$0.00 of $9.80", which would read as free.
          Shares totalUsage with the dashboard rather than re-summing here. */}
      {/* The Modules summary: how many modules this project has (built-in +
          overlays, hidden ones included), how many have a report, how many are
          hidden — and, under a filter, how many of them the list is showing.
          Same footer the Reports tab uses, so the two tabs read alike. */}
      {tab === "modules" && modules.length > 0 && (
        <div className="side-foot muted small-text mono">
          {q
            ? `${modules.filter(moduleMatches).length} of ${modules.length}`
            : modules.length}{" "}
          module{modules.length === 1 ? "" : "s"}
          {(() => {
            const generated = modules.filter((m) =>
              reports.some((r) => r.module_id === m.id),
            ).length;
            const hidden = modules.filter((m) => !m.enabled).length;
            return (
              (generated > 0 ? ` · ${generated} generated` : "") +
              (hidden > 0 ? ` · ${hidden} hidden` : "")
            );
          })()}
        </div>
      )}
      {tab === "repository" && repo && repo.commits.length > 0 && (
        <div className="side-foot muted small-text mono">
          {q
            ? `${shownCommits.length} of the latest ${repo.commits.length} commits`
            : `latest ${repo.commits.length} commit${repo.commits.length === 1 ? "" : "s"}`}
        </div>
      )}
      {tab === "reports" && reports.length > 0 && (
        <div className="side-foot muted small-text mono">
          {reportList.narrowed
            ? `${reportList.shown.length} of ${reports.length}`
            : reports.length}{" "}
          report{reports.length === 1 ? "" : "s"}
          {showCost &&
            reportList.shownUsage.costUSD > 0 &&
            (reportList.narrowed && usage.costUSD > 0
              ? ` · $${reportList.shownUsage.costUSD.toFixed(2)} of $${usage.costUSD.toFixed(2)}`
              : ` · $${reportList.shownUsage.costUSD.toFixed(2)} total`)}
        </div>
      )}
    </aside>
  );
}
