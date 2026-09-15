import { type ReactNode } from "react";
import { tabKeyNav } from "../tabKeyNav";
import {
  FileText,
  GitBranch,
  Play,
  Sparkles,
  X,
  type LucideIcon,
} from "lucide-react";
import { useModal } from "../useModal";
import { SHORTCUT_GROUPS, SHORTCUTS } from "./shortcuts";
import { MOD } from "../platform";

export type HelpTab = "guide" | "shortcuts";

// The lean four-step "how to use the app" guide (the Guide tab). Titles +
// icons carry the scan; each body is AT MOST two short sentences. A feature
// that wants a mention here goes to the ⌘K footer instead.
//
// Deliberately NOT a feature list — it stays four steps, so anything added here
// has to earn its place against what it pushes out. Three things it must keep
// saying, because nothing else in the app says them before the fact: runs cost
// money and there are ceilings (the two spend caps in step 4), a run may PARK
// and wait for a click (step 1 — the first park otherwise reads as a hang), and
// a report is stamped with a COMMIT while the agent read the working tree (see
// the dirty-tree disclosure on the report header — "the commit they saw" would
// overstate it here). The dry run rides in step 1 because it is the free
// counterpart of "every run is paid". Power-user paths (baseline pinning,
// sorting, pins) live where they are used, not here.
const STEPS: { Icon: LucideIcon; title: string; body: ReactNode }[] = [
  {
    Icon: Play,
    title: "Add & generate",
    body: (
      <>
        <strong>Add repository</strong> up top, then run modules from the{" "}
        <strong>Modules</strong> tab. Every run is read-only, <strong>paid</strong>,
        and stamped with the commit it ran at — nothing runs until you ask. A
        card&rsquo;s menu offers a free <strong>Dry run</strong>, <strong>Edit
        module</strong> and <strong>Generate with…</strong> another agent; a long
        run may park and wait for you to <strong>Resume</strong> it.
      </>
    ),
  },
  {
    Icon: FileText,
    title: "Read & manage",
    body: (
      <>
        Reports collect in the <strong>Reports</strong> tab, with clickable,
        verified <code>file:line</code> citations. Export them, mark them{" "}
        <strong>reviewed</strong>, or publish them into the repo for your team.
      </>
    ),
  },
  {
    Icon: Sparkles,
    title: "Ask & stay current",
    body: (
      <>
        <strong>✨ Ask the codebase</strong> (<kbd>{MOD}⇧A</kbd>) answers
        questions from your reports and the live repo. The banner counts how far
        reports trail HEAD; <strong>What changed?</strong> digests the gap.
      </>
    ),
  },
  {
    Icon: GitBranch,
    title: "Explore & control",
    body: (
      <>
        The project home shows what's generated, what's stale, and what it used;{" "}
        <strong>Usage &amp; spend</strong> (in <kbd>{MOD}K</kbd>) shows
        everything spent. <strong>Settings → Runs</strong> and <strong>Spend</strong> set the
        limits and the two spend caps.
      </>
    ),
  },
];

// Help modal: a Guide tab (how the app works) and a Shortcuts tab (the
// keyboard-shortcut reference). ⌘/ opens it straight on Shortcuts; the header
// Help button opens it on the Guide.
//
// The tab is CONTROLLED — it lives in the overlay value (overlay.ts), not in
// local state. The shell's ⌘/ handler toggles by comparing the overlay's tab,
// and the overlay does not remount this component when only the tab changes;
// local state would let the visible tab and the compared tab diverge, making
// ⌘/ read as dead on the first press and as "close" on the second.
export function HelpDialog({
  tab,
  onTab,
  onClose,
}: {
  tab: HelpTab;
  onTab: (t: HelpTab) => void;
  onClose: () => void;
}) {
  const { ref, backdrop } = useModal({ onClose });
  return (
    <div className="overlay" {...backdrop}>
      <div
        className="dialog help-dialog"
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Help"
        onClick={(e) => e.stopPropagation()}
      >
        <button
          className="icon-btn dialog-close"
          title="Close"
          aria-label="Close help"
          onClick={onClose}
        >
          <X size={16} />
        </button>
        <div className="help-tabs" role="tablist" aria-label="Help sections" onKeyDown={tabKeyNav}>
          <button
            id="help-tab-guide"
            role="tab"
            aria-selected={tab === "guide"}
            aria-controls="help-panel"
            className={`help-tab ${tab === "guide" ? "active" : ""}`}
            onClick={() => onTab("guide")}
          >
            Guide
          </button>
          <button
            id="help-tab-shortcuts"
            role="tab"
            aria-selected={tab === "shortcuts"}
            aria-controls="help-panel"
            className={`help-tab ${tab === "shortcuts" ? "active" : ""}`}
            onClick={() => onTab("shortcuts")}
          >
            Shortcuts
          </button>
        </div>

        <div
          id="help-panel"
          className="help-panel"
          role="tabpanel"
          aria-labelledby={`help-tab-${tab}`}
        >
        {tab === "guide" ? (
          <>
            <div className="help-steps">
              {STEPS.map((s) => (
                <div className="help-step" key={s.title}>
                  <div className="help-step-icon">
                    <s.Icon size={16} />
                  </div>
                  <div className="help-step-text">
                    <h3 className="dialog-heading">{s.title}</h3>
                    <p>{s.body}</p>
                  </div>
                </div>
              ))}
            </div>
            <p className="help-foot muted small-text">
              <kbd>{MOD}K</kbd> opens the command palette — every other action
              lives there, among them <em>Run history…</em> (every run that
              ended, failures included) and, for modules of your own,{" "}
              <em>New custom module…</em>, <em>Validate custom modules…</em> and{" "}
              <em>Reload modules</em>.
            </p>
          </>
        ) : (
          <>
            {/* Grouped for scanning (Navigate / Read / App); the roster's own
                order within a group is kept. */}
            {SHORTCUT_GROUPS.map((g) => (
              <section className="shortcut-group" key={g}>
                <h3 className="dialog-heading">{g}</h3>
                <div className="shortcut-list">
                  {SHORTCUTS.filter((s) => s.group === g).map((s) => (
                    <div className="shortcut-row" key={s.label}>
                      <span>{s.label}</span>
                      <span className="shortcut-keys">
                        {s.keys.map((k) => (
                          <kbd key={k}>{k}</kbd>
                        ))}
                      </span>
                    </div>
                  ))}
                </div>
              </section>
            ))}
            {/* ⌘/ lands here directly, so this tab must say where everything
                else is — its reader never sees the Guide's footer. */}
            <p className="help-foot muted small-text">
              Everything else is a <kbd>{MOD}K</kbd> command.
            </p>
          </>
        )}
        </div>
      </div>
    </div>
  );
}
