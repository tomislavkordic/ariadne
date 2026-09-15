//go:build !windows

// Exercises the unix exec-bit rules (and uses Mkfifo for the not-a-regular-file
// case); the Windows extension rules would need their own file, runnable only
// on a Windows machine.
package execfind

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIsExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin")
	if err := os.WriteFile(exe, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}
	if !IsExecutable(exe) {
		t.Error("expected an executable file to report true")
	}
	if IsExecutable(dir) {
		t.Error("a directory must not count as executable")
	}
	if IsExecutable(filepath.Join(dir, "missing")) {
		t.Error("a missing path must not count as executable")
	}
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsExecutable(plain) {
		t.Error("a non-executable file must not count as executable")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o755); err != nil {
		t.Fatal(err)
	}
	if IsExecutable(fifo) {
		t.Error("a non-regular file (FIFO) must not count as executable")
	}
}

func TestFirst(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "bin")
	if err := os.WriteFile(exe, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}
	// First executable wins; empty, missing, and non-executable entries skip.
	if got := First([]string{"", "/no/such/path", plain, exe}); got != exe {
		t.Errorf("First = %q, want %q", got, exe)
	}
	if got := First([]string{plain, dir}); got != "" {
		t.Errorf("expected no match (non-exec file, then dir); got %q", got)
	}
	if got := First(nil); got != "" {
		t.Errorf("empty input should yield \"\"; got %q", got)
	}
}

func TestInDirs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Empty and bogus dirs are skipped; the executable in dir wins.
	if got := InDirs([]string{"", "/no/such/dir", dir}, "claude"); got != exe {
		t.Errorf("InDirs = %q, want %q", got, exe)
	}
	// A file that exists but isn't executable must not match.
	if got := InDirs([]string{dir}, "plain"); got != "" {
		t.Errorf("non-executable matched: %q", got)
	}
	// Missing everywhere.
	if got := InDirs([]string{dir}, "nope"); got != "" {
		t.Errorf("unexpected match: %q", got)
	}
}

// IsExecutable uses os.Stat, which follows symlinks — so a bin/foo → versions/x
// symlink to an executable counts (the documented behavior).
func TestIsExecutableSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte(""), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if !IsExecutable(link) {
		t.Error("a symlink to an executable should count as executable")
	}

	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link2 := filepath.Join(dir, "link2")
	if err := os.Symlink(plain, link2); err != nil {
		t.Fatal(err)
	}
	if IsExecutable(link2) {
		t.Error("a symlink to a non-executable file must not count")
	}
}
