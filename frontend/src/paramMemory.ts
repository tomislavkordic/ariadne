// The "last used" / "recent values" memory behind the params form
// (useRunActions.tsx), as pure functions over the stored JSON so the SHAPE
// check is unit-tested: the store is localStorage, which a hand edit or an
// older format can leave holding a number where a string was expected — and
// the form calls .trim() on a remembered value and .map on a recents list, so
// an unchecked parse would throw at render and land in the error boundary.
// Anything that is not a string (or a list of strings) is dropped, the way
// prefs.ts's `pick` drops an unknown enum value.

export const RECENT_LIMIT = 6;

export function parseLastParams(raw: string): Record<string, string> {
  return stringsOnly(parseObject(raw), (v) => (typeof v === "string" ? v : undefined));
}

export function parseRecentParams(raw: string): Record<string, string[]> {
  return stringsOnly(parseObject(raw), (v) =>
    Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : undefined,
  );
}

// The recents after one more submission: each non-blank value moves to the
// front of its list, deduplicated, capped at RECENT_LIMIT.
export function rememberRecent(
  recent: Record<string, string[]>,
  vals: Record<string, string>,
): Record<string, string[]> {
  const next = { ...recent };
  for (const [k, v] of Object.entries(vals)) {
    if (!v.trim()) continue;
    next[k] = [v, ...(next[k] ?? []).filter((x) => x !== v)].slice(0, RECENT_LIMIT);
  }
  return next;
}

function parseObject(raw: string): Record<string, unknown> {
  try {
    const v: unknown = JSON.parse(raw || "{}");
    return v && typeof v === "object" && !Array.isArray(v)
      ? (v as Record<string, unknown>)
      : {};
  } catch {
    return {};
  }
}

function stringsOnly<T>(
  obj: Record<string, unknown>,
  keep: (v: unknown) => T | undefined,
): Record<string, T> {
  const out: Record<string, T> = {};
  for (const [k, v] of Object.entries(obj)) {
    const kept = keep(v);
    if (kept !== undefined) out[k] = kept;
  }
  return out;
}
