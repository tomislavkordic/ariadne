import { ChevronDown, ChevronUp, Search, X } from "lucide-react";
import type { FindInDoc } from "../useFindInDoc";

// The ⌘F bar (state and keys in useFindInDoc.ts), rendered by both document
// panes so a report and a published doc are searched the same way.
export function FindBar({ find }: { find: FindInDoc }) {
  if (!find.open) return null;
  const { hits, current, query } = find;
  return (
    <div className="find-bar" role="search">
      <Search size={13} />
      <input
        ref={find.inputRef}
        value={query}
        placeholder="Find in document"
        aria-label="Find in document"
        onChange={(e) => find.setQuery(e.currentTarget.value)}
        autoFocus
      />
      {/* Polite live region: the count is the answer to what was typed. */}
      <span className="find-count mono" aria-live="polite">
        {hits ? `${current + 1}/${hits}` : query ? "0/0" : ""}
      </span>
      {/* Titles live on the wrappers: a DISABLED button's own title never
          fires in WKWebView (the documented house gotcha), and disabled is
          exactly when these need explaining. The buttons get
          pointer-events: none so the wrapper hover works while disabled. */}
      <span className="find-nav-wrap" title="Previous (⇧⏎)">
        <button className="icon-btn" disabled={!hits} onClick={() => find.step(-1)}>
          <ChevronUp size={14} />
        </button>
      </span>
      <span className="find-nav-wrap" title="Next (⏎)">
        <button className="icon-btn" disabled={!hits} onClick={() => find.step(1)}>
          <ChevronDown size={14} />
        </button>
      </span>
      <button className="icon-btn" title="Close (Esc)" onClick={find.hide}>
        <X size={14} />
      </button>
    </div>
  );
}
