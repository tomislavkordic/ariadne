import type { ReportMeta } from "./types";

// The identity that groups a report's runs into one history: the specific report
// (report_id), scoped by subject (a deep-dive topic / explained file). Two reports
// belong to the same history iff this key matches. Kept in ONE place so the
// sidebar Reports grouping and the report-view History filter can't drift:
// keying on module_id alone would merge architecture's two reports (context + container)
// and every deep-dive topic into a single history.
export function reportIdentity(
  m: Pick<ReportMeta, "report_id" | "module_id" | "subject">,
): string {
  return JSON.stringify([m.report_id, m.subject || ""]);
}
