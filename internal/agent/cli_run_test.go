//go:build !windows

// Drives a fake CLI written as a /bin/sh script and a setsid helper; the
// Windows half needs a .cmd fixture and a different escape from the process
// group, runnable only on a Windows machine.
package agent

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestHelperHoldStdout is not a test: it is the grandchild
// TestRunCancelReturnsWithinWaitDelay spawns through the fake CLI. Gated on
// CLEW_TEST_HOLD_STDOUT so an ordinary `go test` run passes through it in a
// microsecond. It leaves the process group (setsid) — the shape KillTree
// cannot reach — and holds the inherited stdout open for longer than the test
// allows Run to take, so only os/exec's WaitDelay pipe close can end the read.
func TestHelperHoldStdout(t *testing.T) {
	if os.Getenv("CLEW_TEST_HOLD_STDOUT") != "1" {
		return
	}
	_, _ = syscall.Setsid()
	time.Sleep(10 * time.Second)
}

// The drain in runCLI ends at EOF, and one shape reaches EOF only through
// cancellation: the child has exited but a re-setsid grandchild holds stdout.
// KillTree misses it (it left the group), so Run must return within
// WaitDelay of ctx being canceled — the timer os/exec starts at ctx-done,
// after which it force-closes the parent's pipe ends. Lowered here so the test
// runs in about a second; the production value stays 10s.
func TestRunCancelReturnsWithinWaitDelay(t *testing.T) {
	prev := cliWaitDelay
	cliWaitDelay = 500 * time.Millisecond
	t.Cleanup(func() { cliWaitDelay = prev })

	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-cli.sh")
	// The helper inherits this shell's stdout (runCLI's pipe); the shell then
	// exits 0 at once, so the CHILD is gone and only the grandchild holds the pipe.
	script := `#!/bin/sh
"$CLEW_TEST_HELPER_BIN" -test.run='^TestHelperHoldStdout$' &
exit 0
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLEW_TEST_HELPER_BIN", os.Args[0])
	t.Setenv("CLEW_TEST_HOLD_STDOUT", "1")

	// A parser that reads to EOF, like the adapters' own: it must NOT return
	// early, or the drain would be what blocks rather than the parse.
	parse := func(r io.Reader, _ chan<- Event) (Result, error) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
		}
		return Result{Text: "x"}, sc.Err()
	}

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := runCLI(ctx, "fake", fake, nil, dir, "", make(chan Event, 8), parse, "install it")
	took := time.Since(start)
	if err == nil {
		t.Fatal("a canceled run whose stdout was force-closed must report an error, not a result")
	}
	// 300ms until cancel + 500ms WaitDelay + scheduling; the helper holds the
	// pipe for 10s, so a return under 5s can only be the WaitDelay close.
	if took > 5*time.Second {
		t.Fatalf("Run took %v after cancel: the grandchild's hold on stdout was not broken by WaitDelay", took)
	}
	if took < 300*time.Millisecond {
		t.Fatalf("Run returned in %v, before the cancel — the fixture did not hold stdout", took)
	}
}
