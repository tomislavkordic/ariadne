import { useEffect, useRef, useState } from "react";
import { Search } from "lucide-react";
import { useModal } from "../useModal";
import type { ReportMeta, SearchHit, SearchResult } from "../types";
import { buildPaletteItems, type PaletteAction } from "../paletteItems";

export interface Command {
  id: string;
  label: string;
  hint?: string; // shortcut hint, e.g. "⌘B"
  run: () => void;
}

// ⌘K launcher: jump to commands and stored reports by a case-insensitive
// substring of their labels, plus a debounced content search across every
// report body in the current project. The rows are the pure buildPaletteItems
// (paletteItems.ts); this component owns the query, the search round-trip,
// the selection and what a row does when activated.
export function CommandPalette({
  commands,
  reports,
  onOpenReport,
  onSearch,
  onOpenHit,
  onClose,
}: {
  commands: Command[];
  reports: ReportMeta[];
  onOpenReport: (id: string) => void;
  onSearch: (query: string) => Promise<SearchResult>;
  onOpenHit: (hit: SearchHit, query: string) => void;
  onClose: () => void;
}) {
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<SearchHit[]>([]);
  // The sweep's own honesty bit, carried on the RESULT so it survives an
  // empty hit list — "no more matches" and "we stopped reading" must not
  // look alike in a search box.
  const [partialScan, setPartialScan] = useState(false);
  // A failed content search must not render as "No matches." — commands and
  // report titles still filter locally, but the body-search section would be
  // fabricating emptiness (the same rule FileMentionsDialog applies).
  const [searchErr, setSearchErr] = useState("");
  // A content search is pending — from the keystroke, through the debounce,
  // until the response lands. While it is, an empty list must not read "No
  // matches." — that is an answer to a question not yet asked.
  const [searching, setSearching] = useState(false);
  const [sel, setSel] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);
  // Same contract as every other modal here: Tab stays inside the palette
  // (it sits over the app, so Tab must not walk onto the obscured sidebar
  // behind it) and focus returns to whatever opened it on close. The input's
  // autoFocus still lands first — it is the first focusable child — this adds
  // the containment and the restore that aria-modal="true" below promises.
  // escape: false — the palette answers Escape in its own onKeyDown below,
  // together with the arrow keys, so the hook's document listener stays off.
  const { ref: paletteRef, backdrop } = useModal({ onClose, escape: false });
  const query = q.trim().toLowerCase();

  // Content search is the async part; commands/reports filter instantly.
  //
  // The debounce cancels a pending REQUEST, not an in-flight one: a search
  // already sent when the next keystroke lands still resolves, and since it
  // reads every report body in the project it can easily outlast a later,
  // narrower query. Without a guard the slower earlier response overwrites the
  // newer one and the palette shows results for a query the user has moved past.
  // `live` drops any response that is no longer the current one — the same
  // discipline app.tsx's projectEpoch applies to per-project loads.
  useEffect(() => {
    setSearchErr("");
    if (query.length < 2) {
      setHits([]);
      setPartialScan(false);
      setSearching(false);
      return;
    }
    let live = true;
    setSearching(true);
    const t = setTimeout(() => {
      onSearch(query)
        .then((r) => {
          if (!live) return;
          setHits(r.hits ?? []);
          setPartialScan(r.partial);
          setSearchErr("");
        })
        .catch((e) => {
          if (!live) return;
          setHits([]);
          setPartialScan(false);
          setSearchErr(String(e));
        })
        .finally(() => {
          if (live) setSearching(false);
        });
    }, 160);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [query, onSearch]);

  const activate = (a: PaletteAction) => {
    onClose();
    if (a.kind === "command") commands.find((c) => c.id === a.id)?.run();
    else if (a.kind === "report") onOpenReport(a.id);
    else onOpenHit(a.hit, q.trim());
  };
  const sections = buildPaletteItems({ commands, reports, hits, partialScan, query });
  const flat = sections.flatMap((s) => s.items);
  // Render-side clamp — see FilePickDialog's cSel: the one frame between a
  // list shrink and the state-clamp effect must not paint a missing row.
  const cSel = Math.max(0, Math.min(sel, flat.length - 1));

  useEffect(() => setSel(0), [query]);
  // Two-sided: ArrowDown on an EMPTY list drives sel to -1 (min(1, -1)), and a
  // one-sided clamp never recovers it when results later arrive — Enter dead,
  // activedescendant pointing at a non-existent id.
  useEffect(
    () => setSel((s) => Math.max(0, Math.min(s, flat.length - 1))),
    [flat.length],
  );
  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-i="${sel}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [sel]);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSel((s) => Math.min(s + 1, Math.max(0, flat.length - 1)));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSel((s) => Math.max(s - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (flat[cSel]) activate(flat[cSel].action);
    } else if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    }
  };

  let gi = 0;
  return (
    <div className="overlay palette-overlay" {...backdrop}>
      <div
        ref={paletteRef}
        className="palette"
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        onClick={(e) => e.stopPropagation()}
        onKeyDown={onKeyDown}
      >
        <div className="pal-search">
          <Search size={15} />
          <input
            autoFocus
            value={q}
            placeholder="Search reports, or jump to a command…"
            // The roving selection lives on the INPUT's activedescendant —
            // focus stays here while arrows move it, and an unfocused
            // element's activedescendant is ignored by assistive tech (the
            // same rule ProjectPicker's trigger follows).
            role="combobox"
            aria-expanded={flat.length > 0}
            aria-controls="pal-list"
            aria-autocomplete="list"
            aria-activedescendant={
              flat.length > 0 ? `pal-item-${cSel}` : undefined
            }
            onChange={(e) => setQ(e.currentTarget.value)}
          />
        </div>
        <div className="pal-list" id="pal-list" role="listbox" ref={listRef}>
          {sections.map((sec) => (
            <div className="pal-group" role="group" aria-label={sec.title} key={sec.title}>
              <div className="pal-group-title" aria-hidden="true">{sec.title}</div>
              {sec.items.map((it) => {
                const i = gi++;
                return (
                  <button
                    key={it.key}
                    id={`pal-item-${i}`}
                    role="option"
                    aria-selected={i === cSel}
                    data-i={i}
                    className={`pal-item ${i === cSel ? "sel" : ""}`}
                    onMouseMove={() => setSel(i)}
                    onClick={() => activate(it.action)}
                  >
                    <span className="pal-label">{it.label}</span>
                    {it.sub && <span className="pal-sub">{it.sub}</span>}
                    {it.hint && <kbd className="pal-hint">{it.hint}</kbd>}
                  </button>
                );
              })}
            </div>
          ))}
          {searchErr && (
            <div className="pal-empty error small-text" role="alert">
              Searching report contents failed: {searchErr}
            </div>
          )}
          {flat.length === 0 && !searchErr && (
            <div className="pal-empty muted small-text" aria-live="polite">
              {searching ? "Searching report contents…" : "No matches."}
            </div>
          )}
        </div>
        <div className="pal-foot muted small-text">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> navigate
          </span>
          <span>
            <kbd>↵</kbd> open
          </span>
          <span>
            <kbd>esc</kbd> close
          </span>
        </div>
      </div>
    </div>
  );
}
