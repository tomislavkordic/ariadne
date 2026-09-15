// Single import point for the Wails-generated bindings, so the
// generated paths live in one place. These modules are produced by
// `wails dev` / `wails build` on first run — editor errors here are
// expected until then.
//
// The generated models type enum-like fields (kind) as plain string;
// cast those functions to the narrower shapes in types.ts.
import {
  FileMentions as _FileMentions,
  SearchReports as _SearchReports,
  GetSettings as _GetSettings,
  SaveSettings as _SaveSettings,
  ListModules as _ListModules,
  ListReports as _ListReports,
  ListReviews as _ListReviews,
  ReadReport as _ReadReport,
  SetReview as _SetReview,
  VerifyCitations as _VerifyCitations,
  VerifyPublishedReport as _VerifyPublishedReport,
  VerifyText as _VerifyText,
  ViewFile as _ViewFile,
  ValidateModules as _ValidateModules,
  UsageReport as _UsageReport,
  DryRunModule as _DryRunModule,
  RunHistory as _RunHistory,
  ParkedRuns as _ParkedRuns,
} from "../wailsjs/go/main/App";
import type {
  CitationReport,
  FileIndex,
  FileView,
  ModuleCheck,
  ModuleSpec,
  UsageReport as UsageReportT,
  DryRun,
  RunHistory as RunHistoryT,
  ReportBody,
  ReportMeta,
  Review,
  RunStatus,
  SearchResult,
  Settings,
} from "./types";

export {
  AddProject,
  AgentAvailability,
  AskProject,
  AskReport,
  CancelRun,
  CheckoutRef,
  ClearSpendLedger,
  CommitsSince,
  CreateModuleTemplate,
  DeleteReport,
  EditModule,
  ReloadModules,
  DetectAgents,
  ExplainFile,
  ListProjects,
  ListRepoFiles,
  Notify,
  OpenModuleFile,
  ProjectStaleness,
  ExportHandbook,
  ExportHandbookPDF,
  ExportPDF,
  ExportReport,
  ExportStatic,
  PublishReport,
  LoadProjectQA,
  LoadQA,
  OpenExternal,
  OpenPath,
  RelocateProject,
  RemoveProject,
  RepoExplorer,
  RevealReport,
  RevealPublished,
  ReviewBranch,
  ReviewWorktree,
  RunModule,
  SaveProjectQA,
  SaveQA,
  ListPublishedReports,
  ModulePrompt,
  QueueState,
  ReadPublishedReport,
  ResumeQueue,
  ResetSessionSpend,
  ResumeRun,
  ReviewRange,
  RevealConfigDir,
  ExportAnswer,
  OpenLogFile,
  SessionSpend,
  SetModuleEnabled,
  Version,
} from "../wailsjs/go/main/App";
export {
  EventsEmit,
  EventsOn,
  WindowIsFullscreen,
} from "../wailsjs/runtime/runtime";

// Narrow a binding's RETURN type and nothing else: the parameters stay the
// generated ones (`Parameters<F>`), so a Go signature change that regenerates
// the binding is a type error at every caller here, not a cast that keeps
// compiling against a hand-typed list. Curried because TypeScript cannot infer
// F while R is given explicitly.
type Bound = (...args: never[]) => Promise<unknown>;
const narrow =
  <R>() =>
  <F extends Bound>(f: F) =>
    f as unknown as (...args: Parameters<F>) => Promise<R>;

export const FileMentions = narrow<FileIndex>()(_FileMentions);
// The generated model types `layer` as string; narrow to OriginLayer.
export const ValidateModules = narrow<ModuleCheck[]>()(_ValidateModules);
export const UsageReport = narrow<UsageReportT>()(_UsageReport);
export const DryRunModule = narrow<DryRun>()(_DryRunModule);
export const RunHistory = narrow<RunHistoryT>()(_RunHistory);
// The generated Status class widens to the RunStatus shape (enum-like strings).
export const ParkedRuns = narrow<RunStatus[]>()(_ParkedRuns);
export const SearchReports = narrow<SearchResult>()(_SearchReports);
export const SetReview = narrow<Review>()(_SetReview);
export const ListReviews = narrow<Record<string, Review>>()(_ListReviews);
export const ListModules = narrow<ModuleSpec[]>()(_ListModules);
export const ListReports = narrow<ReportMeta[]>()(_ListReports);
export const ReadReport = narrow<ReportBody>()(_ReadReport);
// status is an enum-like string in the generated model — narrow it here.
export const VerifyCitations = narrow<CitationReport>()(_VerifyCitations);
export const VerifyPublishedReport = narrow<CitationReport>()(_VerifyPublishedReport);
export const VerifyText = narrow<CitationReport>()(_VerifyText);
export const GetSettings = narrow<Settings>()(_GetSettings);
// The one cast that narrows a PARAMETER too: Settings carries string[] and
// numbers the generated model types loosely, so both ends are reconciled here.
// Hand-typed on purpose — keep its arity in step with the binding.
export const SaveSettings = _SaveSettings as unknown as (
  s: Settings,
) => Promise<Settings>;
export const ViewFile = narrow<FileView>()(_ViewFile);
