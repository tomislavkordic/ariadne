package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Load on a fresh HOME creates the ~/.clew tree user-private and writes the
// defaults file — the whole first-run path app.go must()s at startup.
func TestLoadFirstRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, defaults()) {
		t.Errorf("first run cfg = %+v, want defaults %+v", cfg, defaults())
	}
	for _, d := range []string{".clew", ".clew/reports", ".clew/modules"} {
		fi, err := os.Stat(filepath.Join(home, d))
		if err != nil {
			t.Fatalf("%s not created: %v", d, err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s perm = %v, want 0700", d, fi.Mode().Perm())
		}
	}
	fi, err := os.Stat(filepath.Join(home, ".clew", "config.json"))
	if err != nil {
		t.Fatalf("defaults not written: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("config.json perm = %v, want 0600", fi.Mode().Perm())
	}
}

// Dir tightens dirs created 0755 by older builds to 0700.
func TestDirTightensExistingPerms(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".clew")
	if err := os.MkdirAll(filepath.Join(root, "reports"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Dir(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{root, filepath.Join(root, "reports")} {
		fi, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s perm = %v, want 0700", d, fi.Mode().Perm())
		}
	}
}

// A config written by an older version keeps defaults for keys it lacks.
func TestLoadPartialConfigKeepsDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.json"), []byte(`{"max_concurrent_runs": 5}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConcurrentRuns != 5 {
		t.Errorf("MaxConcurrentRuns = %d, want 5", cfg.MaxConcurrentRuns)
	}
	want := defaults()
	if cfg.DefaultAgent != want.DefaultAgent || cfg.MaxRunMinutes != want.MaxRunMinutes || cfg.MaxRunsPerModule != want.MaxRunsPerModule {
		t.Errorf("absent keys lost their defaults: %+v", cfg)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	cfg := defaults()
	cfg.MaxRunMinutes = 0
	cfg.ModuleOverrides = map[string]bool{"architecture": false, "overview": true}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Errorf("round trip: got %+v, want %+v", got, cfg)
	}
}

// OpenLog opens a user-private append log and rotates it once it passes the cap.
func TestOpenLogAppendsAndRotates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".clew", "clew.log")

	f, err := OpenLog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("first line\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("clew.log perm = %v (%v), want 0600", fi.Mode().Perm(), err)
	}

	// Under the cap, a second open appends (no rotation).
	f2, err := OpenLog()
	if err != nil {
		t.Fatal(err)
	}
	f2.WriteString("second line\n")
	f2.Close()
	if b, _ := os.ReadFile(path); string(b) != "first line\nsecond line\n" {
		t.Errorf("expected appended log, got %q", b)
	}

	// Grow past the cap, then open → the old file is rotated to clew.log.1 and a
	// fresh clew.log is started.
	if err := os.WriteFile(path, make([]byte, maxLogBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	f3, err := OpenLog()
	if err != nil {
		t.Fatal(err)
	}
	f3.Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Errorf("expected rotated clew.log.1: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Size() != 0 {
		t.Errorf("post-rotation clew.log should be fresh, size = %d", fi.Size())
	}
}

// SweepTempFiles removes only stale atomicfile temps, leaving fresh temps and
// every real file (log, sidecar, invalid-config) untouched.
func TestSweepTempFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := Dir()
	if err != nil {
		t.Fatal(err)
	}

	mk := func(name string, age time.Duration) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	staleTemp := mk(".config.json.tmp-123456", 48*time.Hour) // crash leftover → remove
	freshTemp := mk(".projects.json.tmp-789", 1*time.Minute) // write in progress → keep
	realFile := mk("config.json", 48*time.Hour)              // not a temp → keep
	logFile := mk("clew.log", 48*time.Hour)                  // not dot-prefixed → keep
	sidecar := mk(".meta.json", 48*time.Hour)                // dot-prefixed but no .tmp- → keep

	SweepTempFiles(24 * time.Hour)

	if _, err := os.Stat(staleTemp); !os.IsNotExist(err) {
		t.Errorf("stale temp should be swept, stat err=%v", err)
	}
	for _, keep := range []string{freshTemp, realFile, logFile, sidecar} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s should have survived the sweep: %v", filepath.Base(keep), err)
		}
	}
}

// A hand-corrupted config.json must not brick launch: Load sets it aside as
// config.json.invalid (preserving the user's edits) and continues on defaults.
func TestLoadCorruptConfigMovesAsideAndDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"max_concurrent_runs": `)
	if err := os.WriteFile(filepath.Join(root, "config.json"), bad, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, defaults()) {
		t.Errorf("cfg = %+v, want defaults", cfg)
	}
	kept, err := os.ReadFile(filepath.Join(root, "config.json.invalid"))
	if err != nil {
		t.Fatalf("broken file not set aside: %v", err)
	}
	if string(kept) != string(bad) {
		t.Errorf("set-aside file = %q, want the original bytes", kept)
	}
	// A fresh defaults file replaced the broken one, so the next Load is clean.
	again, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, defaults()) {
		t.Errorf("reload after recovery = %+v, want defaults", again)
	}
}

// The session spend cap is OFF by default (0). A default cap would exist
// without anyone opting in — but the dollars it measures are the CLI's API-rate
// equivalents, which on subscription auth nobody is billed, so a fresh install
// refusing work over them would stop nothing real and read as a bill. A user on API billing sets the cap in Settings → Spend. What must
// hold instead: a config that OMITS the key (hand-trimmed, minimal, or from an
// older version) reads as "no cap", never as "capped at $0" — 0 is the engine's
// spelling of off (checkSpend), so loading over defaults yields exactly that.
func TestDefaultSpendCapIsOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSpendUSDPerSession != 0 {
		t.Fatalf("MaxSpendUSDPerSession = %v; the default cap is off (0)", cfg.MaxSpendUSDPerSession)
	}
	path := filepath.Join(mustDir(t), "config.json")
	if err := os.WriteFile(path, []byte(`{"default_agent":"claude-code","max_spend_usd_per_session":12.5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSpendUSDPerSession != 12.5 {
		t.Errorf("a cap the user set must load unchanged, got %v", cfg.MaxSpendUSDPerSession)
	}
	// The turn budget's default moved with it (40 → 50); config leaves it at 0
	// ("engine default") and the engine's constant is the one source.
	if cfg.MaxTurnsPerRun != 0 {
		t.Errorf("MaxTurnsPerRun default = %d, want 0 (= run.DefaultTurnLimit)", cfg.MaxTurnsPerRun)
	}
}

func mustDir(t *testing.T) string {
	t.Helper()
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	return d
}
