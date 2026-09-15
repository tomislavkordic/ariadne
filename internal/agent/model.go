package agent

import "regexp"

// modelRe bounds what a model name may look like before it lands on argv
// (`--model` for claude, `-m` for codex). Same posture as sessionIDRe: the
// value is user-typed (Settings → Agents, `agent_models`) and is passed as its own argv
// element, so a space cannot split it — but a leading dash would still read
// as a flag. So the first character is alphanumeric and the rest is the
// charset real model ids use (claude-sonnet-4-5, gpt-5-codex, o4-mini,
// opus[1m]).
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,99}$`)

// ValidModel reports whether m may be handed to a CLI as a model name. Empty
// is NOT valid here: callers treat "" as "no override" before asking, and the
// adapters refuse (unbilled) rather than silently drop a value that fails.
func ValidModel(m string) bool { return modelRe.MatchString(m) }
