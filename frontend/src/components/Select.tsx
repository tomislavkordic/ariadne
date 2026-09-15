import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { uiZoom } from "../uiScale";
import { ChevronDown } from "lucide-react";
import { popPlacement, type PopPlacement } from "../selectPlacement";
import { useMenuFocusReturn } from "../menuFocusReturn";

export interface SelectOption {
  value: string;
  label?: string; // display text; value when omitted
}

// The app's dropdown control, replacing native <select> everywhere. Native
// selects are the one control the page cannot actually style: WebKitGTK
// paints the GTK widget face over the CSS, macOS positions the popup OVER the
// control, and a gradient-drawn replacement arrow never quite aligns. This is
// the same custom-popover pattern the project picker, run history, and TOC
// already use — trigger button + positioned listbox, tokens end to end, and a
// real icon for the chevron.
//
// Keyboard follows the ARIA select-only combobox pattern with real focus
// (matching the app's other menus): Enter/Space/ArrowDown/ArrowUp open and
// focus the selected option; arrows move with wrap; Home/End jump; typing a
// character jumps to the next option starting with it; Enter/Space select;
// Tab closes and moves on; Escape closes and returns focus to the trigger
// without reaching the shell's Escape handling. Every close path must leave
// focus somewhere real: the focused option unmounts with the popover, and
// focus falling to <body> would escape the dialogs' focus traps (useFocusTrap
// listens on the dialog element, so keydowns targeting body never reach it).
export function Select({
  value,
  options,
  onChange,
  disabled = false,
  autoFocus = false,
  title,
  className,
  ariaLabelledBy,
  ariaLabel,
}: {
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  disabled?: boolean;
  autoFocus?: boolean;
  title?: string;
  className?: string;
  // id of the visible label naming this picker (the combobox has no <label>
  // of its own, so without this it announces unnamed).
  ariaLabelledBy?: string;
  // The name when there is no visible label to point at (the sidebar's sort,
  // group and branch pickers). One of the two must be given.
  ariaLabel?: string;
}) {
  const [open, setOpen] = useState(false);
  // A combobox with neither is announced by its VALUE alone ("Newest first,
  // combobox"), and nothing but this check catches a call site that omits
  // both. Dev-only, so the packaged app pays nothing; once per mount, not per
  // render — a sidebar picker re-renders every second while a run is in flight.
  useEffect(() => {
    if (import.meta.env.DEV && !ariaLabelledBy && !ariaLabel) {
      console.warn("clew: Select rendered without ariaLabelledBy or ariaLabel — it is unnamed for assistive tech");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // Popover direction + height clamp, decided by the pure popPlacement
  // (selectPlacement.ts) — null while closed, so the CSS defaults govern the
  // first paint.
  const [place, setPlace] = useState<PopPlacement | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popRef = useRef<HTMLDivElement>(null);
  const listId = useId();

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (!wrapRef.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, [open]);

  // Measure before paint: place the popover (below or flipped above, height
  // clamped to the room actually there). Runs before the focus effect below,
  // so focusing an option never scrolls an ancestor toward a position about
  // to change. Re-measures when the option count changes while open (live
  // lists — the sidebar's branches refresh on every head poll), on window
  // resize, and when any ancestor scrolls (capture-phase document listener:
  // a picker inside a scrolling dialog panel moves with the panel, and a
  // clamp measured at open would otherwise clip it against the panel's new
  // edge); scrollHeight rather than offsetHeight, because a previous clamp
  // caps offsetHeight and would freeze a growing list at its old height.
  useLayoutEffect(() => {
    if (!open || !options.length) {
      setPlace(null);
      return;
    }
    const measure = () => {
      const t = triggerRef.current?.getBoundingClientRect();
      const p = popRef.current;
      if (!t || !p) return;
      // Rects and the window height come back in zoomed coordinates; the
      // popover's own lengths are layout px — divide (uiScale.ts).
      const z = uiZoom();
      const need = Math.min(p.scrollHeight + 2, (window.innerHeight / z) * 0.4);
      // The popover is clipped by the nearest scrolling ancestor (a dialog
      // panel, a long form), so its edges bound the room — not the window's.
      const clip = scrollParent(wrapRef.current);
      const bounds = clip
        ? { top: clip.getBoundingClientRect().top / z, bottom: clip.getBoundingClientRect().bottom / z }
        : undefined;
      setPlace(popPlacement(t.top / z, t.bottom / z, need, window.innerHeight / z, bounds));
    };
    measure();
    window.addEventListener("resize", measure);
    document.addEventListener("scroll", measure, true);
    return () => {
      window.removeEventListener("resize", measure);
      document.removeEventListener("scroll", measure, true);
    };
  }, [open, options.length]);

  // Focus lands on the selected option when the list opens, so arrows start
  // from the current value rather than the top. Depends on [open] ONLY and
  // reads the selection from the DOM: call sites build `options` inline, so
  // depending on it would re-fire on every parent re-render — and the sidebar
  // re-renders once a second while a run is in flight, which would snap focus
  // back to the current value mid-arrowing.
  useEffect(() => {
    if (!open) return;
    const pop = popRef.current;
    const sel = pop?.querySelector<HTMLButtonElement>('[aria-selected="true"]');
    (sel ?? pop?.querySelector<HTMLButtonElement>('[role="option"]'))?.focus();
  }, [open]);

  // While open, the focused option can unmount beneath the user — the option
  // lists are live (the sidebar's branches are replaced on every head poll),
  // and a focused element that leaves the DOM drops focus to <body>, where
  // keydowns bypass the React root entirely: Escape and the arrows go dead
  // while the list stays painted, and a host dialog's own document-level
  // Escape would close the whole dialog under it. Deliberately dependency-free
  // — an options change IS a render — and a no-op whenever focus is anywhere
  // real.
  useEffect(() => {
    if (!open || document.activeElement !== document.body) return;
    const pop = popRef.current;
    (
      pop?.querySelector<HTMLButtonElement>('[aria-selected="true"]') ??
      pop?.querySelector<HTMLButtonElement>('[role="option"]') ??
      triggerRef.current
    )?.focus();
  });

  // Backstop for the close paths that don't refocus explicitly (outside
  // mousedown): the focused option just unmounted, so focus fell to <body> —
  // put it back on the trigger, or a dialog's focus trap is broken. Shared
  // with the report header's menus (menuFocusReturn.ts explains the deferral).
  useMenuFocusReturn(open, triggerRef);

  const current = options.find((o) => o.value === value);
  const pick = (v: string) => {
    setOpen(false);
    triggerRef.current?.focus();
    if (v !== value) onChange(v);
  };
  const close = () => {
    setOpen(false);
    triggerRef.current?.focus();
  };

  // The list's name is the trigger's: what the picker selects, not its value.
  const listName = ariaLabelledBy ? { "aria-labelledby": ariaLabelledBy } : { "aria-label": ariaLabel };

  const onListKey = (e: React.KeyboardEvent<HTMLElement>) => {
    const items = Array.from(
      popRef.current?.querySelectorAll<HTMLButtonElement>('[role="option"]') ?? [],
    );
    const idx = items.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const next = e.key === "ArrowDown" ? idx + 1 : idx - 1;
      items[((next % items.length) + items.length) % items.length]?.focus();
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      items[e.key === "Home" ? 0 : items.length - 1]?.focus();
    } else if (e.key === "Tab") {
      // Close and hand focus back to the trigger BEFORE the default tab step
      // runs (React flushes discrete-event state synchronously), so Tab moves
      // to whatever follows the select instead of walking N options — which
      // are tabindex=-1 and would otherwise leave the list dangling open.
      close();
    } else if (
      e.key.length === 1 &&
      e.key !== " " &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey
    ) {
      // First-letter type-ahead (the native-select affordance long branch
      // lists actually used): next option after the focused one whose label
      // starts with the typed character, wrapping.
      const ch = e.key.toLowerCase();
      for (let step = 1; step <= items.length; step++) {
        const i = (idx + step) % items.length;
        if (items[i]?.textContent?.toLowerCase().startsWith(ch)) {
          items[i].focus();
          break;
        }
      }
    }
  };

  return (
    <div
      className="select-wrap"
      ref={wrapRef}
      // Some call sites render inside a <label>: a click on the popover's
      // padding would otherwise forward activation to the trigger (the first
      // labelable control) and toggle the list closed mid-scroll.
      onClick={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        // Escape is owned here, at the wrap, so it works with focus on the
        // trigger (Shift+Tab back, empty options) as well as in the list.
        // Without the stop it would bubble to the shell's close-report
        // handler (or a dialog's own Escape) underneath.
        if (e.key === "Escape" && open) {
          e.preventDefault();
          e.stopPropagation();
          close();
        }
      }}
    >
      <button
        type="button"
        ref={triggerRef}
        className={`select-trigger${className ? ` ${className}` : ""}`}
        role="combobox"
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-controls={open ? listId : undefined}
        aria-labelledby={ariaLabelledBy}
        aria-label={ariaLabelledBy ? undefined : ariaLabel}
        disabled={disabled}
        autoFocus={autoFocus}
        title={title}
        onClick={() => (open ? close() : setOpen(true))}
        onKeyDown={(e) => {
          if ((e.key === "ArrowDown" || e.key === "ArrowUp") && !open) {
            e.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span className="select-value">{current?.label ?? current?.value ?? value}</span>
        <ChevronDown size={13} className="select-chevron" aria-hidden />
      </button>
      {open && (
        <div
          className={`select-pop${place?.up ? " up" : ""}`}
          role="listbox"
          id={listId}
          ref={popRef}
          {...listName}
          style={place ? { maxHeight: place.maxHeight } : undefined}
          onKeyDown={onListKey}
        >
          {options.length === 0 && (
            <div className="select-empty muted small-text" role="presentation">
              No options
            </div>
          )}
          {options.map((o) => (
            <button
              type="button"
              key={o.value}
              role="option"
              aria-selected={o.value === value}
              className="select-opt"
              tabIndex={-1}
              // Long labels (remote branch names) ellipsize; the title has the tail.
              title={o.label ?? o.value}
              // Hover moves focus, so one row is highlighted and Enter picks the
              // row under the pointer — the palette and file picker do the same.
              onMouseMove={(e) => {
                if (document.activeElement !== e.currentTarget) e.currentTarget.focus({ preventScroll: true });
              }}
              onClick={() => pick(o.value)}
            >
              {o.label ?? o.value}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

// The nearest ancestor that clips its overflow — the box a popover positioned
// inside it cannot escape. null when only the viewport bounds it.
function scrollParent(el: HTMLElement | null): HTMLElement | null {
  for (let n = el?.parentElement ?? null; n && n !== document.body; n = n.parentElement) {
    const o = getComputedStyle(n).overflowY;
    if (o === "auto" || o === "scroll" || o === "hidden") return n;
  }
  return null;
}

