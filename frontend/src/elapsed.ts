// The live elapsed readout's format, pure so its boundaries are tested:
// seconds under a minute ("42s"), then m:ss ("1:23"), then h:mm:ss past an
// hour ("1:01:05") — the same notation family as formatDuration's stored
// figures ("1h 1m"), so a card's live clock and the run's header figure a
// minute later read as the same quantity rather than "61:05" beside "1h 1m".
export const fmtElapsed = (ms: number): string => {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const ss = String(s % 60).padStart(2, "0");
  if (m < 60) return `${m}:${ss}`;
  const h = Math.floor(m / 60);
  return `${h}:${String(m % 60).padStart(2, "0")}:${ss}`;
};
