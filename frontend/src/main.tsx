import { Component, StrictMode, type ErrorInfo, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app";
import { isMacUA, UA } from "./platform";
import { load, pick } from "./prefs";
import { THEMES } from "./components/SettingsDialog";
import { applyUiScale, parseUiScale } from "./uiScale";
import "./style.css";

// <html data-mac> gates the titlebar's 92px traffic-light inset (style.css) —
// macOS window chrome; on Linux and Windows the window has a native titlebar
// and the inset is dead space. Stamped HERE, before the first render: an
// effect would stamp it after first paint, flashing the header controls under
// the traffic lights and then jumping them right.
if (isMacUA(UA)) document.documentElement.dataset.mac = "1";

// The same reasoning for mode, theme and UI scale: app.tsx's effects own them
// once mounted (and keep them live — the system-mode media query, Settings),
// but an effect runs after the first paint, so a light-mode user saw one dark
// frame per launch (the stylesheet's defaults are dark/slate) and a scaled UI
// drew its first frame at 100%. The values are read exactly as app.tsx reads
// them (prefs.pick over the same allowed lists), so the effect re-stamps the
// same thing.
{
  const el = document.documentElement;
  const mode = pick(load("mode", "system"), ["system", "light", "dark"] as const, "system");
  el.dataset.mode =
    mode === "system"
      ? window.matchMedia("(prefers-color-scheme: light)").matches
        ? "light"
        : "dark"
      : mode;
  el.dataset.theme = pick(load("theme", "slate"), THEMES, "slate");
  applyUiScale(parseUiScale(load("uiscale", "100")));
}

// The ROOT error boundary. Untrusted content flows into marked, DOMPurify,
// mermaid, DOMParser and Range on every render; the document pane and the
// Q&A docks catch their own throws first (components/DocumentBoundary.tsx —
// a report that fails to render takes down only itself), and this one is
// for everything else: a single exception in the shell would otherwise
// unmount the whole tree and leave a white window in front of an engine that
// keeps running — and billing. The fallback names the failure and offers a
// reload, which re-mounts the shell against the same backend (runs in flight
// survive; the frontend re-syncs from ParkedRuns/QueueState).
class AppErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  componentDidCatch(error: Error, info: ErrorInfo) {
    // Goes to the webview console (and the Wails log in dev); there is no
    // bridge call here on purpose — the boundary must not depend on anything
    // that could itself be the thing that failed.
    console.error("Ariadne: the interface crashed", error, info.componentStack);
  }
  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="crash">
        <h1>The interface hit an error</h1>
        <p className="muted">
          Runs in progress are unaffected — the engine keeps going behind this
          window. Reload to reattach.
        </p>
        <pre className="crash-detail">{String(this.state.error)}</pre>
        <button className="primary" onClick={() => window.location.reload()}>
          Reload
        </button>
      </div>
    );
  }
}

// StrictMode is DEV-ONLY instrumentation (a production build renders exactly
// once): it double-invokes render, setState updaters and reducers to expose
// impure ones, and mounts, unmounts and re-mounts every effect to expose a
// missing cleanup. The shell earns it: no updater performs a side effect (the
// Q&A writes go through qaThreadsReducer's pending list, the prefs persist
// from effects), and every subscription returns its unsubscribe. Under `wails
// dev` this means mount-time reads (ParkedRuns, QueueState, the first project
// refresh) run twice — read-only bridge calls, harmless — and never a paid run:
// there is no auto-run for it to duplicate.
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AppErrorBoundary>
      <App />
    </AppErrorBoundary>
  </StrictMode>,
);
