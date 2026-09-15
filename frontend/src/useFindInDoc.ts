// ⌘F "find in the open document", shared by the report pane and the published
// pane — one implementation for both, so the shortcut the Help dialog lists
// works on a teammate's committed doc (often the longest document in the app)
// exactly as on a report. One hook holds the state, the document-level keys and
// the highlights; FindBar.tsx renders it.
import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { scrollBehavior } from "./scrollBehavior";
import { isModPressed, UA } from "./platform";
import { shellHas, shellHasAny } from "./shellDom";
import { ESCAPE_POPOVERS } from "./reservedMarkup";

export interface FindInDoc {
  open: boolean;
  show: () => void;
  hide: () => void;
  toggle: () => void;
  query: string;
  setQuery: (q: string) => void;
  hits: number;
  current: number; // 0-based index of the active match, -1 when none
  step: (dir: 1 | -1) => void;
  inputRef: RefObject<HTMLInputElement | null>;
}

export function useFindInDoc(
  bodyRef: RefObject<HTMLElement | null>,
  // The rendered content and the theme key: a change to either re-renders the
  // body, so the match ranges (which point into its text nodes) are rebuilt.
  content: string,
  modeKey: string,
  opts: {
    // A content-search hit from the ⌘K palette: opens the bar pre-filled.
    seed?: string;
    onSeedUsed?: () => void;
  } = {},
): FindInDoc {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [hits, setHits] = useState(0);
  const [current, setCurrent] = useState(-1);
  // Bumped (debounced) when the body's DOM changes under a rendered document —
  // mermaid.run swapping fenced source for SVG, a citation decoration — so the
  // ranges, which point into text nodes, are rebuilt instead of collapsing
  // onto the parent of a removed node.
  const [domVersion, setDomVersion] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const rangesRef = useRef<Range[]>([]);
  // Mirrors `current` for the rebuild effect, which must keep the reader's
  // place across a DOM rebuild but start over on a new query.
  const currentRef = useRef(-1);
  const lastQueryRef = useRef("");
  // The ⌘F highlights are registered ONCE and mutated in place (clear/add).
  // WKWebView keeps painting an old Highlight's ranges if you delete + re-set
  // under the same name, so each keystroke's matches would pile on top of the
  // last ("t","te","tes","test" all lit); clearing the same registered object
  // repaints correctly.
  const hlRef = useRef<{
    find: { add(r: Range): void; clear(): void };
    current: { add(r: Range): void; clear(): void };
  } | null>(null);

  const show = () => {
    setOpen(true);
    setTimeout(() => inputRef.current?.select(), 0);
  };
  // useCallback because the key effect below lists it: it reads bodyRef, so
  // the lint does not treat it as a setter-only (stable) function.
  const hide = useCallback(() => {
    setOpen(false);
    setQuery("");
    // The input is about to unmount; without this focus falls to <body> and
    // the arrow keys stop scrolling the document until the reader clicks.
    // The scroller is focusable (tabIndex -1) for exactly this hand-back.
    const pane = bodyRef.current?.closest<HTMLElement>(".content-body");
    pane?.focus({ preventScroll: true });
  }, [bodyRef]);
  const toggle = () => (open ? hide() : show());
  const step = (dir: 1 | -1) =>
    setCurrent((c) => {
      const n = rangesRef.current.length;
      return n ? (c + dir + n) % n : -1;
    });

  // ⌘F + Escape + Enter navigation, scoped to the open document.
  //
  // The Enter branch is deliberately narrowed to the find input (or focus on
  // nothing in particular). This is a DOCUMENT-level listener, so left
  // unscoped it preventDefault()s every Enter while the bar is open with a
  // match — swallowing the newline in the reviewer-note textarea, and turning
  // Shift+Enter in the Q&A composer into a backwards step of the find cursor.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // An IME composition owns the keyboard: its Escape cancels the
      // composition and its Enter commits it, neither is ours.
      if (e.isComposing) return;
      // THE platform's modifier (platform.ts isModPressed): on a Mac, Ctrl+F in
      // a text field is Cocoa's "forward one character", not a search.
      if (isModPressed(e, UA) && e.key.toLowerCase() === "f") {
        // Stand down under ANY modal overlay (the diagram modal included):
        // opening the bar BEHIND it and .select()ing focus out of its trap
        // breaks the confinement aria-modal promises.
        if (shellHas(".overlay")) return;
        e.preventDefault();
        show();
      } else if (e.key === "Escape" && open) {
        // Stand down under a modal overlay (the code viewer opens from a
        // citation click with the bar still up — Escape there closes the
        // OVERLAY, not the find state the user was navigating with) and under
        // an open popover, which closes itself on this same key.
        // The popover list is the shell handler's own (reservedMarkup.ts), so
        // the two cannot disagree about which popover owns the key.
        if (shellHas(".overlay") || shellHasAny(...ESCAPE_POPOVERS)) return;
        hide();
      } else if (
        open &&
        e.key === "Enter" &&
        !shellHas(".overlay") &&
        rangesRef.current.length &&
        (e.target === inputRef.current ||
          e.target === document.body ||
          e.target === document.documentElement ||
          // .content-body is focusable (the bar hands focus back to it), so a
          // click in the document puts Enter there — still "nowhere in
          // particular", not a field.
          e.target === bodyRef.current?.closest(".content-body"))
      ) {
        e.preventDefault();
        step(e.shiftKey ? -1 : 1);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, hide, bodyRef]);

  // A palette hit: open pre-filled so the match highlights as the body renders.
  // The callback rides in a ref so the effect keys on the seed alone — the
  // shell passes an inline arrow whose identity changes every render.
  const { seed, onSeedUsed } = opts;
  const seedUsedRef = useRef(onSeedUsed);
  seedUsedRef.current = onSeedUsed;
  useEffect(() => {
    if (!seed) return;
    setOpen(true);
    setQuery(seed);
    setTimeout(() => inputRef.current?.select(), 0);
    seedUsedRef.current?.();
  }, [seed]);

  // Lazily create the two highlights and register them under stable names,
  // once. Returns null if the CSS Custom Highlight API isn't available.
  const highlights = () => {
    const H = (CSS as unknown as { highlights?: { set(k: string, v: unknown): void } }).highlights;
    const Ctor = (window as unknown as { Highlight?: new () => { add(r: Range): void; clear(): void } }).Highlight;
    if (!H || !Ctor) return null;
    if (!hlRef.current) {
      const find = new Ctor();
      const cur = new Ctor();
      H.set("find", find);
      H.set("find-current", cur);
      hlRef.current = { find, current: cur };
    }
    return hlRef.current;
  };

  // Build match ranges + the all-hits highlight. The RANGES do not depend on
  // the highlight API: without it (an older WebKitGTK) the count and
  // Enter-to-scroll still work and only the paint is missing — a single guard
  // on the API would leave the bar reading "0/0" over a document full of
  // matches.
  useEffect(() => {
    const root = bodyRef.current;
    if (!root) return;
    const q = query.trim();
    const ranges = q ? findRanges(root, q) : [];
    rangesRef.current = ranges;
    setHits(ranges.length);
    // A NEW query starts at the first match; a rebuild for any other reason
    // (the body re-rendered or mutated under the same query) keeps the
    // reader's place, clamped — resetting to 0 there would scroll them away
    // from match 5 because a diagram finished rendering.
    const queryChanged = q !== lastQueryRef.current;
    lastQueryRef.current = q;
    const idx = !ranges.length
      ? -1
      : queryChanged
        ? 0
        : Math.min(Math.max(currentRef.current, 0), ranges.length - 1);
    setCurrent(idx);
    const hl = highlights();
    if (!hl) return;
    hl.find.clear();
    for (const r of ranges) hl.find.add(r.cloneRange());
    hl.current.clear();
    // The [current] effect below fires only when `current` CHANGES — on a
    // second keystroke it is already 0, so without this the count reads
    // "1/N" while no match carries the current color and the first Enter
    // skips to match 2. Added here WITHOUT the scroll: jumping the pane on
    // every keystroke is the wrong behavior (the seed flow still scrolls, via
    // the -1 → 0 transition).
    if (idx >= 0) hl.current.add(ranges[idx].cloneRange());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, content, modeKey, open, domVersion]);

  // Watch the body for DOM changes while the bar is up: the ranges point into
  // text nodes, and a node replaced after render (mermaid.run, a decoration)
  // leaves them collapsed on its parent — the highlight and Enter would then
  // land on the wrong place until the next keystroke. Debounced; the paint
  // itself (CSS Custom Highlights) mutates no DOM, so this cannot loop.
  useEffect(() => {
    const root = bodyRef.current;
    if (!open || !root || typeof MutationObserver === "undefined") return;
    let timer: number | undefined;
    const mo = new MutationObserver(() => {
      clearTimeout(timer);
      timer = window.setTimeout(() => setDomVersion((v) => v + 1), 100);
    });
    mo.observe(root, { childList: true, subtree: true, characterData: true });
    return () => {
      mo.disconnect();
      clearTimeout(timer);
    };
    // Re-observe when the body remounts (the panes key it on content + mode).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, content, modeKey]);

  // Active-match highlight + scroll. The scroll happens with or without the
  // highlight API; the paint only with it.
  useEffect(() => {
    currentRef.current = current;
    const r = rangesRef.current[current];
    if (!r) return;
    const hl = hlRef.current;
    if (hl) {
      hl.current.clear();
      hl.current.add(r.cloneRange());
    }
    (r.startContainer.parentElement as HTMLElement | null)?.scrollIntoView({
      block: "center",
      behavior: scrollBehavior(),
    });
  }, [current]);

  // Drop the highlights from the registry when the document pane goes away.
  useEffect(() => {
    return () => {
      const H = (CSS as unknown as { highlights?: { delete(k: string): void } }).highlights;
      H?.delete("find");
      H?.delete("find-current");
      hlRef.current = null;
    };
  }, []);

  return { open, show, hide, toggle, query, setQuery, hits, current, step, inputRef };
}

// Build ranges for every case-insensitive occurrence of query within a
// root's text nodes — used for the ⌘F highlight via the CSS Custom
// Highlight API (no DOM mutation, so it can't fight React).
//
// Matching is a case-insensitive REGEX over the ORIGINAL text, never an
// indexOf over a toLowerCase() copy: lowering can change a string's length
// ("İ" lowers to "i" + a combining dot), so offsets computed on the copy
// drift on the original for everything after such a character — and a
// drifted end past the node's length makes setEnd throw mid-effect, which
// with no error boundary unmounts the app. The `i` flag's folding never
// moves offsets, so match.index is exact in the string the Range points at.
export function findRanges(root: HTMLElement, query: string): Range[] {
  const re = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
  const ranges: Range[] = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    for (const m of (node.nodeValue ?? "").matchAll(re)) {
      const r = document.createRange();
      r.setStart(node, m.index!);
      r.setEnd(node, m.index! + m[0].length);
      ranges.push(r);
    }
  }
  return ranges;
}
