import { describe, expect, it } from "vitest";
import { buildCommands, type CommandContext } from "./commands";

const noop = () => {};

const ctx = (over: Partial<CommandContext> = {}): CommandContext => ({
  sidebarOpen: true,
  panelOpen: false,
  projectId: "proj-1",
  branchCount: 1,
  behind: 0,
  toggleSidebar: noop,
  togglePanel: noop,
  goToTab: noop,
  addProject: noop,
  switchProject: noop,
  openSettings: noop,
  openGuide: noop,
  openShortcuts: noop,
  askCodebase: noop,
  reviewWorktree: noop,
  newModule: noop,
  validateModules: noop,
  reloadModules: noop,
  openUsage: noop,
  runHistory: noop,
  reviewBranch: noop,
  explainFile: noop,
  fileMentions: noop,
  digest: noop,
  hasReports: false,
  exportHandbook: noop,
  ...over,
});

const ids = (c: CommandContext) => buildCommands(c).map((x) => x.id);

describe("buildCommands", () => {
  // The palette is the discovery surface: a command that is absent is a feature
  // the user cannot find. These are the rules that decide presence.
  it("hides every project-scoped command when no project is open", () => {
    const got = ids(ctx({ projectId: "" }));
    for (const id of [
      "cmd-ask",
      "cmd-review-worktree",
      "cmd-new-module-project",
      "cmd-explain",
      "cmd-filementions",
      "cmd-review",
    ])
      expect(got, id).not.toContain(id);
    // The app-level ones survive — you can still add a repo or open settings
    // with nothing selected, which is exactly the state a new user starts in.
    for (const id of ["cmd-add", "cmd-settings", "cmd-guide", "cmd-help", "cmd-usage"])
      expect(got, id).toContain(id);
    // Authoring a GLOBAL module needs no project; the per-repo one does.
    expect(got).toContain("cmd-new-module-global");
    // Validation too: a malformed global module is only ever logged at startup,
    // so the way to find out why must not require opening a project first.
    expect(got).toContain("cmd-validate-modules");
    expect(got).toContain("cmd-reload-modules");
  });

  it("offers module validation with and without a project, wording the scope", () => {
    const withProject = buildCommands(ctx()).find((c) => c.id === "cmd-validate-modules");
    const without = buildCommands(ctx({ projectId: "" })).find((c) => c.id === "cmd-validate-modules");
    expect(withProject?.label).toContain("this repo");
    expect(without?.label).not.toContain("this repo");
  });

  it("offers a branch review only when there is something to compare against", () => {
    expect(ids(ctx({ branchCount: 1 }))).not.toContain("cmd-review");
    expect(ids(ctx({ branchCount: 2 }))).toContain("cmd-review");
    // Still project-scoped, however many branches the last project had.
    expect(ids(ctx({ projectId: "", branchCount: 5 }))).not.toContain("cmd-review");
  });

  it("offers the handbook only when there are reports to bundle", () => {
    expect(ids(ctx({ hasReports: false }))).not.toContain("cmd-handbook");
    expect(ids(ctx({ hasReports: true }))).toContain("cmd-handbook");
    // Project-scoped like everything built from the store.
    expect(ids(ctx({ projectId: "", hasReports: true }))).not.toContain(
      "cmd-handbook",
    );
  });

  it("offers the digest only when reports actually trail HEAD", () => {
    expect(ids(ctx({ behind: 0 }))).not.toContain("cmd-digest");
    expect(ids(ctx({ behind: 3 }))).toContain("cmd-digest");
  });

  it("labels the toggles by what the click will DO, not by current state", () => {
    const open = buildCommands(ctx({ sidebarOpen: true })).find(
      (c) => c.id === "cmd-sidebar",
    );
    expect(open?.label).toBe("Hide sidebar");
    const shut = buildCommands(ctx({ sidebarOpen: false })).find(
      (c) => c.id === "cmd-sidebar",
    );
    expect(shut?.label).toBe("Show sidebar");
  });

  it("offers the project switcher with its shortcut, project or not", () => {
    for (const c of [ctx(), ctx({ projectId: "" })]) {
      const sw = buildCommands(c).find((x) => x.id === "cmd-switch-project");
      expect(sw?.label).toBe("Switch project…");
      expect(sw?.hint).toContain("⇧O");
    }
  });

  it("keeps command ids unique", () => {
    // Duplicate ids would collide as React keys in the palette list.
    const got = ids(ctx({ branchCount: 3, behind: 2 }));
    expect(new Set(got).size).toBe(got.length);
  });
});
