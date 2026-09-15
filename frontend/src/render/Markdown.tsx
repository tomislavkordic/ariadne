import { memo, useEffect, useMemo, useRef } from "react";
import { marked } from "marked";
import mermaid from "mermaid";
import "./mermaidInit";
import { CITATION } from "./citations";
import { splitMermaid } from "./mermaidSplit";
import { stripReservedFromTree, stripReservedMarkup } from "../reservedMarkup";
import { sanitizeHtml } from "./sanitize";
import { escapeHtml } from "./escapeHtml";

// lucide's `Expand`, inlined as markup rather than used as the component the
// pan/zoom viewer renders (render/Mermaid.tsx). The button lives inside an HTML
// STRING — baked in so React re-applying dangerouslySetInnerHTML cannot wipe it,
// the same reason the citation markup is — and a string cannot host a React
// element. Duplicated deliberately, with the cost stated: if lucide restyles
// this glyph the two expand buttons drift apart visually. That is cosmetic, and
// cheaper than pulling react-dom/server into the bundle to render one icon.
// Path data is lucide-react v1.24.0's expand.mjs verbatim.
const EXPAND_ICON =
  `<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24"` +
  ` fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"` +
  ` stroke-linejoin="round" aria-hidden="true">` +
  `<path d="m15 15 6 6"/><path d="m15 9 6-6"/><path d="M21 16v5h-5"/>` +
  `<path d="M21 8V3h-5"/><path d="M3 16v5h5"/><path d="m3 21 6-6"/>` +
  `<path d="M3 8V3h5"/><path d="M9 9 3 3"/></svg>`;

// Markdown with embedded ```mermaid blocks rendered as diagrams, and
// file:line citations linkified into clickable targets.
// The split-based approach (mermaidSplit.ts, shared with the handbook export)
// avoids depending on marked's renderer API, which has changed shape across
// major versions.
// Memoized: ReportView re-renders on find navigation, menu toggles, etc.
// Without memo, React re-applies dangerouslySetInnerHTML each time, rebuilding
// the prose text nodes and collapsing the ⌘F find ranges (which are live
// Range objects into those nodes). Props are stable, so this re-renders only
// when the body or citation statuses actually change.
export const Markdown = memo(function Markdown({
  source,
  onExpandDiagram,
  onOpenCitation,
  onLog,
  citeStatus,
}: {
  source: string;
  // `caption` names the block for the modal: the nearest heading above it,
  // else its position ("Diagram 2 of 3").
  onExpandDiagram?: (src: string, caption: string) => void;
  onOpenCitation?: (file: string, line: number) => void;
  // An inline diagram that failed to render: mermaid draws its own error box
  // in the block, and this puts the cause where every other render-time
  // failure is diagnosable — the activity log.
  onLog?: (msg: string) => void;
  // Verification status per "file:line" (start line), baked into the html
  // as data-status so it survives React re-applying innerHTML. `resolved`
  // is the full path a bare/partial citation uniquely matched.
  citeStatus?: Record<string, { status: string; resolved?: string }>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const diagrams = useRef<string[]>([]);
  // The citation and expand STRUCTURE must be part of the html string (not
  // injected by an effect): React re-applies dangerouslySetInnerHTML when the
  // string changes and would wipe post-mount DOM insertions. Their STATUS
  // decoration is the opposite case — see the citeStatus effect below.
  // canExpand mirrors canCite: QaDock passes no onExpandDiagram, and a baked
  // button whose click the delegated handler silently swallows is worse than
  // no button.
  const canCite = !!onOpenCitation;
  const canExpand = !!onExpandDiagram;

  const html = useMemo(() => {
    const srcs: string[] = [];
    const out = splitMermaid(source)
      .map((seg) => {
        // Reserved vocabulary stripped from the agent's own HTML BEFORE the
        // app bakes its affordances into the same document (bakeHtml): raw
        // <button class="cite" data-file="…"> would otherwise ride the
        // delegated click handler and open a file the visible text never
        // named, and class="mermaid" would feed mermaid.run.
        if (seg.kind === "prose") return stripReservedMarkup(marked.parse(seg.text) as string);
        const idx = srcs.push(seg.text) - 1;
        const controls = canExpand
          ? // Same wrapper and button classes the pan/zoom viewer uses, so both
            // diagram surfaces present one control language rather than two. The
            // renderers stay different on purpose (see below); only the shared
            // escape hatch to the modal is unified.
            `<div class="diagram-controls">` +
            `<button class="icon-btn mermaid-expand" data-idx="${idx}" title="Expand diagram">` +
            EXPAND_ICON +
            `</button></div>`
          : "";
        return (
          `<div class="mermaid-block">` +
          `<div class="mermaid">${escapeHtml(seg.text)}</div>` +
          controls +
          `</div>`
        );
      })
      .join("");
    diagrams.current = srcs;
    const linked = bakeHtml(out, canCite);
    // Report/Q&A bodies are agent-generated from whatever repo the agent was
    // pointed at — untrusted. marked does not strip raw HTML, so sanitize
    // before this reaches dangerouslySetInnerHTML: the webview holds the Wails
    // Go bridge, and an injected <img onerror>/<iframe> would run with it.
    // class/data-* survive, so the .cite and .mermaid affordances are
    // preserved; mermaid SVG is injected later and guarded by its own
    // securityLevel: "strict". Sanitizing LAST (after linkify) is what makes
    // render/sanitize.ts the boundary — see it for what is denied beyond
    // DOMPurify's defaults, and why.
    // citeStatus is deliberately NOT a dep: verification lands seconds after
    // open, and re-baking the string would re-apply innerHTML — re-running
    // mermaid over every diagram in a visible flash and collapsing live ⌘F
    // ranges mid-find. Status is DECORATION on stable structure; the effect
    // below applies it as DOM mutations, which survive precisely because the
    // string never changes under them.
    return sanitizeHtml(linked);
  }, [source, canCite, canExpand]);

  // The wrapper's identity must be as stable as the string: React diffs
  // dangerouslySetInnerHTML by the OBJECT, so a fresh `{ __html }` on every
  // render re-applies innerHTML even when the string is unchanged — wiping
  // mermaid's rendered SVG (and any live ⌘F ranges) WITHOUT re-firing the
  // [html] effect that would redraw it, since the dep didn't change. memo()
  // above reduces re-renders, but only this makes an unchanged body inert.
  const htmlObj = useMemo(() => ({ __html: html }), [html]);

  // Decorate citation buttons with their verification status. Post-mount DOM
  // mutation is SAFE here — the clobber hazard that forces structure into the
  // html string only exists when the string re-applies, and citeStatus is not
  // one of its deps (see the memo above).
  // Runs after the html memo's innerHTML lands, so on a report SWITCH the
  // previous report's decorations are visible for ONE frame on the new
  // structure (both keyed off the old citeStatus until the parent's fetch
  // patches it). Self-correcting on the next commit and invisible in
  // practice; accepted rather than clearing eagerly, which would flash every
  // verified badge off and back on each re-render.
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    for (const btn of root.querySelectorAll<HTMLElement>("button.cite")) {
      const cite = btn.textContent ?? "";
      const info = citeStatus?.[`${btn.dataset.file}:${btn.dataset.line}`];
      const st = info?.status;
      if (st && st !== "ok") {
        btn.dataset.status = st;
        // Each status gets its own wording; do NOT collapse this into a
        // default-else, which would label anything unrecognised "beyond end of
        // file" and report "unverified" (not checked at all) as a definite
        // defect in a citation nobody ever looked at.
        //
        // The "unverified" wording names no CAUSE on purpose: it has two (the
        // per-document verification budget, and a tree listing that failed),
        // the status doesn't say which, and naming the wrong one states
        // something false about the document.
        btn.title =
          st === "missing"
            ? `${cite} — not found at this commit`
            : st === "out_of_range"
              ? `${cite} — beyond end of file at this commit`
              : `${cite} — not checked, so it is neither confirmed nor broken`;
      } else {
        if (st) btn.dataset.status = st;
        else delete btn.dataset.status;
        // a bare/partial citation resolves to a deeper unique path
        btn.title = info?.resolved
          ? `Open ${info.resolved}:${btn.dataset.line}`
          : `Open ${cite}`;
      }
    }
  }, [html, citeStatus]);

  // onLog rides in a ref so the render effect keys on the html alone — the
  // panes pass inline arrows.
  const onLogRef = useRef(onLog);
  onLogRef.current = onLog;
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const nodes = root.querySelectorAll<HTMLElement>(".mermaid");
    // mermaid renders its own in-node error box on a bad diagram, so a failure
    // isn't invisible; it also goes to the activity log (or the console when
    // no pane is listening) so it is diagnosable rather than fully swallowed.
    if (nodes.length)
      mermaid
        .run({ nodes: Array.from(nodes) })
        .then(() => {
          // The SVG mermaid puts into each block arrives AFTER
          // stripReservedMarkup and sanitizeHtml: an HTML label's markup sits
          // in a <foreignObject>, a `:::`/classDef class on an SVG <g>, and
          // mermaid's label sanitizer keeps `class` — so the reserved names
          // (a spoofed `.cite`, a `.overlay`) are removed here, where the
          // rendered subtree exists. The reserved data-* attributes are
          // denied at mermaid's sanitizer (MERMAID_FORBID_ATTR), and the
          // click handler below acts only on a cite that still carries them.
          for (const n of Array.from(nodes)) stripReservedFromTree(n);
        })
        .catch((e) => {
          const msg = `inline diagram failed to render: ${e}`;
          if (onLogRef.current) onLogRef.current(msg);
          else console.warn(msg);
        });
  }, [html]);

  // Delegated click: survives React re-applying innerHTML (which would
  // strip listeners bound to replaced child nodes).
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const onClick = (e: MouseEvent) => {
      const el = e.target as Element;
      const cite = el.closest?.(".cite") as HTMLElement | null;
      if (cite && root.contains(cite) && onOpenCitation) {
        // Only a cite the linkifier baked carries both: a `.cite` that
        // arrived any other way (a diagram label mermaid rendered after the
        // strip) has no target, and must not open anything.
        const file = cite.dataset.file;
        const line = Number(cite.dataset.line);
        if (file && Number.isInteger(line) && line > 0) onOpenCitation(file, line);
        return;
      }
      const exp = el.closest?.(".mermaid-expand") as HTMLElement | null;
      if (exp && root.contains(exp) && onExpandDiagram) {
        const idx = Number(exp.dataset.idx);
        const src = diagrams.current[idx];
        if (src) onExpandDiagram(src, diagramCaption(root, exp, idx, diagrams.current.length));
      }
    };
    root.addEventListener("click", onClick);
    return () => root.removeEventListener("click", onClick);
  }, [onExpandDiagram, onOpenCitation]);

  return (
    <div className="prose" ref={ref} dangerouslySetInnerHTML={htmlObj} />
  );
});

// The detached-DOM pass over marked's output, before sanitizing: rewrite
// file:line citations into clickable buttons (when a pane can open them), and
// wrap every table in a scrolling box. Both are STRUCTURE React owns because
// they are in the string — not live-DOM mutations it can later clobber.
// Verification status is applied later, as decoration on the mounted DOM
// (see the citeStatus effect), so a status change never re-bakes the string.
//
// Tables are wrapped because a wide one (a dozen columns) is the one markdown
// construct that widens the reading column: code blocks and diagrams already
// scroll inside their own boxes, and the shell never scrolls sideways
// (.content-body clips as the backstop) — without the wrapper the tail of the
// table was simply cut off.
function bakeHtml(htmlStr: string, cite: boolean): string {
  const doc = new DOMParser().parseFromString(htmlStr, "text/html");
  for (const table of Array.from(doc.body.querySelectorAll("table"))) {
    if (table.parentElement?.classList.contains("table-wrap")) continue;
    const wrap = doc.createElement("div");
    wrap.className = "table-wrap";
    table.replaceWith(wrap);
    wrap.appendChild(table);
  }
  if (cite) linkifyCitations(doc.body);
  return doc.body.innerHTML;
}

// Walk text nodes and wrap file:line matches in clickable buttons.
// Linkifies prose and inline <code>, but skips anchors and fenced <pre>
// code blocks (left verbatim), plus mermaid and already-linkified nodes.
function linkifyCitations(root: HTMLElement) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      if (!node.nodeValue || !node.nodeValue.includes(":"))
        return NodeFilter.FILTER_REJECT;
      const p = node.parentElement;
      if (!p || p.closest("a, pre, .mermaid, .mermaid-expand, .cite"))
        return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    },
  });
  // Collect first, then mutate — editing a tree mid-walk is fragile.
  // matchAll (not test/exec) so we never touch the shared regex's
  // lastIndex, which stays 0 and can't leak state between nodes.
  const targets: Text[] = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode())
    targets.push(n as Text);
  for (const node of targets) {
    const text = node.nodeValue!;
    const matches = [...text.matchAll(CITATION)];
    if (!matches.length) continue;
    const frag = node.ownerDocument!.createDocumentFragment();
    let last = 0;
    for (const m of matches) {
      const idx = m.index!;
      if (idx > last) frag.append(text.slice(last, idx));
      const btn = node.ownerDocument!.createElement("button");
      btn.className = "cite";
      btn.dataset.file = m[1];
      btn.dataset.line = m[2];
      btn.title = `Open ${m[0]}`;
      btn.textContent = m[0];
      frag.append(btn);
      last = idx + m[0].length;
    }
    if (last < text.length) frag.append(text.slice(last));
    node.parentNode!.replaceChild(frag, node);
  }
}

// The caption an expanded embedded diagram carries: the text of the nearest
// h1–h3 ABOVE its block in document order, else "Diagram N of M". Walks the
// heading list backwards by position rather than the DOM tree, since the block
// and the heading are siblings under the prose root at arbitrary depths.
function diagramCaption(root: HTMLElement, control: HTMLElement, idx: number, total: number): string {
  const block = control.closest(".mermaid-block");
  if (block) {
    const heads = Array.from(root.querySelectorAll<HTMLElement>("h1, h2, h3"));
    for (let i = heads.length - 1; i >= 0; i--) {
      // DOCUMENT_POSITION_FOLLOWING: the block comes after this heading.
      if (heads[i].compareDocumentPosition(block) & Node.DOCUMENT_POSITION_FOLLOWING) {
        const t = heads[i].textContent?.trim();
        if (t) return t;
      }
    }
  }
  return total > 1 ? `Diagram ${idx + 1} of ${total}` : "Diagram";
}

