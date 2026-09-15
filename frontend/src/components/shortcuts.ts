import { MOD } from "../platform";

// Keyboard-shortcut definitions — the single source of truth for what the Help
// modal LISTS (rendered in its Shortcuts tab, components/HelpDialog.tsx).
//
// The bindings themselves live in TWO handlers, so keep both in mind when
// editing this list:
//   - useShellShortcuts.ts, the shell's document keydown — everything global.
//   - useFindInDoc.ts, the ⌘F hook both document panes mount (ReportView and
//     PublishedView) — ⌘F and the Enter/Escape find navigation, scoped to the
//     open document.
// Every entry below must exist in one of the two; ⌘F is the one that is easy to
// go looking for in the wrong place.

// The Shortcuts tab renders one section per group, in this order: getting
// around the shell, working inside a report, then the app itself.
export type ShortcutGroup = "Navigate" | "Read" | "App";
export const SHORTCUT_GROUPS: ShortcutGroup[] = ["Navigate", "Read", "App"];

export const SHORTCUTS: { keys: string[]; label: string; group: ShortcutGroup }[] = [
  { group: "Navigate", keys: [MOD, "K"], label: "Command palette / search" },
  { group: "Navigate", keys: [MOD, "⇧", "O"], label: "Switch project" },
  { group: "Navigate", keys: [MOD, "1"], label: "Modules tab" },
  { group: "Navigate", keys: [MOD, "2"], label: "Reports tab" },
  { group: "Navigate", keys: [MOD, "3"], label: "Repository tab" },
  { group: "Navigate", keys: [MOD, "]"], label: "Next report" },
  { group: "Navigate", keys: [MOD, "["], label: "Previous report" },
  { group: "Navigate", keys: [MOD, "B"], label: "Toggle sidebar" },
  { group: "Navigate", keys: [MOD, "J"], label: "Toggle activity panel" },
  { group: "Read", keys: [MOD, "F"], label: "Find in the open document" },
  { group: "Read", keys: ["Enter"], label: "Next match in find (⇧ for previous)" },
  { group: "Read", keys: [MOD, "⇧", "A"], label: "Ask the codebase" },
  { group: "Read", keys: ["Esc"], label: "Close report / dialog / menu / find bar" },
  { group: "App", keys: [MOD, "+"], label: "Larger UI" },
  { group: "App", keys: [MOD, "-"], label: "Smaller UI" },
  { group: "App", keys: [MOD, "0"], label: "Reset UI scale" },
  { group: "App", keys: [MOD, ","], label: "Settings" },
  { group: "App", keys: [MOD, "/"], label: "Help & keyboard shortcuts" },
];
