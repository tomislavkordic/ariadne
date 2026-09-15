import type { LogLine } from "./components/BottomPanel";

// The activity log's persistence rules, kept pure so they can be tested: what
// is stored, how much, and how a restored line is told apart from a fresh one.
//
// The log survives a relaunch, so a run that finished while the app was closed
// — or one that failed just before a crash — keeps its visible trace (the run
// history has the facts; this keeps the narrative). Stored under ONE
// pref key as JSON, bounded to the same window the panel keeps.
//
// That window is a preference (Settings → Activity → Activity log, pref
// `clew.loglines`): a long bulk regenerate streams far more than 300 lines,
// and a reader who wants the whole story of it should be able to keep it. The
// ceiling exists because the log is React state re-rendered on every line and
// one JSON blob in localStorage — a limit in the low tens of thousands is the
// most either handles comfortably.

export const ACTIVITY_LOG_PREF = "activitylog";
export const LOG_LINES_PREF = "loglines";
export const DEFAULT_LOG_LINES = 300;
export const MIN_LOG_LINES = 50;
export const MAX_LOG_LINES = 20000;
// The persisted copy is bounded in BYTES as well as lines: localStorage holds
// about 5 MB per origin, a stored line runs 250–450 bytes, so 20 000 lines
// can serialise past the quota — and a write past the quota throws, which
// prefs.save swallows, so nothing would be persisted at all (not a shorter
// tail: nothing). 2 MB keeps well clear of the quota with room for the other
// prefs beside it. The live panel keeps the full line window; only what
// survives a relaunch is cut, oldest first.
// Measured in UTF-16 code units (`string.length`), not bytes: that is the unit
// the localStorage quota itself counts, so it is the right one to bound
// against — a byte count would over- or under-shoot on non-ASCII lines.
export const MAX_LOG_CHARS = 2 * 1024 * 1024;

/** The stored line limit, clamped; anything unreadable is the default. */
export function parseLogLimit(v: string): number {
  const n = Math.floor(Number(v));
  if (!v || !Number.isFinite(n)) return DEFAULT_LOG_LINES;
  return Math.min(MAX_LOG_LINES, Math.max(MIN_LOG_LINES, n));
}

/** The newest `limit` lines — the one trimming rule, shared by the panel's
 * state, the persisted copy and the restore. */
export function trimLog<T>(lines: T[], limit: number): T[] {
  return lines.length > limit ? lines.slice(-limit) : lines;
}

const KINDS: ReadonlySet<LogLine["kind"]> = new Set([
  "info",
  "event",
  "done",
  "warn",
  "error",
]);

/**
 * The lines to persist: the newest `limit`, restored flags dropped, and never
 * more than `maxChars` of JSON — the oldest lines go first when the window is
 * long or its lines are (a per-line size sum from the newest end, so a 20 000
 * line log is not serialised twice).
 */
export function serializeLog(
  lines: LogLine[],
  limit = DEFAULT_LOG_LINES,
  maxChars = MAX_LOG_CHARS,
): string {
  const kept = trimLog(lines, limit).map(({ restored: _r, ...l }) => JSON.stringify(l));
  let size = 2; // the surrounding brackets
  let start = kept.length;
  while (start > 0 && size + kept[start - 1].length + (start < kept.length ? 1 : 0) <= maxChars) {
    size += kept[start - 1].length + (start < kept.length ? 1 : 0);
    start--;
  }
  return "[" + kept.slice(start).join(",") + "]";
}

/**
 * Parse a stored log. Malformed input or a bad line yields nothing rather
 * than a throw — this runs at mount. Every restored line is marked
 * `restored`, so the panel can render it as history, and the returned
 * `nextKey` lets the shell continue numbering above the restored keys —
 * a fresh counter restarting at 0 would collide with them.
 */
export function parseStoredLog(
  json: string,
  limit = DEFAULT_LOG_LINES,
): { lines: LogLine[]; nextKey: number } {
  if (!json) return { lines: [], nextKey: 0 };
  let raw: unknown;
  try {
    raw = JSON.parse(json);
  } catch {
    return { lines: [], nextKey: 0 };
  }
  if (!Array.isArray(raw)) return { lines: [], nextKey: 0 };
  const lines: LogLine[] = [];
  let maxKey = -1;
  for (const l of raw) {
    if (
      !l ||
      typeof l !== "object" ||
      typeof l.key !== "number" ||
      typeof l.time !== "string" ||
      !KINDS.has(l.kind) ||
      typeof l.text !== "string"
    )
      continue;
    lines.push({
      key: l.key,
      time: l.time,
      kind: l.kind,
      project: typeof l.project === "string" ? l.project : "",
      projId: typeof l.projId === "string" ? l.projId : undefined,
      module: typeof l.module === "string" ? l.module : "",
      text: l.text,
      reportId: typeof l.reportId === "string" ? l.reportId : undefined,
      at: typeof l.at === "string" ? l.at : undefined,
      restored: true,
    });
    if (l.key > maxKey) maxKey = l.key;
  }
  return { lines: trimLog(lines, limit), nextKey: maxKey + 1 };
}

/**
 * Where the live lines begin: the index of the first line NOT restored from a
 * previous session, or -1 when every line is restored (or there are none). The
 * panel draws its "previous session" divider there — a restored 12:05 above a
 * live 13:14 otherwise reads as the same day.
 */
export function firstLiveIndex(lines: LogLine[]): number {
  return lines.findIndex((l) => !l.restored);
}
