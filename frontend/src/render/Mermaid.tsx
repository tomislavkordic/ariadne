import { useCallback, useEffect, useRef, useState } from "react";
import mermaid from "mermaid";
import { Check, Copy, Expand, Maximize, ZoomIn, ZoomOut } from "lucide-react";
import { dragPointer } from "../dragPointer";
import { uiZoom } from "../uiScale";
import { copyText } from "../copyText";
import { stripReservedFromTree } from "../reservedMarkup";
import { removeMermaidTempElements } from "./mermaidInit";

let seq = 0;

const clampScale = (s: number) => Math.min(4, Math.max(0.1, s));

// Full-report diagram viewer: drag to pan, ctrl/cmd+wheel (trackpad
// pinch) to zoom at the cursor, toolbar for zoom/fit — and a KEYBOARD model,
// because a diagram is legible only zoomed and the buttons alone left a
// keyboard user unable to reach the part zooming pushed out of view: the
// viewport is focusable, arrows pan (Shift for a bigger step), + / - zoom,
// 0 fits, 1 is 100%. The view re-fits on resize until the user first pans or
// zooms; after that the framing is theirs.
//
// Plain wheel depends on where the viewer lives. Inline in a report the
// diagram is a box inside a scrolling pane, so plain wheel is left alone —
// zooming there would hijack page scrolling the moment the cursor crosses the
// diagram. The expand MODAL has nothing else to scroll, so it opts into
// maps-style plain-wheel zoom with `wheelZoom`; ctrl/cmd+wheel and pinch zoom
// in both homes either way.
export function Mermaid({
  source,
  wheelZoom = false,
  onExpand,
}: {
  source: string;
  wheelZoom?: boolean;
  // Show an expand control that hands this diagram to the full-window overlay.
  // Optional because the overlay renders a Mermaid of its own: leaving it unset
  // there is what keeps an "expand" button from appearing inside the expanded
  // view. A markdown-embedded diagram reaches the same overlay by its own route
  // (Markdown.tsx bakes a .mermaid-expand button into the html), so this prop is
  // for the FULL-REPORT diagrams — architecture, data-model, import-graph — which
  // otherwise have no way out of the inline 60vh viewport.
  onExpand?: () => void;
}) {
  const viewportRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const natural = useRef({ w: 0, h: 0 });
  const [error, setError] = useState("");
  const [view, setView] = useState({ x: 12, y: 12, s: 1 });
  const [panning, setPanning] = useState(false);
  const [copied, setCopied] = useState<"" | "ok" | "fail">("");
  // Once the user pans or zooms, the framing is theirs: a resize no longer
  // refits over it.
  const touched = useRef(false);

  const fit = useCallback(() => {
    const vp = viewportRef.current;
    const { w, h } = natural.current;
    if (!vp || !w) return;
    const s = clampScale(
      Math.min(1, (vp.clientWidth - 24) / w, (vp.clientHeight - 24) / h),
    );
    // center the fitted diagram
    setView({
      x: (vp.clientWidth - w * s) / 2,
      y: Math.max(12, (vp.clientHeight - h * s) / 2),
      s,
    });
  }, []);

  useEffect(() => {
    setError("");
    // `live` orders the async render against the effect's lifetime: today
    // every consumer remounts this component per source (keys), so a stale
    // resolve can't land — the guard keeps that a property of THIS component
    // rather than of every caller remembering to key it.
    let live = true;
    const id = `mmd-${seq++}`;
    mermaid
      .render(id, source)
      .then(({ svg }) => {
        if (!live) return;
        const el = contentRef.current;
        if (!el) return;
        el.innerHTML = svg;
        // The viewer has no .prose ancestor for shellHas to discount, so a
        // label's or a classDef's `.overlay` here would read as an open
        // modal to the shell; the reserved names go, as at every render
        // site (reservedMarkup.ts).
        stripReservedFromTree(el);
        const svgEl = el.querySelector("svg");
        if (!svgEl) return;
        const vb = svgEl.viewBox?.baseVal;
        const w = vb?.width || svgEl.getBoundingClientRect().width || 800;
        const h = vb?.height || svgEl.getBoundingClientRect().height || 600;
        // mermaid caps svg width inline; the viewer owns sizing instead
        svgEl.style.maxWidth = "none";
        svgEl.setAttribute("width", String(w));
        svgEl.setAttribute("height", String(h));
        natural.current = { w, h };
        fit();
      })
      .catch((e) => {
        // A failed render strands its temp elements in document.body — see
        // removeMermaidTempElements. Clean up whether or not we're still
        // mounted; the leak isn't ours to keep either way.
        removeMermaidTempElements(id);
        if (live) setError(String(e));
      });
    return () => {
      live = false;
    };
  }, [source, fit]);

  const zoomAt = useCallback((cx: number, cy: number, factor: number) => {
    touched.current = true;
    setView((v) => {
      const s = clampScale(v.s * factor);
      const k = s / v.s;
      return { s, x: cx - (cx - v.x) * k, y: cy - (cy - v.y) * k };
    });
  }, []);

  const zoomCenter = (factor: number) => {
    const vp = viewportRef.current;
    if (!vp) return;
    zoomAt(vp.clientWidth / 2, vp.clientHeight / 2, factor);
  };
  // Back to 100% about the viewport's centre — the scale readout's click.
  const resetScale = () => {
    const vp = viewportRef.current;
    if (!vp) return;
    zoomAt(vp.clientWidth / 2, vp.clientHeight / 2, 1 / view.s);
  };
  const panBy = (dx: number, dy: number) => {
    touched.current = true;
    setView((v) => ({ ...v, x: v.x + dx, y: v.y + dy }));
  };

  // Refit on resize until the user takes over: the opening fit is computed
  // against the viewport at render time, so without this a window resize (or
  // a UI-scale change) leaves the diagram framed for a box that is gone.
  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp) return;
    const ro = new ResizeObserver(() => {
      if (!touched.current) fit();
    });
    ro.observe(vp);
    return () => ro.disconnect();
  }, [fit]);

  // The keyboard model (see the header comment). Handled on the viewport, so
  // it only runs while the viewport itself has focus — the toolbar's buttons
  // keep their own Enter/Space.
  const onKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const step = e.shiftKey ? 200 : 40;
    switch (e.key) {
      case "ArrowLeft":
        panBy(step, 0);
        break;
      case "ArrowRight":
        panBy(-step, 0);
        break;
      case "ArrowUp":
        panBy(0, step);
        break;
      case "ArrowDown":
        panBy(0, -step);
        break;
      case "+":
      case "=":
        zoomCenter(1.25);
        break;
      case "-":
      case "_":
        zoomCenter(0.8);
        break;
      case "0":
        touched.current = true;
        fit();
        break;
      case "1":
        resetScale();
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  const copySource = () => {
    void copyText(source).then((ok) => {
      setCopied(ok ? "ok" : "fail");
      setTimeout(() => setCopied(""), 1500);
    });
  };

  // Native non-passive listener: pinch gestures arrive as ctrl+wheel and
  // must preventDefault, which React's synthetic wheel cannot guarantee.
  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp) return;
    const onWheel = (e: WheelEvent) => {
      if (!wheelZoom && !e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      // Zoomed coordinates in, layout px out (uiScale.ts) — the viewer's own
      // transform is in layout px.
      const rect = vp.getBoundingClientRect();
      const z = uiZoom();
      zoomAt(
        (e.clientX - rect.left) / z,
        (e.clientY - rect.top) / z,
        e.deltaY < 0 ? 1.15 : 1 / 1.15,
      );
    };
    vp.addEventListener("wheel", onWheel, { passive: false });
    return () => vp.removeEventListener("wheel", onWheel);
  }, [zoomAt, wheelZoom]);

  // Pan mechanics live in dragPointer (shared with the panel resizers). No
  // body cursor — the viewport's .panning class is the affordance here.
  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    // Explicit, because dragPointer cancels the pointerdown and a cancelled
    // pointerdown suppresses the mousedown whose default action is focusing:
    // without this a click never focused the viewport, so the keyboard model
    // (arrows pan, +/- zoom, 0 fits) was reachable only by Tab.
    e.currentTarget.focus({ preventScroll: true });
    const start = { px: e.clientX, py: e.clientY, x: view.x, y: view.y };
    const z = uiZoom();
    touched.current = true;
    setPanning(true);
    dragPointer(e, {
      onMove: (ev) =>
        setView((v) => ({
          ...v,
          x: start.x + (ev.clientX - start.px) / z,
          y: start.y + (ev.clientY - start.py) / z,
        })),
      onEnd: () => setPanning(false),
    });
  };

  const onDoubleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const rect = viewportRef.current!.getBoundingClientRect();
    const z = uiZoom();
    zoomAt((e.clientX - rect.left) / z, (e.clientY - rect.top) / z, 1.5);
  };

  if (error)
    return (
      // .prose on the WRAPPER: its rules style descendants (.prose pre is the
      // bordered code box) — on the pre itself they would match nothing and the
      // source would render as an unstyled dump.
      <div className="prose">
        <p className="error">Diagram failed to render: {error}</p>
        <pre>{source}</pre>
      </div>
    );

  return (
    <div className="diagram-viewer">
      <div className="diagram-controls no-drag">
        <button className="icon-btn" title="Zoom in" onClick={() => zoomCenter(1.25)}>
          <ZoomIn size={14} />
        </button>
        <button className="icon-btn" title="Zoom out" onClick={() => zoomCenter(0.8)}>
          <ZoomOut size={14} />
        </button>
        <button
          className="icon-btn"
          title="Fit to view"
          onClick={() => {
            touched.current = true;
            fit();
          }}
        >
          <Maximize size={14} />
        </button>
        <button
          className="icon-btn"
          title={copied === "fail" ? "Couldn't copy — clipboard unavailable" : "Copy mermaid source"}
          aria-label="Copy mermaid source"
          onClick={copySource}
        >
          {copied === "ok" ? <Check size={14} /> : <Copy size={14} />}
        </button>
        {/* Last of the actions, before the read-only scale. Distinct icon from
            Fit on purpose: both enlarge, but Fit rescales within this box while
            this one changes which box you are in. */}
        {onExpand && (
          <button className="icon-btn" title="Expand diagram" onClick={onExpand}>
            <Expand size={14} />
          </button>
        )}
        <button
          className="diagram-scale mono"
          title="Back to 100%"
          aria-label={`Zoom ${Math.round(view.s * 100)}% — click for 100%`}
          onClick={resetScale}
        >
          {Math.round(view.s * 100)}%
        </button>
      </div>
      <div
        className={`diagram-vp ${panning ? "panning" : ""}`}
        ref={viewportRef}
        tabIndex={0}
        role="group"
        aria-label="Diagram — arrow keys pan, + and − zoom, 0 fits, 1 is 100%"
        onKeyDown={onKeyDown}
        onPointerDown={onPointerDown}
        onDoubleClick={onDoubleClick}
      >
        <div
          className="diagram-content"
          ref={contentRef}
          style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.s})` }}
        />
      </div>
    </div>
  );
}
