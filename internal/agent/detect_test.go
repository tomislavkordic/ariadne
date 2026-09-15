package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDetectReportsThePinnedBinaryAndItsVersion drives Detect through the
// claude_path pin with a fake binary, so the test does not depend on what is
// installed on the machine, and pins that absence is a Note rather than an error.
func TestDetectReportsThePinnedBinaryAndItsVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a /bin/sh script")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "claude")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho '9.9.9 (fake Claude Code)'\necho 'second line ignored'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	SetClaudePath(fake)
	t.Cleanup(func() { SetClaudePath("") })

	d := Detect(context.Background(), "claude-code")
	if d.Path != fake || d.Version != "9.9.9 (fake Claude Code)" || d.Note != "pinned by claude_path" {
		t.Fatalf("pinned fake: %+v", d)
	}

	// A pin pointing at nothing executable is named in the note — that is the
	// misconfiguration this readout exists to surface.
	SetClaudePath(filepath.Join(dir, "missing"))
	d = Detect(context.Background(), "claude-code")
	if d.Path != "" && d.Path == filepath.Join(dir, "missing") {
		t.Fatalf("a non-executable pin must not be reported as found: %+v", d)
	}
	if d.Path == "" && !strings.Contains(d.Note, "claude_path is set") {
		t.Errorf("an unusable pin should be named in the note: %+v", d)
	}

	if d := Detect(context.Background(), "nope"); d.Path != "" || !strings.Contains(d.Note, "not an agent") {
		t.Errorf("unknown id: %+v", d)
	}
}

// The codex pin behaves exactly like the claude one: a usable pin is what
// Detect (and a run) resolves, an unusable one is named in the note.
func TestDetectHonoursTheCodexPin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binary is a /bin/sh script")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "codex")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho 'codex-cli 0.0.0-fake'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	SetCodexPath(fake)
	t.Cleanup(func() { SetCodexPath("") })

	d := Detect(context.Background(), "codex")
	if d.Path != fake || d.Version != "codex-cli 0.0.0-fake" || d.Note != "pinned by codex_path" {
		t.Fatalf("pinned fake codex: %+v", d)
	}
	SetCodexPath(filepath.Join(dir, "missing"))
	d = Detect(context.Background(), "codex")
	if d.Path == filepath.Join(dir, "missing") {
		t.Fatalf("a non-executable pin must not be reported as found: %+v", d)
	}
	if d.Path == "" && !strings.Contains(d.Note, "codex_path is set") {
		t.Errorf("an unusable pin should be named in the note: %+v", d)
	}
}
