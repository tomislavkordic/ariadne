import type { ReactNode } from "react";
import type { ModuleSpec } from "./types";
// Type-only import: erased at compile time, so this module stays free of any
// React/component runtime dependency.
import type { HelpTab } from "./components/HelpDialog";

// The app's MODAL layer, as one value.
//
// As independent booleans and nullables — render order as the z-stack — nothing
// would stop two modals being open at once, each with its own focus trap
// promising assistive tech that Tab is confined to IT, and each with its own
// document-level Escape handler. A union makes "one at a time" true by
// construction rather than by nobody having clicked two things — ⌘K over an open
// Settings replaces it instead of stacking on it.
//
// It does NOT solve nested modals in general, and SettingsDialog is the proof:
// its discard prompt is its own internal ConfirmDialog, so two Escape handlers
// still coexist there and its hand-coded stand-down is still required. Fixing
// that class needs "only the topmost overlay handles Escape", which every dialog
// would have to participate in. This union bounds the problem to the deliberate
// nesting instead of leaving it open to every pair of modals.
//
// What is deliberately NOT in here:
//   - toasts and the notice banner — not modal, must coexist with anything.
//   - the Q&A dock — non-modal on purpose (no focus trap; it sits beside the
//     content it is about), so it coexists with an open report.
//   - the confirm QUEUE — a confirmation legitimately stacks ON TOP of another
//     modal (Settings asking whether to discard edits), so it is a separate,
//     higher layer rather than a member of this mutually-exclusive set.
export type Overlay =
  // `tab` opens a specific Settings tab (the header brand opens About).
  | { kind: "settings"; tab?: string }
  | { kind: "palette" }
  // Usage & spend: app-level (the ledger spans every project), so it survives a
  // project switch like Settings does.
  | { kind: "usage" }
  | { kind: "help"; tab: HelpTab }
  | { kind: "review" }
  | { kind: "fileMentions" }
  | { kind: "handbook" }
  // Validation results for the custom module files (global + this project's).
  | { kind: "moduleCheck" }
  | { kind: "prompt"; module: ModuleSpec }
  // "Generate with…": pick the agent for one run of this module (GenerateWithDialog).
  | { kind: "generateWith"; module: ModuleSpec }
  // `agent` is the reserved per-run adapter choice ("Generate with…"), carried
  // through the form so it reaches the run the form submits (fileRun.ts
  // does the same for a picked path via prefill).
  // `intent` says what the filled form feeds: the run (default) or a dry run.
  | {
      kind: "params";
      module: ModuleSpec;
      prefill?: Record<string, string>;
      agent?: string;
      intent?: "run" | "dryRun";
    }
  // The assembled prompt for these inputs, no agent (DryRunDialog).
  | { kind: "dryRun"; module: ModuleSpec; params: Record<string, string>; agent?: string }
  // Run history — app-level like usage: the file spans every project and the
  // dialog filters, so a project switch must not close it.
  | { kind: "runs" }
  | { kind: "code"; file: string; line: number; sha: string }
  // The file picker carries what to do with the path: `file_param` is a
  // capability any module can declare, so the action belongs to whoever opened
  // it (see fileRun.ts).
  // DATA only, never a callback: a closure over the render that opened the
  // picker would carry that render's `modules`/`pending` into startRun's
  // provenance decision after they changed (a project switch, a pull landing
  // a repo spec). OverlayHost resolves the pick against the CURRENT handlers.
  | {
      kind: "filePick";
      label: string;
      hint: string;
      pick: { kind: "explain" } | { kind: "module"; moduleId: string };
    };

export type OverlayKind = Overlay["kind"];

// Overlays scoped to the CURRENT project, which a project switch must therefore
// close — their contents are about the project being left.
//
// Deriving the set from this list, rather than closing a few kinds by hand at the
// switch, is what keeps a new project-scoped overlay from being forgotten. That
// is not merely untidy for `params`: submitting a ParamsForm opened under project
// A runs it against whatever project is selected when you hit Generate, because
// run() reads the current projectId. Settings, the palette and Help are NOT
// project-scoped and
// stay open — closing someone's Settings dialog because they switched projects
// would be its own small rudeness.
const PROJECT_SCOPED: ReadonlySet<OverlayKind> = new Set<OverlayKind>([
  "review",
  "fileMentions",
  "handbook",
  // Its rows name THIS project's .clew/modules files (plus the global ones).
  "moduleCheck",
  "prompt",
  "generateWith",
  "params",
  "dryRun",
  "code",
  "filePick",
]);

export const isProjectScoped = (kind: OverlayKind): boolean =>
  PROJECT_SCOPED.has(kind);

// keptAcrossProjectSwitch returns the overlay that should still be showing after
// switching projects — null when the open one belonged to the project left behind.
export function keptAcrossProjectSwitch(o: Overlay | null): Overlay | null {
  return o && isProjectScoped(o.kind) ? null : o;
}

// ConfirmReq is one queued confirmation. Part of the modal layer, but not a member
// of Overlay: a confirmation stacks ON TOP of another modal (Settings asking
// whether to discard), which is exactly why it cannot be one of the mutually
// exclusive kinds above.
export interface ConfirmReq {
  title: string;
  message: string;
  // Required, not defaulted: a defaulted "Delete" would label a paid run or a
  // checkout as a delete the moment a caller forgot it.
  confirmLabel: string;
  // Red for the destructive, irreversible ones (delete a report, the ledger);
  // the primary style for the consequential-but-recoverable ones (a paid
  // run, a checkout, a spend reset) — so the colour keeps its meaning.
  danger?: boolean;
  extra?: ReactNode;
  onConfirm: () => void;
}
