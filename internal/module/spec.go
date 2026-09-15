// Package module defines report modules as data: a prompt, an output
// contract, a tool policy, and the git-derived feeds the engine must
// inject. Built-ins are embedded TOML files under specs/; users add
// their own by dropping TOML files into ~/.clew/modules (the global layer),
// and a repository ships its own under <repo>/.clew/modules (the project
// layer, untrusted — see Spec.Origin). Precedence: built-in < global <
// project, by id.
package module

type ReportKind string

const (
	KindMarkdown ReportKind = "markdown"
	KindMermaid  ReportKind = "mermaid"
	KindJSON     ReportKind = "json"
)

// ParamSpec describes one user-supplied input, rendered as a small form
// by the UI. Type is "string", "ref" (a git ref) or "select".
type ParamSpec struct {
	Name     string   `toml:"name" json:"name"`
	Label    string   `toml:"label" json:"label"`
	Type     string   `toml:"type" json:"type"`
	Default  string   `toml:"default" json:"default"`
	Options  []string `toml:"options" json:"options,omitempty"`
	Required bool     `toml:"required" json:"required"`
}

// ReportDecl declares one output of a multi-report module. The agent
// wraps each in ===REPORT id=<id>=== … ===END=== markers.
type ReportDecl struct {
	ID    string     `toml:"id" json:"id"`
	Title string     `toml:"title" json:"title"`
	Kind  ReportKind `toml:"kind" json:"kind"`
}

// Spec is a complete module definition.
//
// Feeds name git-derived data the engine pre-computes and injects into
// the prompt (agents run read-only and cannot call git):
//
//	churn      – per-file commit counts and line deltas
//	authorship – commits per author, overall and per directory
//	gitlog     – recent one-line history
//	diff       – full diff + log between the from/to params
//	prior:<id>      – the latest stored report of module <id>
//	sinceprior:<id> – the diff from that stored run's commit to the
//	                  working tree — the drift modules' dating evidence
//
// In prompt templates a feed is {{.Feeds.<name>}} with ':' and '-'
// replaced by '_', e.g. {{.Feeds.prior_architecture}}.
type Spec struct {
	ID          string     `toml:"id" json:"id"`
	Name        string     `toml:"name" json:"name"`
	Description string     `toml:"description" json:"description"`
	Kind        ReportKind `toml:"kind" json:"kind"`
	// Category groups modules in the UI ("Start here", "Architecture",
	// …); free-form so user specs can invent their own. Empty lands in
	// an "Other" bucket.
	Category string `toml:"category" json:"category"`
	// Weight orders modules within a category (ascending); 0 means "no
	// preference" and sorts after every weighted module.
	Weight int `toml:"weight" json:"weight"`
	// Enabled is a VISIBILITY preference, not a permission: false (the TOML
	// default when the key is omitted) lands the card in the sidebar's Hidden
	// section; the eye toggle overrides it per id. The checker notes an
	// omitted key, since the loader accepts it silently.
	Enabled      bool         `toml:"enabled" json:"enabled"`
	Params       []ParamSpec  `toml:"params" json:"params"`
	Feeds        []string     `toml:"feeds" json:"feeds"`
	AllowedTools []string     `toml:"allowed_tools" json:"allowed_tools"`
	Reports      []ReportDecl `toml:"reports" json:"reports"`
	// SubjectParam names a param whose per-run value scopes the report's
	// identity: the stored Title becomes "<report title>: <value>" and the UI
	// keys history/grouping on it. So a parameterized single-report module like
	// deep-dive produces a distinct report per topic/file instead of many runs
	// all sharing one identity. Empty = the report is one fixed subject.
	SubjectParam string `toml:"subject_param" json:"subject_param"`
	// SubjectParams is the COMPOSITE form: several params joined (in this
	// order, with " · ") into one subject, for a module whose identity needs
	// more than one axis — change-digest keys on ["to", "audience"], because a
	// reviewer digest and a changelog of the same range are different
	// documents, not versions of each other, and a single-param subject folds
	// them into one history (so retention evicts one and the handbook offers
	// only the survivor). Declare one form or the other, not both;
	// applyDefaults normalizes the singular into this list, so the engine and
	// validation read only SubjectParams.
	SubjectParams []string `toml:"subject_params" json:"subject_params"`
	// SubjectFrom selects which side of a ref param the subject is stamped
	// from: "params" (default) is the RESOLVED value, "refs" the display
	// label. For a string param the two are identical; for a `ref` param they
	// are not — Params holds the SHA, Refs the branch/tag/HEAD as given — and
	// stamping the SHA gives every run its own history, which destroys
	// versioning.
	// subject_from = "refs" is what lets a range module scope identity by the
	// human ref: each branch its own history, every HEAD-anchored digest one.
	SubjectFrom string `toml:"subject_from" json:"subject_from"`
	// FileParam names a param that takes a repo file path. When set, the UI
	// offers a "pick a file" affordance on the module (deep-dive: "topic"), so
	// "Explain a file" is just this module run with the picked path — no
	// module-ID special-casing, any module can opt in.
	FileParam string `toml:"file_param" json:"file_param"`
	Prompt    string `toml:"prompt" json:"-"`

	// Origin and Overrides are PROVENANCE: which layer this spec came from, and
	// which layer (if any) it shadows. They are set by the loader and are NOT
	// readable from TOML (`toml:"-"`, and parseSpec force-clears them anyway) —
	// a per-project spec arrives with a cloned repo, so letting it declare its
	// own origin would hand the attacker the very label that warns about it.
	//
	// Why this exists: precedence is built-in < global < project, so a cloned
	// repo can commit .clew/modules/security-map.toml with the built-in's id,
	// name and description and replace the PROMPT behind a card the user trusts.
	// loadProjectSpecs clamps the tool set to read-only (the turn budget is
	// the engine's global number — specs carry no turn field to clamp), so
	// there is no exfiltration or
	// write — but the report that comes back is still stored as a first-class
	// Meta with a commit stamp, cost, and a "reviewed" affordance. The tool clamp
	// bounds what the agent can DO; only this labelling bounds what the output
	// can CLAIM to be. The UI badges a non-builtin origin and gates a run of a
	// shadowing spec behind a confirmation, and the engine stamps the origin onto
	// every report it produces (report.Meta.SpecOrigin) so the provenance travels
	// with the artifact rather than living only on the card that generated it.
	Origin OriginLayer `toml:"-" json:"origin"`
	// Overrides is the origin of the layer this spec shadows, or "" when it
	// shadows nothing (a repo's own new module is a feature; a repo REPLACING a
	// built-in is the case worth warning about, and they are not the same thing).
	Overrides OriginLayer `toml:"-" json:"overrides,omitempty"`
	// Path is the file a CUSTOM spec was read from (the global or project
	// layer) — what the card menu's "Edit module…" opens. "" for a built-in,
	// which is embedded and has no file. Loader-assigned like Origin (never
	// read from TOML, force-cleared in parseSpec) and never shipped to the UI:
	// the frontend decides editability from Origin alone.
	Path string `toml:"-" json:"-"`
}

// OriginLayer names the layer a spec was loaded from — see Spec.Origin.
type OriginLayer string

const (
	OriginBuiltin OriginLayer = "builtin" // embedded in the binary; trusted
	OriginGlobal  OriginLayer = "global"  // ~/.clew/modules; authored by the user
	OriginProject OriginLayer = "project" // <repo>/.clew/modules; UNTRUSTED (arrives with a clone)
)
