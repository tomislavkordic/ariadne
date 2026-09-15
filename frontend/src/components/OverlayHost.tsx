import type { Dispatch, SetStateAction } from "react";
import type { UiScale } from "../uiScale";
import { type ConfirmReq, type Overlay } from "../overlay";
import type {
  ModuleSpec,
  ProjectInfo,
  RepoInfo,
  ReportMeta,
  SearchHit,
  SearchResult,
  Settings,
} from "../types";
import { ParamsForm } from "./ParamsForm";
import { SettingsDialog, type Mode, type Theme } from "./SettingsDialog";
import { CommandPalette, type Command } from "./CommandPalette";
import { HelpDialog } from "./HelpDialog";
import { ReviewBranchDialog } from "./ReviewBranchDialog";
import { FilePickDialog } from "./FilePickDialog";
import { FileMentionsDialog } from "./FileMentionsDialog";
import {
  ExportHandbookDialog,
  type HandbookCandidate,
  type HandbookFormat,
} from "./ExportHandbookDialog";
import { ConfirmDialog } from "./ConfirmDialog";
import { PromptDialog } from "./PromptDialog";
import { ModuleCheckDialog } from "./ModuleCheckDialog";
import { UsageDialog } from "./UsageDialog";
import { CodeViewer } from "./CodeViewer";
import { DryRunDialog } from "./DryRunDialog";
import { RunHistoryDialog } from "./RunHistoryDialog";
import { GenerateWithDialog } from "./GenerateWithDialog";

// The modal layer: renders whichever member of the Overlay union is open
// (overlay.ts — exactly one at a time, by construction) plus the confirmation
// QUEUE that stacks on top of it. Pure presentation over state app.tsx owns;
// every fact shown and action fired arrives as a prop. Toasts, the notice
// banner and the non-modal Q&A dock are deliberately NOT here — they are not
// modal and never contend for the one slot.
export function OverlayHost({
  overlay: ov,
  projectId,
  projects,
  openReportAnywhere,
  repo,
  reports,
  version,
  closeOverlay,
  closeOverlayIf,
  setOverlay,
  lastParams,
  recentParams,
  runFromForm,
  explainFile,
  runOnFileById,
  agents,
  defaultAgent,
  onGenerateWith,
  mode,
  theme,
  readable,
  onReadable,
  uiScale,
  onUiScale,
  showCost,
  onShowCost,
  logLimit,
  onLogLimit,
  registerCloseGuard,
  reloadModules,
  editModule,
  staleShas,
  onMode,
  onTheme,
  onSettingsSaved,
  commands,
  onOpenReport,
  runSearch,
  openHit,
  reviewBranch,
  onOpenMention,
  handbookCandidates,
  handbookBusy,
  exportHandbook,
  confirms,
  dropConfirm,
  openExternal,
}: {
  overlay: Overlay | null;
  projectId: string;
  projects: ProjectInfo[];
  // The run history spans projects; opening one of its reports may switch.
  openReportAnywhere: (reportId: string, projectId: string) => void;
  repo: RepoInfo | null;
  reports: ReportMeta[];
  version: string;
  closeOverlay: () => void;
  closeOverlayIf: (kind: Overlay["kind"]) => void;
  setOverlay: Dispatch<SetStateAction<Overlay | null>>;
  // params form
  lastParams: (moduleId: string) => Record<string, string>;
  recentParams: (moduleId: string) => Record<string, string[]>;
  runFromForm: (m: ModuleSpec, vals: Record<string, string>, agent?: string) => void;
  // The file picker's two targets, resolved at pick time (see overlay.ts);
  // runOnFileById refuses an id the CURRENT module list lacks, audibly.
  explainFile: (path: string) => void;
  runOnFileById: (moduleId: string, path: string) => void;
  // "Generate with…": the registered agents, the default, and the run to start.
  agents: string[];
  defaultAgent: string;
  onGenerateWith: (m: ModuleSpec, agentId: string) => void;
  // settings
  mode: Mode;
  theme: Theme;
  readable: boolean;
  onReadable: (v: boolean) => void;
  uiScale: UiScale;
  onUiScale: (s: UiScale) => void;
  // Dollar figures on/off — Settings edits it, the run history obeys it.
  showCost: boolean;
  onShowCost: (v: boolean) => void;
  // Activity log lines kept (activityLog.ts) — Settings edits it.
  logLimit: number;
  onLogLimit: (n: number) => void;
  // Settings registers a close guard while mounted so the shell's overlay
  // shortcuts get its discard prompt (see SettingsDialog).
  registerCloseGuard: (guard: (() => boolean) | null) => void;
  // ⌘K → Reload modules, also offered from the Custom modules dialog.
  reloadModules: () => void;
  // The prompt viewer's "Edit module…" (App.EditModule via the shell).
  editModule: (m: ModuleSpec) => void;
  // The dashboard's stale set (null = staleness unknown), for the handbook
  // dialog's per-row "predates HEAD" mark.
  staleShas: string[] | null;
  onMode: (m: Mode) => void;
  onTheme: (t: Theme) => void;
  // SaveSettings' stored result, so the shell's agent roster stays current.
  onSettingsSaved: (s: Settings) => void;
  // palette
  commands: Command[];
  onOpenReport: (reportId: string) => void;
  runSearch: (q: string) => Promise<SearchResult>;
  openHit: (hit: SearchHit, query: string) => void;
  // review a branch
  reviewBranch: (branch: string, base: string) => void;
  // file mentions: open the report at the cited location
  onOpenMention: (reportId: string, cite: string) => void;
  // handbook
  handbookCandidates: HandbookCandidate[];
  handbookBusy: boolean;
  exportHandbook: (ids: string[], format: HandbookFormat) => Promise<void>;
  // the confirmation queue
  confirms: (ConfirmReq & { uid: number })[];
  dropConfirm: () => void;
  // source viewer fallback
  openExternal: (file: string, line: number) => Promise<void>;
}) {
  return (
    <>
      {ov?.kind === "params" && (
        <ParamsForm
          // Keyed by module: a same-kind replacement must mount a fresh form,
          // not reuse this one's seeded values (the same rule PromptDialog
          // needed for a slow fetch).
          key={ov.module.id}
          module={ov.module}
          // The prefill wins over the last-used values: a path just picked in the
          // file dialog is a deliberate choice, the remembered one is not.
          initial={{ ...lastParams(ov.module.id), ...ov.prefill }}
          recent={recentParams(ov.module.id)}
          intent={ov.intent}
          agent={ov.agent}
          onCancel={closeOverlay}
          onSubmit={(vals) => {
            const m = ov.module;
            if (ov.intent === "dryRun") {
              // Replace the form with the preview of exactly these inputs; the
              // dialog's own "Run it" is what enqueues.
              setOverlay({ kind: "dryRun", module: m, params: vals, agent: ov.agent });
              return;
            }
            closeOverlay();
            runFromForm(m, vals, ov.agent);
          }}
        />
      )}

      {ov?.kind === "settings" && (
        <SettingsDialog
          initialTab={ov.tab}
          mode={mode}
          theme={theme}
          version={version}
          readable={readable}
          onReadable={onReadable}
          uiScale={uiScale}
          onUiScale={onUiScale}
          showCost={showCost}
          onShowCost={onShowCost}
          logLimit={logLimit}
          onLogLimit={onLogLimit}
          registerCloseGuard={registerCloseGuard}
          onMode={onMode}
          onTheme={onTheme}
          onSaved={onSettingsSaved}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "palette" && (
        <CommandPalette
          commands={commands}
          reports={reports}
          onOpenReport={onOpenReport}
          onSearch={runSearch}
          onOpenHit={openHit}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "help" && (
        <HelpDialog
          tab={ov.tab}
          onTab={(t) => setOverlay({ kind: "help", tab: t })}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "review" && repo && (
        <ReviewBranchDialog
          projectId={projectId}
          branches={repo.branches}
          current={repo.current}
          defaultBase={repo.default_base ?? ""}
          onReview={reviewBranch}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "filePick" && projectId && (
        <FilePickDialog
          projectId={projectId}
          label={ov.label}
          hint={ov.hint}
          // Resolved against the CURRENT handlers and module list (overlay.ts:
          // the overlay carries data, not a closure).
          onPick={(path) => {
            const pick = ov.pick;
            if (pick.kind === "explain") explainFile(path);
            else runOnFileById(pick.moduleId, path); // refuses an unknown id audibly
          }}
          // closeOverlayIf, not closeOverlay: picking a file runs onPick THEN
          // onClose in one click handler, and onPick may queue the params form
          // (a file_param module with a second required param). The
          // unconditional closer's setOverlay(null) would land last in the
          // same batch and silently clobber that form — the functional
          // updater sees the queued value and leaves it.
          onClose={() => closeOverlayIf("filePick")}
        />
      )}

      {ov?.kind === "fileMentions" && projectId && (
        <FileMentionsDialog
          projectId={projectId}
          onOpen={onOpenMention}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "handbook" && (
        <ExportHandbookDialog
          candidates={handbookCandidates}
          staleShas={staleShas}
          busy={handbookBusy}
          onExport={exportHandbook}
          onCancel={() => {
            if (!handbookBusy) closeOverlay();
          }}
        />
      )}

      {ov?.kind === "generateWith" && projectId && (
        <GenerateWithDialog
          key={ov.module.id}
          module={ov.module}
          agents={agents}
          defaultAgent={defaultAgent}
          onPick={(id) => {
            const m = ov.module;
            closeOverlay();
            onGenerateWith(m, id);
          }}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "prompt" && projectId && (
        <PromptDialog
          key={ov.module.id}
          module={ov.module}
          projectId={projectId}
          onEdit={editModule}
          onClose={closeOverlay}
        />
      )}

      {/* Not gated on projectId: the global layer is worth validating alone. */}
      {ov?.kind === "moduleCheck" && (
        <ModuleCheckDialog projectId={projectId} onReloadModules={reloadModules} onClose={closeOverlay} />
      )}

      {ov?.kind === "usage" && (
        <UsageDialog onClose={closeOverlay} currentProjectId={projectId} />
      )}

      {ov?.kind === "dryRun" && projectId && (
        <DryRunDialog
          projectId={projectId}
          module={ov.module}
          params={ov.params}
          agent={ov.agent}
          agents={agents}
          defaultAgent={defaultAgent}
          // A pick of the default drops the option, so the run is ordinary.
          onAgent={(id) =>
            setOverlay({
              kind: "dryRun",
              module: ov.module,
              params: ov.params,
              agent: id === defaultAgent ? undefined : id,
            })
          }
          onRun={(m, params, agent) => {
            closeOverlay();
            runFromForm(m, params, agent);
          }}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "runs" && (
        <RunHistoryDialog
          projectId={projectId}
          projects={projects}
          reports={reports}
          showCost={showCost}
          onOpenReport={openReportAnywhere}
          onClose={closeOverlay}
        />
      )}

      {ov?.kind === "code" && projectId && (
        <CodeViewer
          projectId={projectId}
          target={ov}
          onClose={closeOverlay}
          onOpenExternal={openExternal}
        />
      )}

      {/* LAST in the fragment on purpose: every overlay shares .overlay at one
          z-index, so DOM order is the z-stack, and the confirmation queue's
          promise to stack ON TOP of whatever is open (overlay.ts) is only true
          for dialogs rendered before it. Rendered mid-list it would sit under
          the run history, the code viewer or the dry run, focus-trapped and
          unreachable, the moment one of them raised a confirmation. */}
      {confirms[0] && (
        <ConfirmDialog
          // Keyed by request identity: the next confirmation mounts a FRESH
          // dialog rather than inheriting this one's instance and focus state,
          // and queuing one behind does not disturb the one on screen.
          key={confirms[0].uid}
          title={confirms[0].title}
          message={confirms[0].message}
          confirmLabel={confirms[0].confirmLabel}
          danger={confirms[0].danger}
          extra={confirms[0].extra}
          onConfirm={confirms[0].onConfirm}
          onCancel={dropConfirm}
        />
      )}
    </>
  );
}
