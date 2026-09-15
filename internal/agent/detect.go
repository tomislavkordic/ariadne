package agent

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"clew/internal/execfind"
	"clew/internal/sysproc"
	"clew/internal/textutil"
)

// Detection is what Settings → Agents shows under each agent: where the binary
// was found and what it reports as its version — or, honestly, that it was not
// found and why that might be. It exists because both path fields say "leave
// empty to auto-detect" while nothing showed what detection had found, so a
// run failing with "claude not found" left the one tab you would check unable
// to say anything.
type Detection struct {
	ID      string `json:"id"`
	Path    string `json:"path"`    // "" when not found
	Version string `json:"version"` // first line of `<bin> --version`, "" when unknown
	Note    string `json:"note"`    // why Path is empty, or a caveat about it
}

// detectTimeout bounds the --version probe: a wedged shim must not hang the
// Settings dialog, and a version string is a convenience, not a dependency.
const detectTimeout = 3 * time.Second

// Detect resolves one registered agent exactly as a run would (the same
// resolvers, the same claude_path / codex_path pins) and probes its version. Never errors:
// absence is a result.
func Detect(ctx context.Context, id string) Detection {
	d := Detection{ID: id}
	var r *resolver
	switch id {
	case "claude-code":
		r = claudeResolver
	case "codex":
		r = codexResolver
	default:
		d.Note = "not an agent this build registers"
		return d
	}
	d.Path = r.resolve()
	override := r.overridePath()
	if d.Path == "" {
		if override != "" && !execfind.IsExecutable(override) {
			d.Note = r.name + "_path is set to " + override + " but nothing executable is there; auto-detection found nothing either"
		} else {
			d.Note = "not found on PATH, in the login shell's PATH, or in the usual install locations"
		}
		return d
	}
	d.Version = probeVersion(ctx, d.Path)
	var notes []string
	// Say when the path is the PIN rather than a detection: the two fields
	// read alike, and "where did this come from" is the question Settings →
	// Agents exists to answer.
	if d.Path == override {
		notes = append(notes, "pinned by "+r.name+"_path")
	}
	if d.Version == "" {
		notes = append(notes, "found, but `--version` reported nothing usable")
	}
	d.Note = strings.Join(notes, "; ")
	return d
}

// probeVersion runs `<bin> --version` under the same environment a run gets
// (agentEnv — node shims need their prefix on PATH) with a short timeout and a
// capped read, and returns its first line clipped to a label's width.
func probeVersion(ctx context.Context, bin string) string {
	ctx, cancel := context.WithTimeout(ctx, detectTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = agentEnv(bin)
	out := &textutil.CapWriter{Max: 4 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	// The timeout kills only the direct child; stdout is a pipe, so Run waits
	// for pipe EOF, and a wrapper script (claude_path is user-typed) that
	// backgrounds something inheriting it would park the Settings dialog's
	// bound method forever. Same pairing as resolve.go's shell probe.
	sysproc.Group(cmd)
	cmd.Cancel = func() error { return sysproc.KillTree(cmd) }
	cmd.WaitDelay = time.Second
	_ = cmd.Run() // a non-zero exit with output is still a version line worth showing
	line := strings.TrimSpace(out.String())
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	return textutil.Clip(line, 80)
}
