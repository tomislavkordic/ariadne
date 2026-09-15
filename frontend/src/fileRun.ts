import type { ModuleSpec } from "./types";

// Planning a "run this module on a picked file" action — the 📄 affordance a
// module opts into by declaring `file_param`.
//
// Pure and tested because the failure it prevents is invisible: routing the
// card's picker through App.ExplainFile (which hardcodes the deep-dive module
// and the param name "topic") would read `file_param` as a boolean — "show the
// button" — and any other module declaring it would get a picker that silently
// runs deep-dive instead. The
// capability is spec DATA, so the param it names has to be the one that gets the
// path; that mapping is what this asserts.
export interface FileRunPlan {
  /** Params to run with: the module's own file_param bound to the path. */
  params: Record<string, string>;
  /**
   * True when the module declares a REQUIRED param the picked file does not
   * supply, so the inputs form should open prefilled instead of firing a run
   * that resolveParams would refuse. deep-dive declares only `topic`, so this is
   * false for it — but file_param is open to any module, and a module needing a
   * second input must not fail after the user has already picked a file.
   */
  needsForm: boolean;
}

// fileRunPlan returns null when the module declares no file_param — it has no
// file affordance, so there is nothing to plan.
export function fileRunPlan(
  m: Pick<ModuleSpec, "file_param" | "params">,
  path: string,
): FileRunPlan | null {
  const key = m.file_param;
  if (!key) return null;
  const params = { [key]: path };
  const needsForm = (m.params ?? []).some((p) => p.required && !params[p.name]);
  return { params, needsForm };
}
