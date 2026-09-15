// Scroll memory for the one persistent scroller (.content-body): each open
// document remembers its offset for the session, so switching between two long
// reports lands where you left each of them instead of at the top.
//
// The rules, in order of what they protect:
//  - A document opened for the FIRST time this session starts at the top (the
//    old reset), and the reset happens at the identity switch, while the pane
//    still shows its loading state.
//  - A remembered offset is restored once, when the document's own body is
//    `ready` — a report's body arrives async, so restoring at the switch would
//    scroll the previous document. Published docs are ready at once.
//  - A find seed (a mention or search hit) wins: its scroll runs after the
//    body renders, and restoring on top of it would move the reader off the
//    thing they clicked. The restore is skipped, not deferred — `suppress`
//    flipping back to false later must not then scroll away from the hit.
//  - Positions are recorded only while `ready`, so the programmatic reset and
//    the loading state never overwrite a remembered offset with 0.
//  - A restore that was CLAMPED — the remembered offset lies beyond the body's
//    height at restore time, because content still renders after `ready`
//    (mermaid.run swaps fences for SVG asynchronously, images load) — is
//    re-applied once when the body next grows, unless the reader has scrolled
//    meanwhile. Bounded: the observer is dropped after the first re-apply, a
//    user scroll, a key change, or a short timeout.
//
// Testing note: scroll EVENTS are dispatched by the rendering steps, so a
// document with `document.hidden` true records nothing — a programmatic
// scrollTop in a hidden pane restores nothing later. No user scrolls a hidden
// window, so this is not a defect, only a trap for whoever tests it there.
//
// Session-only on purpose (a ref, not a pref): a document's length changes
// with regeneration, and an offset from a previous launch would land on an
// unrelated paragraph while looking deliberate.
import { useCallback, useEffect, useRef } from "react";
import type { RefObject } from "react";

// How long a clamped restore waits for the body to grow. Diagrams render
// within a frame or two; this is a ceiling, not an expectation.
export const RESTORE_GROWTH_WINDOW_MS = 3000;

export function useScrollMemory(
  ref: RefObject<HTMLElement | null>,
  // Identity of the open document ("" for the project home, which needs none).
  key: string,
  // Whether the document behind `key` has rendered its body.
  ready: boolean,
  // True while a find seed is pending for this document.
  suppress: boolean,
) {
  const positions = useRef(new Map<string, number>());
  const restoredFor = useRef("");

  // The identity switch: reset to the top, and forget that anything was
  // restored for the previous key.
  useEffect(() => {
    restoredFor.current = "";
    ref.current?.scrollTo(0, 0);
  }, [ref, key]);

  // Restore once per (key, ready). Synchronous in the effect, not deferred to
  // an animation frame: effects run after the DOM is updated, so the body
  // already has its layout, and a frame callback never fires while the window
  // is hidden — a document reopened in a backgrounded window would then jump
  // only when the window came back.
  useEffect(() => {
    if (!ready || !key || restoredFor.current === key) return;
    restoredFor.current = key;
    if (suppress) return;
    const saved = positions.current.get(key);
    const el = ref.current;
    if (!saved || !el) return;
    el.scrollTo(0, saved);
    // Clamped? Then the body is still growing (see the header). Watch its
    // content for the first growth that makes the offset reachable and apply
    // it once — but never over a scroll the reader made in the meantime.
    const landed = el.scrollTop;
    if (landed >= saved - 1 || typeof ResizeObserver === "undefined") return;
    const kids = Array.from(el.children);
    if (!kids.length) return;
    let done = false;
    const stop = () => {
      if (done) return;
      done = true;
      ro.disconnect();
      clearTimeout(timer);
    };
    const ro = new ResizeObserver(() => {
      if (done) return;
      if (Math.abs(el.scrollTop - landed) > 1) return stop(); // the reader moved
      if (el.scrollHeight - el.clientHeight >= saved) {
        el.scrollTo(0, saved);
        stop();
      }
    });
    for (const k of kids) ro.observe(k);
    const timer = window.setTimeout(stop, RESTORE_GROWTH_WINDOW_MS);
    return stop;
  }, [ref, key, ready, suppress]);

  // The scroller's onScroll: record where this document is.
  return useCallback(() => {
    if (!key || !ready) return;
    positions.current.set(key, ref.current?.scrollTop ?? 0);
  }, [ref, key, ready]);
}
