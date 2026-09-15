package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The probe's hang protection, exercised for real: an rc-spawned background
// child inheriting stdout holds the pipe open past the shell's own exit —
// without WaitDelay, cmd.Run waits for pipe EOF forever, with the first
// caller holding its resolver mutex and every later resolution blocking on
// the Once. The fake shell exits 0 immediately but leaves a 3s child on
// stdout; the probe must return within the 1s WaitDelay AND still parse the
// fenced PATH it printed — the ErrWaitDelay-tolerated branch, where the value
// is complete and discarding it would silently downgrade agent resolution.
func TestLoginShellPATHSurvivesAPipeHoldingChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no login-shell probe on windows")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fakeshell")
	// 3s: comfortably past the 1s WaitDelay the test exercises, without the
	// orphaned child outliving the test binary by half a minute.
	script := "#!/bin/sh\nprintf '__CLEW_PATH__/opt/fake/bin:/usr/bin__END__'\nsleep 3 &\nexit 0\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", fake)
	// The Once caches for the process lifetime; reset it so this test drives a
	// fresh probe, and again afterwards so no other test inherits the fake.
	// Safe only because package tests run serially (no t.Parallel anywhere in
	// this package): a concurrent test could observe the zeroed Once mid-swap.
	shellPathOnce = sync.Once{}
	shellPathDirs = nil
	t.Cleanup(func() {
		shellPathOnce = sync.Once{}
		shellPathDirs = nil
	})

	start := time.Now()
	dirs := loginShellPATH()
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("probe took %v — the pipe-holding child parked it past the WaitDelay", elapsed)
	}
	if len(dirs) != 2 || dirs[0] != "/opt/fake/bin" || dirs[1] != "/usr/bin" {
		t.Errorf("dirs = %v, want [/opt/fake/bin /usr/bin] — the ErrWaitDelay branch must parse the fenced PATH, not discard it", dirs)
	}
}

func TestAgentEnvPrependsBinDir(t *testing.T) {
	bin := "/opt/tools/claude/claude"
	env := agentEnv(bin)
	var path string
	count := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			path = strings.TrimPrefix(kv, "PATH=")
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly one PATH entry, got %d", count)
	}
	dirs := filepath.SplitList(path)
	if len(dirs) == 0 || dirs[0] != filepath.Dir(bin) {
		t.Errorf("claude's dir should be first on PATH; got %v", dirs)
	}
	// No duplicates.
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			t.Errorf("duplicate PATH entry: %q", d)
		}
		seen[d] = true
	}
}

// parseShellPATH must extract the fenced value and ignore shell/rc banner noise
// printed around it, and reject missing/malformed markers.
func TestParseShellPATH(t *testing.T) {
	sep := string(os.PathListSeparator)
	out := "Welcome to your shell\nrc banner noise\n__CLEW_PATH__/usr/bin" + sep + "/opt/x__END__trailing junk\n"
	got := strings.Join(parseShellPATH(out), sep)
	if want := "/usr/bin" + sep + "/opt/x"; got != want {
		t.Errorf("parseShellPATH = %q, want %q", got, want)
	}
	for _, bad := range []string{
		"no markers at all",
		"__CLEW_PATH__/x/without/end", // opening marker, no close
		"__END__/x__CLEW_PATH__",      // markers out of order
	} {
		if got := parseShellPATH(bad); got != nil {
			t.Errorf("parseShellPATH(%q) = %v, want nil", bad, got)
		}
	}
}

// A cached, still-executable path is returned without re-probing (the fast path).
func TestResolveClaudeCacheHit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("writes a sh-shebang executable")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	claudeResolver.mu.Lock()
	prev := claudeResolver.path
	claudeResolver.path = exe
	claudeResolver.mu.Unlock()
	t.Cleanup(func() { claudeResolver.mu.Lock(); claudeResolver.path = prev; claudeResolver.mu.Unlock() })

	if got := resolveClaude(); got != exe {
		t.Errorf("a cached, still-executable path should be returned as-is; got %q", got)
	}
}

// The editor lookup's reason to exist: a binary that is NOT on the inherited
// PATH but IS in one of the user's well-known directories (here ~/.local/bin)
// resolves — the launchd case a packaged app hits from Finder.
func TestLookPathUserFindsBinariesOffTheInheritedPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("writes a sh-shebang executable")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir()) // an empty directory: exec.LookPath cannot find it
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "zeditor")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := LookPathUser("zeditor")
	if !ok || got != exe {
		t.Fatalf("LookPathUser = %q, %v; want %q found via ~/.local/bin", got, ok, exe)
	}
	if _, ok := LookPathUser("definitely-not-installed-anywhere"); ok {
		t.Fatal("an absent binary must not be found")
	}
}
