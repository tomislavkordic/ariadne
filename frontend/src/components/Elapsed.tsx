import { useEffect, useState } from "react";
import { fmtElapsed } from "../elapsed";

// A self-ticking elapsed readout. It owns its one-second interval, so the
// ONLY thing that re-renders each second is this leaf — not the shell. A
// `now` state in app.tsx would instead re-render Header, Sidebar, ReportView,
// the dashboard and the activity panel each tick (and every list derivation
// in them) while any run has a start time. The interval lives only while the
// component is mounted: a queued or parked run renders no Elapsed, so nothing
// ticks for it.
//
// A <time> element: the machine-readable start rides on dateTime and the
// tooltip says when the run began, so a reader need not do the arithmetic.
export function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, []);
  // Every caller passes a Date.now() stamp today; the guard is insurance —
  // toISOString() THROWS on an invalid date, and a throw here reaches the
  // shell's error boundary and takes the whole interface down for a clock.
  if (!Number.isFinite(since)) return <time>{fmtElapsed(0)}</time>;
  const start = new Date(since);
  return (
    <time
      dateTime={start.toISOString()}
      title={`Started ${start.toLocaleTimeString()}`}
    >
      {fmtElapsed(now - since)}
    </time>
  );
}
