package atomicfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileCreatesAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	if err := WriteFile(path, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "first" {
		t.Fatalf("got %q, want first", b)
	}

	// Overwrite in place.
	if err := WriteFile(path, []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "second" {
		t.Fatalf("got %q, want second", b)
	}

	// Requested permission is applied to the final file.
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Errorf("perm = %v, want 0644", fi.Mode().Perm())
	}

	// No temp files are left behind on the happy path.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("dir has %d entries %v, want only config.json (no temp leftovers)", len(entries), names)
	}
}

// A failed write must not strand a temp file. (The companion guarantee — a
// failure leaves an existing file's old contents intact — is inherent to the
// write-then-rename design; verifying it would need write-fault injection.)
func TestWriteFileErrorLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	// path is a directory, so os.Rename onto it fails — exercise the error path.
	path := filepath.Join(dir, "sub")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("data"), 0o644); err == nil {
		t.Fatal("expected an error writing over a directory")
	}
	// Only the sub directory should remain — no .tmp file stranded.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "sub" {
		t.Errorf("unexpected leftovers: %v", entries)
	}
}

// A second corruption must not overwrite the first set-aside: the .invalid
// name is taken, so the next one carries a timestamp and both survive.
func TestSetAsideNeverOverwritesAnEarlierSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path+".invalid", []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err := SetAside(path)
	if err != nil {
		t.Fatal(err)
	}
	if dst == path+".invalid" || !strings.HasPrefix(dst, path+".invalid.") {
		t.Fatalf("second set-aside must get a timestamped name, got %s", dst)
	}
	first, _ := os.ReadFile(path + ".invalid")
	second, _ := os.ReadFile(dst)
	if string(first) != "first" || string(second) != "second" {
		t.Fatalf("both set-asides must survive: %q %q", first, second)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the corrupt file must be gone from its path")
	}
}
