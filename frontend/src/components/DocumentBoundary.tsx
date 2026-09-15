import { Component, type ErrorInfo, type ReactNode } from "react";
import { docErrorReason, docErrorTitle } from "../docError";

// The document pane's own error boundary, inside the root one in main.tsx.
// Untrusted content flows into marked, DOMPurify, mermaid, DOMParser and
// Range on every render of a report, a published doc or a Q&A answer; caught
// HERE, a throw takes down only the pane — the sidebar, the activity panel
// and the engine's controls stay up, and the reader closes the document and
// carries on. The root boundary keeps everything else (a crash in the shell
// itself still needs the reload).
//
// The error clears when `resetKey` changes — the open document's identity
// (app.tsx's docKey) or the Q&A thread's key — so Close, which clears the
// open document, and any switch to another document both leave the fallback
// behind. Not a React `key` on the boundary: that would remount the child on
// every document switch, and ReportView is reused across reports on purpose.
//
// The failure is reported through `onLog` (the activity log's warn/error
// path) with the full reason; the fallback shows a bounded one (docError.ts).
export class DocumentBoundary extends Component<
  {
    resetKey: string;
    subject: "document" | "thread";
    onClose: () => void;
    onLog: (msg: string) => void;
    children: ReactNode;
  },
  { error: unknown; failed: boolean }
> {
  state = { error: null as unknown, failed: false };
  static getDerivedStateFromError(error: unknown) {
    return { error, failed: true };
  }
  componentDidCatch(error: unknown, info: ErrorInfo) {
    this.props.onLog(`${docErrorTitle(this.props.subject)} ${docErrorReason(error)}`);
    // The component stack goes to the webview console only — the log line
    // is for the reader, the stack for whoever debugs the renderer.
    console.error("Ariadne: the document pane failed to render", error, info.componentStack);
  }
  componentDidUpdate(prev: { resetKey: string }) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey)
      this.setState({ error: null, failed: false });
  }
  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div className="doc-error" role="alert">
        <p>{docErrorTitle(this.props.subject)}</p>
        <pre className="crash-detail">{docErrorReason(this.state.error)}</pre>
        <p className="muted small-text">
          The rest of the app is unaffected; runs in progress keep going.
        </p>
        <button className="primary" onClick={this.props.onClose}>
          Close
        </button>
      </div>
    );
  }
}
