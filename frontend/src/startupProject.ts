// Which project the shell opens on at launch: the one the `clew.project` pref
// remembers when the registry still lists it, else the first registered
// project, else none. Pure, so the launch decision is testable: the switch
// effect in app.tsx refreshes only after this has settled the id against the
// loaded list, since refreshing a stale id (a hand-edited projects.json, a
// removed project whose pref write was lost) would draw seven "project not
// found" rejections.
import type { ProjectInfo } from "./types";

export function startupProject(savedId: string, projects: ProjectInfo[]): string {
  if (savedId && projects.some((p) => p.id === savedId)) return savedId;
  return projects[0]?.id ?? "";
}
