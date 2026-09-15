import {
  HelpCircle,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
  Settings,
  Sparkles,
} from "lucide-react";
import type { ProjectInfo } from "../types";
import { ProjectPicker } from "./ProjectPicker";
import { MOD } from "../platform";

// App header: frameless drag region carrying the project switcher, the
// sidebar toggle, the ⌘K search launcher, and the settings entry point.
export function Header({
  projects,
  projectId,
  onSelectProject,
  onAddProject,
  onRemoveProject,
  onRelocateProject,
  pickerOpenRequest,
  sidebarOpen,
  onToggleSidebar,
  onOpenPalette,
  onOpenAsk,
  onOpenHelp,
  onOpenSettings,
  onOpenAbout,
}: {
  projects: ProjectInfo[];
  projectId: string;
  onSelectProject: (id: string) => void;
  onAddProject: () => void;
  onRemoveProject: (id: string) => void;
  onRelocateProject: (id: string) => void;
  // ⌘⇧O — see ProjectPicker.openRequest.
  pickerOpenRequest?: number;
  sidebarOpen: boolean;
  onToggleSidebar: () => void;
  onOpenPalette: () => void;
  onOpenAsk?: () => void; // codebase-wide Q&A; absent when no project is selected
  onOpenHelp: () => void; // opens the Help modal (Guide tab)
  onOpenSettings: () => void;
  onOpenAbout: () => void; // the brand: Settings → About
}) {
  return (
    <header className="titlebar">
      <div className="hdr-group no-drag">
        <button
          className="icon-btn"
          title={sidebarOpen ? "Hide sidebar" : "Show sidebar"}
          aria-label="Sidebar"
          aria-pressed={sidebarOpen}
          onClick={onToggleSidebar}
        >
          {sidebarOpen ? (
            <PanelLeftClose size={16} />
          ) : (
            <PanelLeftOpen size={16} />
          )}
        </button>
        {/* The brand opens About — where a reader looks for the version and
            what this build calls experimental. */}
        <button className="brand" title="About Ariadne" onClick={onOpenAbout}>
          Ariadne
        </button>
      </div>

      <div className="hdr-group no-drag">
        <ProjectPicker
          projects={projects}
          projectId={projectId}
          onSelect={onSelectProject}
          onAdd={onAddProject}
          onRemove={onRemoveProject}
          onRelocate={onRelocateProject}
          openRequest={pickerOpenRequest}
        />
      </div>

      <div className="hdr-spacer" />

      <div className="hdr-group no-drag">
        <button
          className="hdr-search"
          title="Search reports & commands"
          aria-label="Open command palette"
          onClick={onOpenPalette}
        >
          <Search size={14} />
          <span>Search…</span>
          <kbd>{MOD}K</kbd>
        </button>
        {/* Always present, disabled with the reason when no project is open —
            the bar keeps its shape and the control stays discoverable. The
            wrapper carries the tooltip: a disabled button's own title never
            fires in WKWebView (the documented house gotcha). */}
        <span
          className="hdr-ask-wrap"
          title={onOpenAsk ? undefined : "Select a project to ask about its codebase"}
        >
          <button
            className="icon-btn"
            title={onOpenAsk ? "Ask the codebase" : undefined}
            aria-label="Ask the codebase"
            disabled={!onOpenAsk}
            onClick={onOpenAsk}
          >
            <Sparkles size={16} />
          </button>
        </span>
        <button
          className="icon-btn"
          title="Help & keyboard shortcuts"
          aria-label="Help and keyboard shortcuts"
          onClick={onOpenHelp}
        >
          <HelpCircle size={16} />
        </button>
        <button
          className="icon-btn"
          title="Settings"
          aria-label="Open settings"
          onClick={onOpenSettings}
        >
          <Settings size={16} />
        </button>
      </div>
    </header>
  );
}
