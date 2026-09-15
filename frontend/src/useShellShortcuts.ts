// The shell's global keyboard shortcuts (the app-shell half of SHORTCUTS in
// components/shortcuts.ts — ReportView's ⌘F is the other half). One document
// listener, subscribed once; the handlers it calls are read through a ref so
// the listener never goes stale without re-subscribing on every render.
import { useEffect, useRef } from "react";
import type { Dispatch, SetStateAction } from "react";
import type { Overlay } from "./overlay";
import type { SideTab } from "./components/Sidebar";
import { isModPressed, UA } from "./platform";
import { shellHas, shellHasAny } from "./shellDom";
import { ESCAPE_POPOVERS } from "./reservedMarkup";

export interface ShellShortcutDeps {
  setOverlay: Dispatch<SetStateAction<Overlay | null>>;
  toggleSidebar: () => void;
  togglePanel: () => void;
  switchSideTab: (t: SideTab) => void;
  // ⌘⇧A. The caller decides whether there is a project to ask about.
  openProjectAsk: () => void;
  // Escape with nothing overlaying the report.
  closeReport: () => void;
  // ⌘⇧O — toggle the header's project picker (⌘O alone stays free).
  openProjectPicker: () => void;
  // ⌘] / ⌘[ — step through the Reports list (reportNav.ts).
  nextReport: () => void;
  prevReport: () => void;
  // ⌘+ / ⌘- / ⌘0 — the UI scale (uiScale.ts).
  zoomIn: () => void;
  zoomOut: () => void;
  zoomReset: () => void;
}

export function useShellShortcuts(deps: ShellShortcutDeps) {
  const latest = useRef(deps);
  useEffect(() => {
    latest.current = deps;
  });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const d = latest.current;
      // An IME composition in progress owns the keyboard: its Escape cancels
      // the composition, and must not also close the report behind the field.
      if (e.isComposing) return;
      // THE platform's modifier, not either (platform.ts isModPressed): on a
      // Mac, Control chords in a text field are Cocoa editing bindings.
      if (isModPressed(e, UA)) {
        // Stand down under the expanded-diagram overlay: it lives OUTSIDE the
        // overlay union (component-local state in ReportView/PublishedView),
        // so ⌘K etc. would act on chrome behind it — opening the palette OVER
        // it stacks two aria-modal focus traps, and the modal's capture-phase
        // Escape then closes the hidden dialog under the palette instead of
        // the palette. Union overlays need no such guard: ⌘K REPLACES them by
        // writing the one slot.
        if (shellHas(".diagram-overlay")) return;
        const k = e.key.toLowerCase();
        // The toggles ignore key auto-repeat: a held ⌘B would otherwise flap
        // the sidebar open and shut. Zoom and report stepping keep repeat —
        // there holding the key is the point.
        //
        // Which chords stand down under a modal: the ones that would change
        // the DOCUMENT or pull focus out of the dialog's trap (⌘] ⌘[ ⌘⇧O
        // ⌘⇧A, below). ⌘B ⌘J ⌘1–3 and the zoom keys only move chrome behind
        // the dialog — harmless, and stopping them would make the shell feel
        // stuck — so they act regardless; ⌘K ⌘/ ⌘, REPLACE the overlay slot,
        // which is the union's own rule.
        const toggle = k === "k" || k === "/" || k === "b" || k === "j" || k === ",";
        if (toggle && e.repeat) {
          e.preventDefault();
          return;
        }
        if (k === "k") {
          e.preventDefault();
          // Toggle, and REPLACE whatever else was open: ⌘K is "show me the
          // palette", and stacking it over another modal is what the union
          // exists to prevent.
          d.setOverlay((o) => (o?.kind === "palette" ? null : { kind: "palette" }));
        } else if (k === "/") {
          e.preventDefault();
          d.setOverlay((o) =>
            o?.kind === "help" && o.tab === "shortcuts"
              ? null
              : { kind: "help", tab: "shortcuts" },
          );
        } else if (k === "b") {
          e.preventDefault();
          d.toggleSidebar();
        } else if (k === "j") {
          e.preventDefault();
          d.togglePanel();
        } else if (k === ",") {
          e.preventDefault();
          // A toggle like ⌘K and ⌘/ — the one chord that only ever opened.
          d.setOverlay((o) => (o?.kind === "settings" ? null : { kind: "settings" }));
        } else if (k === "=" || k === "+") {
          e.preventDefault();
          d.zoomIn();
        } else if (k === "-") {
          e.preventDefault();
          d.zoomOut();
        } else if (k === "0") {
          e.preventDefault();
          d.zoomReset();
        } else if (k === "1" || k === "2" || k === "3") {
          e.preventDefault();
          d.switchSideTab(
            (["modules", "reports", "repository"] as SideTab[])[+k - 1],
          );
        } else if (k === "]" || e.code === "BracketRight") {
          e.preventDefault();
          // Not behind a modal: the report would change under a dialog that
          // is about it (delete, publish, the params form).
          if (shellHas(".overlay")) return;
          d.nextReport();
        } else if (k === "[" || e.code === "BracketLeft") {
          e.preventDefault();
          if (shellHas(".overlay")) return;
          d.prevReport();
        } else if (k === "o" && e.shiftKey) {
          e.preventDefault();
          // The picker is a header popover OUTSIDE the overlay union, so ⌘K's
          // replace-the-slot rule does not cover it: opened under a modal it
          // would sit on top of the dialog with focus pulled out of the trap,
          // and one Escape would then close both. Stand down instead.
          if (shellHas(".overlay")) return;
          d.openProjectPicker();
        } else if (k === "a" && e.shiftKey) {
          // ⌘⇧A — ask the codebase (⌘A stays browser select-all). The dock is
          // outside the overlay union like the picker, and it TAKES FOCUS when
          // opened this way: under a modal that pulls against the dialog's
          // trap and opens the dock behind it. Stand down, as ⌘⇧O does.
          e.preventDefault();
          if (shellHas(".overlay")) return;
          d.openProjectAsk();
        }
        return;
      }
      if (e.key === "Escape") {
        // dialogs/menus/find own their Escape; only close the report
        // when nothing overlays it
        if (shellHasAny("overlay", "find-bar", ...ESCAPE_POPOVERS)) return;
        d.closeReport();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
}
