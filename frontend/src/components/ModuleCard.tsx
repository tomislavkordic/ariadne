import {
  Eye,
  EyeOff,
  FileText,
  FlaskConical,
  History,
  LoaderCircle,
  MoreVertical,
  Pause,
  Pencil,
  Play,
  ScrollText,
  TriangleAlert,
  X,
} from "lucide-react";
import type { ModuleSpec, ReportMeta } from "../types";
import { menuKeyNav } from "../menuKeyNav";
import { originBadge } from "../moduleOrigin";
import { pickMenuItem } from "../pickMenuItem";
import { Elapsed } from "./Elapsed";

// One module row in the sidebar's Modules tab: name, origin badge and
// last-run mark, the kebab menu (View prompt · Edit module… · Dry run… ·
// Generate with… · Hide/Show), the file and run/cancel buttons, the parked
// rows, the live activity line or the description, and the latest-report
// chip. Pure presentation: every fact arrives as a prop from Sidebar, which
// keeps the state (the open menu, the report index) and the shell's handlers.
export function ModuleCard({
  m,
  runs,
  pending,
  parked,
  runStart,
  turns,
  activity,
  failedMark,
  staleSet,
  menuOpen,
  onMenu,
  canPickAgent,
  onRun,
  onCancel,
  onToggleModule,
  onViewPrompt,
  onEditModule,
  onGenerateWith,
  onDryRun,
  onPickFile,
  onOpenReport,
  onResumeParked,
  onCancelParked,
}: {
  m: ModuleSpec;
  runs: ReportMeta[]; // this module's stored reports, newest first
  pending: boolean; // a run of this module is queued, executing or parked
  // The runs of this module waiting at the turn ceiling (Sidebar's
  // parkedMods[m.id]); one Resume/Cancel row each.
  parked: { runId: string; budget: number; message: string }[];
  runStart?: number; // epoch ms of run:started; absent while queued
  turns?: { n: number; budget: number }; // the live turn meter
  activity?: string; // the latest agent activity line
  failedMark?: string; // tooltip for the "last run did not finish" marker
  staleSet: Set<string>;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  canPickAgent: boolean;
  onRun: (m: ModuleSpec) => void;
  onCancel: (m: ModuleSpec) => void;
  onToggleModule: (m: ModuleSpec, enabled: boolean) => void;
  onViewPrompt: (m: ModuleSpec) => void;
  onEditModule: (m: ModuleSpec) => void;
  onGenerateWith: (m: ModuleSpec) => void;
  onDryRun: (m: ModuleSpec) => void;
  onPickFile: (m: ModuleSpec) => void;
  onOpenReport: (id: string) => void;
  onResumeParked: (runId: string) => void;
  onCancelParked: (runId: string) => void;
}) {
  // A PARKED run stays in `pending` (it is not terminal) but nothing is
  // executing — the card's own Resume/Cancel row says so, and a spinner
  // beside it would claim the activity the park denies.
  const running = pending && !parked.length;
  const closeMenu = () => onMenu(false);
  return (
    <div className={`mod-row ${m.enabled ? "" : "off"}`}>
      <div className="mod-body">
        <div className="mod-line">
          <div className="mod-name" title={m.description}>
            {m.name}
          </div>
          {/* Where this module's PROMPT came from. A repo can ship
              .clew/modules/<id>.toml under a built-in's own id and name, so
              an unlabelled card would be indistinguishable from the one it
              replaced — see moduleOrigin.ts. Beside the name, but capped
              (.mod-origin max-width): the name is how you identify a module,
              so the longest label ("custom · replaces built-in") ellipsises
              itself — its title carries the full text — rather than eating
              the row on a narrow sidebar. */}
          {failedMark && (
            <span
              className="mod-failed"
              title={failedMark}
              aria-label="Last run did not finish"
            >
              <TriangleAlert size={11} />
            </span>
          )}
          {(() => {
            const badge = originBadge(m);
            if (!badge) return null;
            return (
              <span
                className={`mod-origin${badge.warn ? " warn" : ""}`}
                title={badge.title}
              >
                {badge.label}
              </span>
            );
          })()}
          <div className="mod-menu-wrap">
            <button
              className={`mod-menu-btn ${menuOpen ? "open" : ""}`}
              title="Module actions"
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={() => onMenu(!menuOpen)}
            >
              <MoreVertical size={12} />
            </button>
            {menuOpen && (
              <div className="mod-menu" role="menu" onKeyDown={menuKeyNav}>
                {/* Order: read it, change it, try it, run it — and hiding
                    last, the one entry that is about the list rather than
                    the module. */}
                {/* The disclosure chain's last link: badges say whose prompt
                    this is, the run gate warns — this shows it. */}
                <button
                  className="mod-menu-item"
                  role="menuitem"
                  autoFocus
                  onClick={(e) => pickMenuItem(e, ".mod-menu-btn", closeMenu, () => onViewPrompt(m))}
                >
                  <ScrollText size={12} />
                  View prompt
                </button>
                {/* Opens the spec's TOML; a built-in is copied into
                    ~/.clew/modules first (App.EditModule). */}
                <button
                  className="mod-menu-item"
                  role="menuitem"
                  onClick={(e) => pickMenuItem(e, ".mod-menu-btn", closeMenu, () => onEditModule(m))}
                >
                  <Pencil size={12} />
                  Edit module…
                </button>
                {/* What a run WOULD send, assembled and stopped before the
                    agent — free apart from git work. */}
                {m.enabled && !running && (
                  <button
                    className="mod-menu-item"
                    role="menuitem"
                    onClick={(e) => pickMenuItem(e, ".mod-menu-btn", closeMenu, () => onDryRun(m))}
                  >
                    <FlaskConical size={12} />
                    Dry run…
                  </button>
                )}
                {/* Per-run adapter choice: one entry that opens the agent
                    picker, so the menu stays the same length however many
                    adapters a build registers. */}
                {m.enabled && !running && canPickAgent && (
                  <button
                    className="mod-menu-item"
                    role="menuitem"
                    onClick={(e) => pickMenuItem(e, ".mod-menu-btn", closeMenu, () => onGenerateWith(m))}
                  >
                    <Play size={12} />
                    Generate with…
                  </button>
                )}
                <button
                  className="mod-menu-item"
                  role="menuitem"
                  onClick={(e) => pickMenuItem(e, ".mod-menu-btn", closeMenu, () => onToggleModule(m, !m.enabled))}
                >
                  {m.enabled ? <EyeOff size={12} /> : <Eye size={12} />}
                  {m.enabled ? "Hide module" : "Show module"}
                </button>
              </div>
            )}
          </div>
          {m.enabled && m.file_param && !running && (
            <button
              className="mod-run mod-file"
              title={`${m.name} on a file…`}
              onClick={() => onPickFile(m)}
            >
              <FileText size={12} />
            </button>
          )}
          {m.enabled &&
            (running ? (
              <button
                className="mod-run running"
                title="Cancel run"
                onClick={() => onCancel(m)}
              >
                <X size={12} />
              </button>
            ) : (
              <button
                className="mod-run"
                title={`Generate ${m.name} — a paid agent run`}
                onClick={() => onRun(m)}
              >
                <Play size={12} />
              </button>
            ))}
        </div>
        {parked.length ? (
          // Not gated on `running`: a park RESTORED from a previous launch is
          // not in `pending`, and it needs these controls most — the activity
          // panel chip is its only other surface. One row per parked run (see
          // myParked's list shape in app.tsx). Rendered BESIDE the running
          // row, not instead of it: a restored park and a fresh run of the
          // same module can coexist, and hiding the live activity line
          // exactly then would read as a stalled run.
          <div className="mod-parked-list">
            {parked.map((p) => (
              <div
                className="mod-activity mono mod-parked"
                key={p.runId}
                title={p.message}
              >
                <Pause size={11} />
                <span className="mod-elapsed">parked — out of turns</span>
                <button className="mod-park-btn" onClick={() => onResumeParked(p.runId)}>
                  {p.budget ? `Resume (+${p.budget})` : "Resume"}
                </button>
                <button className="mod-park-btn" onClick={() => onCancelParked(p.runId)}>
                  Cancel
                </button>
              </div>
            ))}
          </div>
        ) : null}
        {running ? (
          <div className="mod-activity mono" title="Latest agent activity">
            <LoaderCircle size={11} className="mod-spin" />
            <span className="mod-elapsed">
              {runStart != null ? <Elapsed since={runStart} /> : "queued"}
              {turns && turns.budget > 0 && (
                <span className="mod-turns" title="Agent turns used of this run's budget">
                  {" "}· {turns.n}/{turns.budget}
                </span>
              )}
            </span>
            {activity && <span className="mod-activity-text">{activity}</span>}
          </div>
        ) : !parked.length ? (
          <div className="mod-desc" title={m.description}>
            {m.description}
          </div>
        ) : null}
        {runs.length > 0 &&
          (() => {
            const latest = runs[0];
            const stale = staleSet.has(latest.sha);
            const sha7 = latest.sha.slice(0, 7);
            const note = stale ? "\nGenerated before the current HEAD" : "";
            const more = runs.length > 1 ? `\n+${runs.length - 1} older in Reports` : "";
            return (
              <div className="mod-chips">
                <button
                  className="chip mono"
                  title={`Latest report: ${latest.title}\nGenerated ${new Date(latest.created_at).toLocaleString()} at commit ${sha7}${note}${more}`}
                  onClick={() => onOpenReport(latest.id)}
                >
                  {stale && (
                    <span className="vintage-mark">
                      <History size={9} />
                    </span>
                  )}
                  {sha7}
                  {runs.length > 1 && ` ×${runs.length}`}
                </button>
              </div>
            );
          })()}
      </div>
    </div>
  );
}
