//go:build windows

package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
)

// The Windows launchers. Counterparts in launch_darwin.go / launch_linux.go.
//
// explorer.exe famously exits nonzero even when it succeeds (it hands off and
// returns 1), so its exit status is ignored: a start failure (binary missing)
// still surfaces, an "error" from a window that opened fine does not.
func ignoreExitStatus(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	return err
}

func openDir(dir string) error { return ignoreExitStatus(runLaunch("explorer", dir)) }

// openFileDefault opens a file with its type's default application. Only for
// files THIS APP wrote (an exported handbook, the log) — never repo content.
// rundll32's FileProtocolHandler opens by association without the quoting
// hazards of `cmd /c start`.
func openFileDefault(path string) error {
	return runLaunch("rundll32", "url.dll,FileProtocolHandler", path)
}

// openFileAsText opens a file as TEXT regardless of its type — the fallback
// for a cited repo file when no editor is configured or detectable. notepad
// renders bytes as text; a cited .bat/.exe/.lnk is *viewed*, never executed.
func openFileAsText(path string) error { return runLaunch("notepad", path) }

// revealFile selects the file in Explorer. The `/select,path` form is one
// argument, comma included — splitting it breaks the selection. A path that
// itself contains a comma cannot be expressed in that form (explorer reads
// the first comma as the option separator and opens the wrong place, an
// "error" ignoreExitStatus would swallow), so it degrades to opening the
// containing directory — the same fallback launch_linux.go takes when the
// D-Bus array separator is in the way.
func revealFile(path string) error {
	if strings.Contains(path, ",") {
		return openDir(filepath.Dir(path))
	}
	return ignoreExitStatus(runLaunch("explorer", "/select,"+path))
}
