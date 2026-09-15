import type { Command } from "./components/CommandPalette";
import type { SideTab } from "./components/Sidebar";
import { MOD } from "./platform";

// The ⌘K palette's contents, as a pure function of what is currently true.
//
// Its own module for the reason every other derivation is: this is data
// construction, not wiring — inline in a component body it would be ~120 lines
// of imperative `push` rebuilt on every render with no way to assert what the
// palette offers. Which commands EXIST when is a real rule — "Review a
// branch…" only with a second branch, the digest only with unseen commits —
// and those conditions would be untestable inside JSX's scope.
//
// The gating inputs are narrowed to primitives (`branchCount`, `behind`)
// rather than passing whole repo/staleness objects: the DECISION stays here
// where it can be tested, while the caller keeps the plumbing.
export interface CommandContext {
  sidebarOpen: boolean;
  panelOpen: boolean;
  /** "" when no project is open — most commands are project-scoped. */
  projectId: string;
  /** Local branches; "Review a branch…" needs something to compare against. */
  branchCount: number;
  /** Commits the newest report trails HEAD by; 0 means nothing to digest. */
  behind: number;
  /** Whether the project has any stored reports — the handbook's raw material. */
  hasReports: boolean;

  toggleSidebar: () => void;
  togglePanel: () => void;
  goToTab: (tab: SideTab) => void;
  addProject: () => void;
  // Opens the header's project picker (⌘⇧O) — the palette is where a shortcut
  // gets discovered, so the one that switches projects needs a row here.
  switchProject: () => void;
  openSettings: () => void;
  openGuide: () => void;
  openShortcuts: () => void;
  askCodebase: () => void;
  reviewWorktree: () => void;
  newModule: (scope: "global" | "project") => void;
  // Validate the custom module files — the ~/.clew/modules ones always, plus
  // the open project's .clew/modules. Offered with or without a project: a
  // malformed GLOBAL module is skipped at startup with only a log line, and
  // this is where its author finds out why.
  validateModules: () => void;
  // Re-read the built-in + global module layers (App.ReloadModules), so a
  // module created or edited under ~/.clew/modules appears without a relaunch.
  reloadModules: () => void;
  // Usage & spend — session, month, all-time, and the ledger broken down.
  // App-level: the ledger spans every project.
  openUsage: () => void;
  // Run history — every terminal run, failures included. App-level like usage.
  runHistory: () => void;
  reviewBranch: () => void;
  explainFile: () => void;
  fileMentions: () => void;
  digest: () => void;
  exportHandbook: () => void;
}

export function buildCommands(c: CommandContext): Command[] {
  const cmds: Command[] = [
    {
      id: "cmd-sidebar",
      label: c.sidebarOpen ? "Hide sidebar" : "Show sidebar",
      hint: `${MOD}B`,
      run: c.toggleSidebar,
    },
    {
      id: "cmd-panel",
      label: c.panelOpen ? "Hide activity panel" : "Show activity panel",
      hint: `${MOD}J`,
      run: c.togglePanel,
    },
    {
      id: "cmd-modules",
      label: "Go to Modules",
      hint: `${MOD}1`,
      run: () => c.goToTab("modules"),
    },
    {
      id: "cmd-reports",
      label: "Go to Reports",
      hint: `${MOD}2`,
      run: () => c.goToTab("reports"),
    },
    {
      id: "cmd-repo",
      label: "Go to Repository",
      hint: `${MOD}3`,
      run: () => c.goToTab("repository"),
    },
    { id: "cmd-add", label: "Add repository…", run: c.addProject },
    {
      id: "cmd-switch-project",
      label: "Switch project…",
      hint: `${MOD}⇧O`,
      run: c.switchProject,
    },
    {
      id: "cmd-settings",
      label: "Open settings",
      hint: `${MOD},`,
      run: c.openSettings,
    },
    { id: "cmd-guide", label: "How to use Ariadne", run: c.openGuide },
    { id: "cmd-usage", label: "Usage & spend…", run: c.openUsage },
    { id: "cmd-runs", label: "Run history…", run: c.runHistory },
    {
      id: "cmd-help",
      label: "Keyboard shortcuts",
      hint: `${MOD}/`,
      run: c.openShortcuts,
    },
  ];
  if (c.projectId)
    cmds.push({
      id: "cmd-ask",
      label: "Ask the codebase",
      hint: `${MOD}⇧A`,
      run: c.askCodebase,
    });
  // Always offered; App.ReviewWorktree refuses a clean tree for free (before any
  // agent runs), so this needs no dirty flag on the refresh path to gate it.
  if (c.projectId)
    cmds.push({
      id: "cmd-review-worktree",
      // No ellipsis: this fires the run immediately, like "What changed since
      // the last report?" below. In this list "…" means the command asks for
      // something first.
      label: "Review my uncommitted changes",
      run: c.reviewWorktree,
    });
  // Authoring a module is the one part of the extensibility story the app can't
  // do for you; these scaffold a commented template and open it. The two scopes
  // are separate commands because the difference is consequential — a project
  // module travels to everyone who clones the repo.
  cmds.push({
    id: "cmd-new-module-global",
    label: "New custom module (yours only)…",
    run: () => c.newModule("global"),
  });
  if (c.projectId)
    cmds.push({
      id: "cmd-new-module-project",
      label: "New custom module (shared via this repo)…",
      run: () => c.newModule("project"),
    });
  // Always offered: a malformed ~/.clew/modules file is skipped at startup with
  // only a log line, so this must be reachable with no project open too.
  cmds.push({
    id: "cmd-validate-modules",
    label: c.projectId
      ? "Validate custom modules (yours + this repo's)…"
      : "Validate custom modules (yours)…",
    run: c.validateModules,
  });
  // Always offered, like Validate: the global layer exists with no project open.
  cmds.push({
    id: "cmd-reload-modules",
    label: "Reload modules",
    run: c.reloadModules,
  });
  if (c.projectId && c.branchCount > 1)
    cmds.push({
      id: "cmd-review",
      label: "Review a branch…",
      run: c.reviewBranch,
    });
  if (c.projectId)
    cmds.push({
      id: "cmd-explain",
      label: "Explain a file…",
      run: c.explainFile,
    });
  if (c.projectId)
    cmds.push({
      id: "cmd-filementions",
      label: "What reports say about a file…",
      run: c.fileMentions,
    });
  // The handbook is built FROM stored reports, so with none there is nothing
  // to offer — and the Help footer names this command, so its absence when it
  // could work would be a promise the palette breaks.
  if (c.projectId && c.hasReports)
    cmds.push({
      id: "cmd-handbook",
      label: "Export handbook…",
      run: c.exportHandbook,
    });
  if (c.behind > 0)
    cmds.push({
      id: "cmd-digest",
      label: "What changed since the last report?",
      run: c.digest,
    });
  return cmds;
}
