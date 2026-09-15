// Compact "how long ago" — used wherever a report's age reads better than an
// absolute timestamp (the health dashboard, the reverse citation index, the
// handbook rows, the reviewed mark). Age is a fact the reader acts on (is this
// report worth regenerating?), so two rules: units FLOOR, never round past
// themselves ("59m ago", not "60m ago"; "23h ago", not "24h ago"), and a date
// older than 30 days names its year once it is not this year's — "Aug 5"
// alone read a fourteen-month-old report as this year's. `now` is injectable
// for the test (ago.test.ts).
export function ago(iso?: string, now: number = Date.now()): string {
  if (!iso) return "";
  const t = new Date(iso).getTime();
  if (!t) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 90) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  const d = Math.floor(s / 86400);
  if (d <= 30) return `${d}d ago`;
  const when = new Date(t);
  const sameYear = when.getFullYear() === new Date(now).getFullYear();
  return when.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    ...(sameYear ? {} : { year: "numeric" }),
  });
}
