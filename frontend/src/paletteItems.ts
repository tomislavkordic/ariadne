import type { Command } from "./components/CommandPalette";
import type { ReportMeta, SearchHit } from "./types";
import { reportIdentity } from "./reportIdentity";

// The ⌘K palette's rows, as a pure function of what it has: the commands
// (buildCommands), the project's stored reports, and the content search's
// hits. Its own module for the same reason commands.ts is — which rows appear
// is a rule, and inside the component it was untestable: the report section
// listed every stored RUN, so three generated modules showed seven rows and
// the 12-row cap was spent on history.
//
// What a row DOES stays in the component (it holds the handlers); a row here
// carries an `action` the component maps to one.
export type PaletteAction =
  | { kind: "command"; id: string }
  | { kind: "report"; id: string }
  | { kind: "hit"; hit: SearchHit };

export interface PaletteItem {
  key: string;
  label: string;
  sub?: string;
  hint?: string;
  action: PaletteAction;
}

export interface PaletteSection {
  title: string;
  items: PaletteItem[];
}

/** Report rows shown at most; the section is a jump list, not the Reports tab. */
export const MAX_REPORT_ITEMS = 12;

export function buildPaletteItems(input: {
  commands: Command[];
  /** Newest first, as Store.List returns them. */
  reports: ReportMeta[];
  hits: SearchHit[];
  partialScan: boolean;
  /** Already trimmed and lower-cased. */
  query: string;
}): PaletteSection[] {
  const { commands, reports, hits, partialScan, query } = input;
  // Plain case-insensitive substring on the label — no fuzzy matching.
  const commandItems: PaletteItem[] = commands
    .filter((c) => !query || c.label.toLowerCase().includes(query))
    .map((c) => ({
      key: "c:" + c.id,
      label: c.label,
      hint: c.hint,
      action: { kind: "command", id: c.id },
    }));

  // One row per report IDENTITY (report id + subject), the newest run of it:
  // the store keeps history, and a superseded run offered beside its
  // successor is noise that also crowds out other reports under the cap.
  const seen = new Set<string>();
  const reportItems: PaletteItem[] = [];
  for (const r of reports) {
    if (
      query &&
      !r.title.toLowerCase().includes(query) &&
      !r.module_id.toLowerCase().includes(query)
    )
      continue;
    const identity = reportIdentity(r);
    if (seen.has(identity)) continue;
    seen.add(identity);
    reportItems.push({
      key: "r:" + r.id,
      label: r.title,
      sub: `${r.module_id} · ${r.sha.slice(0, 7)}`,
      action: { kind: "report", id: r.id },
    });
    if (reportItems.length === MAX_REPORT_ITEMS) break;
  }

  const hitItems: PaletteItem[] = hits.map((h) => ({
    key: "h:" + h.report_id,
    label: h.snippet,
    sub: `${h.title} · line ${h.line}`,
    action: { kind: "hit", hit: h },
  }));

  return [
    { title: "Commands", items: commandItems },
    { title: "Reports", items: reportItems },
    {
      // The backend caps how much report text one search reads, so a short
      // list can mean "stopped reading" rather than "nothing more matched" —
      // the section title is the honest place to say which.
      title: partialScan ? "In reports (partial scan)" : "In reports",
      items: hitItems,
    },
  ].filter((s) => s.items.length > 0);
}
