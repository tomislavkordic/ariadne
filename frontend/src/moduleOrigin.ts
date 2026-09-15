import type { ModuleSpec, OriginLayer, ReportMeta } from "./types";

// Provenance labelling for module specs and the reports they produce.
//
// Why this needs to be visible at all: precedence is built-in < global < project,
// so a cloned repository can commit .clew/modules/<id>.toml under a BUILT-IN's own
// id, name and description and replace the prompt behind a card the user trusts.
// The backend clamps such a spec to read-only tools (the turn ceiling is global,
// never per spec), so there is no exfiltration, no write and no code execution —
// but the report that comes back
// is still stored as a first-class report, with a commit stamp, a cost figure, a
// citation-verification badge and a "mark reviewed" affordance to hand a teammate.
// The clamp bounds what the agent can DO; only this labelling bounds what the
// output can CLAIM to be.
//
// Overriding by id stays supported — it is a documented feature, and a repo
// pinning a module for everyone who clones it is the point. What must not happen
// is a replacement passing itself off as the thing it replaced.
//
// Pure and separate from the components so the rules are unit-tested rather than
// spread across JSX in the sidebar, the report header and the run gate.

export interface OriginBadge {
  label: string; // short chip text
  title: string; // hover explanation
  warn: boolean; // true when this spec REPLACED a lower layer — the deceptive case
}

// Naming the layer a spec displaced. Precedence is built-in < global < project, so
// a repo spec can shadow the user's OWN ~/.clew/modules spec, not only a built-in
// — and telling someone a repo "replaces the built-in" when it actually replaced
// their own module is a false statement in the one place accuracy is the whole
// point. Exported so the run-gate confirmation words it the same way rather than
// hardcoding "built-in" a second time.
export function replacedName(layer: OriginLayer): string {
  return layer === "global"
    ? "your own module of the same name from ~/.clew/modules"
    : "the built-in module of the same name";
}

const replacedChip = (layer: OriginLayer) =>
  layer === "global" ? "replaces yours" : "replaces built-in";

// originBadge describes a spec's provenance, or null when there is nothing to say
// (a built-in, or a spec from a backend too old to report an origin — treated as
// built-in because that is what every such spec was).
export function originBadge(
  m: Pick<ModuleSpec, "origin" | "overrides">,
): OriginBadge | null {
  // `||`, not `??`: an EXPLICIT empty string has to read as builtin too. `??`
  // only catches null/undefined, so "" would fall through every branch below to
  // the "custom" one at the end — labelling every built-in as one of the user's
  // own modules. Unreachable while Go's omitempty keeps "" off the wire, which
  // is exactly what makes it the kind of bug a later tag change ships silently.
  const origin = m.origin || "builtin";
  if (origin === "builtin") return null;
  const replaced = m.overrides;
  if (origin === "project") {
    return {
      label: replaced ? `repo · ${replacedChip(replaced)}` : "from repo",
      title: replaced
        ? `This module is defined in this repository (.clew/modules) and REPLACES ${replacedName(replaced)} — the prompt is the repository's, not Ariadne's. It runs read-only, but its report reflects instructions that came with the clone.`
        : "This module is defined in this repository (.clew/modules), so its prompt came with the clone. It runs read-only.",
      warn: !!replaced,
    };
  }
  // global — the user's own ~/.clew/modules, so trusted, but still not a built-in.
  // A global spec can only ever displace a built-in (nothing sits below it).
  return {
    label: replaced ? "custom · replaces built-in" : "custom",
    title: replaced
      ? "Your own module from ~/.clew/modules, replacing the built-in of the same name."
      : "Your own module from ~/.clew/modules.",
    warn: false,
  };
}

// shadowsExisting reports whether running this module would run a repo-supplied
// prompt in place of one that was already there — a built-in, or the user's own
// global module. Either way something the user did not write is standing in for
// something they had, which is the case worth a confirmation before spending money
// on it. A repo's own NEW module is not this: nothing is being impersonated, and
// gating it would make shipping project modules needlessly hostile.
//
// Named for what it checks, deliberately not "shadowsBuiltin": `overrides` is
// whichever layer was displaced, and "global" is a real value there, so a name
// mentioning only built-ins would promise less than the condition delivers.
export function shadowsExisting(
  m: Pick<ModuleSpec, "origin" | "overrides">,
): boolean {
  return m.origin === "project" && !!m.overrides;
}

// reportOriginBadge is originBadge for a STORED report, which records only the
// layer (report.Meta.SpecOrigin) and not what that layer displaced — the spec may
// be long gone by the time anyone reads the report. So it can say "this came from
// a repository-supplied module" but never "it replaced a built-in".
export function reportOriginBadge(
  m: Pick<ReportMeta, "spec_origin">,
): OriginBadge | null {
  // `||` for the same reason as originBadge: "" is builtin, not "custom" —
  // the engine stamps only non-builtin origins, so "" is every built-in run's
  // ordinary shape.
  const origin: OriginLayer = m.spec_origin || "builtin";
  if (origin === "builtin") return null;
  if (origin === "project") {
    return {
      label: "from a repo module",
      title: "Generated by a module defined in this repository (.clew/modules), so the prompt behind this report came with the clone rather than shipping with Ariadne. It ran read-only. Weigh it accordingly before relying on it or marking it reviewed.",
      warn: true,
    };
  }
  return {
    label: "from a custom module",
    title: "Generated by one of your own modules in ~/.clew/modules.",
    warn: false,
  };
}
