import type { ReactNode } from "react";
import { ChevronDown, ChevronRight, MoreVertical, Play } from "lucide-react";
import type { ModuleSpec } from "../types";
import { menuKeyNav } from "../menuKeyNav";
import { pickMenuItem } from "../pickMenuItem";

// The collapsible section header both sidebar lists share — a category on
// the Modules tab, a group section on the Reports tab: the toggle (chevron,
// title, and the item count while collapsed) plus whatever the caller puts
// beside it (the Modules tab's category menu). One markup, so the two tabs
// read alike and a11y attributes cannot drift between them.
export function CatHeader({
  title,
  collapsed,
  count,
  countLive = false,
  onToggle,
  className,
  children,
}: {
  title: string;
  collapsed: boolean;
  count: number; // shown only while collapsed
  countLive?: boolean; // a run is in flight inside the collapsed section
  onToggle: () => void;
  className?: string; // extra classes on the .cat-header
  children?: ReactNode;
}) {
  return (
    <div className={className ? `cat-header ${className}` : "cat-header"}>
      <button
        className="side-title cat-toggle"
        title={collapsed ? "Expand" : "Collapse"}
        aria-expanded={!collapsed}
        onClick={onToggle}
      >
        {collapsed ? <ChevronRight size={11} /> : <ChevronDown size={11} />}
        {title}
        {collapsed && (
          <span className={countLive ? "cat-count live" : "cat-count"}>{count}</span>
        )}
      </button>
      {children}
    </div>
  );
}

// One category of the Modules tab: the header with its "Generate all N"
// menu, then the rows (ModuleCard elements, passed as children) while
// expanded. `canRun` is false for the synthetic "Hidden" section, which
// offers no bulk run. Sidebar keeps the collapse and menu state and decides
// `collapsed` (an active filter overrides collapse so matches stay visible).
export function CategorySection({
  title,
  collapsed,
  mods,
  pending,
  canRun,
  menuOpen,
  onMenu,
  onToggle,
  onRunCategory,
  children,
}: {
  title: string;
  collapsed: boolean;
  mods: ModuleSpec[];
  pending: Record<string, string>; // module id → run id while a run is in flight
  canRun: boolean;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  onToggle: () => void;
  onRunCategory: (category: string) => void;
  children: ReactNode;
}) {
  const running = mods.filter((m) => pending[m.id]).length;
  // ANY params disqualify, not just required ones — this mirrors
  // runCategory's own target filter (and run()'s opens-the-form gate): a
  // module with only optional params still opens the inputs form, so
  // counting it here would make the menu promise "Generate all 7" for a
  // batch the confirm honestly names 5.
  const runnable = canRun
    ? mods.filter((m) => m.enabled && !pending[m.id] && !(m.params ?? []).length).length
    : 0;
  return (
    <section className="side-section">
      <CatHeader
        title={title}
        collapsed={collapsed}
        count={mods.length}
        countLive={running > 0}
        onToggle={onToggle}
      >
        {/* always present so the count column lines up across every
            category, even ones with no run-all menu */}
        <div className="cat-menu-wrap">
          {runnable > 0 && (
            <>
              <button
                className={`cat-menu-btn ${menuOpen ? "open" : ""}`}
                title="Category actions"
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                onClick={() => onMenu(!menuOpen)}
              >
                <MoreVertical size={12} />
              </button>
              {menuOpen && (
                <div className="mod-menu" role="menu" onKeyDown={menuKeyNav}>
                  <button
                    className="mod-menu-item"
                    role="menuitem"
                    autoFocus
                    onClick={(e) =>
                      pickMenuItem(e, ".cat-menu-btn", () => onMenu(false), () => onRunCategory(title))
                    }
                  >
                    <Play size={12} />
                    Generate all {runnable}
                  </button>
                </div>
              )}
            </>
          )}
        </div>
      </CatHeader>
      {!collapsed && children}
    </section>
  );
}
