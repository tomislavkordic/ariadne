//go:build !windows

// Drives a fake codex written as a /bin/sh script; the Windows half needs a
// .cmd fixture, runnable only on a Windows machine.
package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// End-to-end through Run with a fake codex binary (pinned via the package's
// own resolver cache — the same seam SetClaudePath gives the claude adapter):
// proves the SYSTEM PROMPT actually reaches stdin ahead of the task — the one
// place the data-vs-instructions boundary travels for this adapter — and that
// the argv the real process receives carries the sandbox flag.
func TestCodexRunSendsSystemPromptOnStdin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir) // no rollout, no sessions dir — degrade paths
	stdinDump := filepath.Join(dir, "stdin.txt")
	argvDump := filepath.Join(dir, "argv.txt")
	t.Setenv("CODEX_STDIN_DUMP", stdinDump)
	t.Setenv("CODEX_ARGV_DUMP", argvDump)
	fake := filepath.Join(dir, "codex")
	script := `#!/bin/sh
printf '%s ' "$@" > "$CODEX_ARGV_DUMP"
cat > "$CODEX_STDIN_DUMP"
echo '{"type":"thread.started","thread_id":"01a0test-0000-0000-0000-000000000000"}'
echo '{"type":"turn.started"}'
echo '{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":2}}'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	codexResolver.mu.Lock()
	prev := codexResolver.path
	codexResolver.path = fake
	codexResolver.mu.Unlock()
	t.Cleanup(func() {
		codexResolver.mu.Lock()
		codexResolver.path = prev
		codexResolver.mu.Unlock()
	})

	events := make(chan Event, 64)
	res, err := Codex{}.Run(t.Context(), Request{
		Dir:          dir,
		Prompt:       "THE TASK",
		SystemPrompt: "THE BOUNDARY",
	}, events)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "done" || res.TokensIn != 6 || res.TokensCached != 4 {
		t.Errorf("result = %+v", res)
	}
	stdin, err := os.ReadFile(stdinDump)
	if err != nil {
		t.Fatal(err)
	}
	if string(stdin) != "THE BOUNDARY\n\nTHE TASK" {
		t.Errorf("stdin = %q, want system prompt prepended to the task", stdin)
	}
	argv, err := os.ReadFile(argvDump)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argv), "-s read-only") {
		t.Errorf("real argv missing the sandbox flag: %q", argv)
	}
}
