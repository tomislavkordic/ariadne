// The transient run-state maps in app.tsx (pending / runStart / activity) are
// keyed by project+module, NOT module alone. A run belongs to the project it
// was started in, and every project shares the same built-in module ids: keying
// by module id alone makes the same module read as running in a *different*
// project (a false spinner) and — worse — points that project's sidebar Cancel
// button at the first project's run. Project+module keying keeps each run
// attributed to its own project, and the global maps also let the activity
// panel count runs across every project.

// runKey is the composite key. A space separator is unambiguous here: a project
// id is a sha1-suffixed slug and a module id is validated to [A-Za-z0-9._-], so
// neither side can contain a space.
export const runKey = (projectId: string, moduleId: string): string =>
  projectId + " " + moduleId;

// projectSlice returns just the given project's entries as a plain
// moduleId -> value map — the shape the sidebar and dashboard consume — so those
// per-project views never see another project's in-flight runs.
export function projectSlice<T>(
  map: Record<string, T>,
  projectId: string,
): Record<string, T> {
  const prefix = projectId + " ";
  const out: Record<string, T> = {};
  for (const k in map) {
    if (k.startsWith(prefix)) out[k.slice(prefix.length)] = map[k];
  }
  return out;
}

// runCounts splits the in-flight maps into the three honest numbers the
// activity summary shows. A PARKED run is neither running (no agent process
// exists — it is waiting for the user) nor queued (it holds no place in the
// semaphore line); counting it as either misstates exactly the thing the park
// exists to say. `parkedKeys` are runKey()s of the parked runs; `running` is
// the pending∩runStart intersection rather than a bare runStart count, so a
// stale entry in either map cannot inflate it.
export function runCounts(
  pending: Record<string, string>,
  runStart: Record<string, number>,
  parkedKeys: Iterable<string>,
): { running: number; queued: number; parked: number } {
  const parkedSet = new Set(parkedKeys);
  let running = 0;
  let queued = 0;
  for (const k in pending) {
    if (parkedSet.has(k)) continue; // counted below, whether or not it is pending
    if (k in runStart) running++;
    else queued++;
  }
  // Parked is the size of the parked set itself, not the parked entries in
  // `pending`: a park RESTORED from a previous launch is offered as a chip
  // without ever having been enqueued this session, so it is not in `pending`
  // — and "N parked" must count it, or the summary disagrees with the chip
  // row under it.
  return { running, queued, parked: parkedSet.size };
}
