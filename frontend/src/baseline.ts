import type { ModuleSpec } from "./types";

// baselineConsumers returns the visible modules that baseline on
// `sourceModuleId` through a prior:/sinceprior: feed — the drift modules a
// "check drift from this baseline" action on one of its stored reports should
// offer. Derived from spec data (feeds), never a hardcoded module list, so a
// custom overlay module that declares the feed gets the action for free.
// Hidden modules are excluded: the eye toggle is a visibility preference, and
// an action offering a module the launcher hides would resurface it by a side
// door.
export function baselineConsumers(
  modules: ModuleSpec[],
  sourceModuleId: string,
): ModuleSpec[] {
  return modules.filter(
    (m) =>
      m.enabled &&
      (m.feeds ?? []).some(
        (f) =>
          f === `prior:${sourceModuleId}` ||
          f === `sinceprior:${sourceModuleId}`,
      ),
  );
}
