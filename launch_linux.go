//go:build linux

package main

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// The Linux launchers. Counterparts in launch_darwin.go / launch_windows.go.

// openDir opens a directory in the user's file manager.
func openDir(dir string) error { return runLaunch("xdg-open", dir) }

// openFileDefault opens a file with its type's default application. Only for
// files THIS APP wrote (an exported handbook, the log) — never repo content.
func openFileDefault(path string) error { return runLaunch("xdg-open", path) }

// openFileAsText: there is no portable "open as text" on Linux — and xdg-open
// is NOT a safe substitute here, because several file managers execute a
// .desktop file instead of displaying it, and this path opens repo files
// named by agent-authored citations. macOS (-t) and Windows (notepad) can
// guarantee view-not-execute; Linux cannot, so this FAILS CLOSED with the
// remedy named (the refusal-names-the-route standard) rather than routing an
// untrusted file through type association.
func openFileAsText(path string) error {
	return fmt.Errorf("no editor configured to open %s — set editor_command in Settings → Tools (e.g. `code --goto {file}:{line}`)", filepath.Base(path))
}

// revealFile: select-in-file-manager via the freedesktop FileManager1 D-Bus
// interface (GNOME Files, Dolphin, Nemo and others implement it); a session
// without it degrades to opening the containing directory. --print-reply is
// what makes that degradation real: without it dbus-send exits 0 the moment
// the message is SENT, so a ServiceUnknown error reply would be invisible and
// the fallback dead code — with it dbus-send waits for the reply and exits
// non-zero on an error. A reply that has not come within launchTimeout is a
// hand-off (runLaunch detaches rather than kills), so the xdg-open fallback
// fires only on a prompt error reply, never on a slow service. The URI is
// percent-encoded via net/url so spaces and specials survive; a
// comma-containing path skips D-Bus entirely, because dbus-send splits array
// items on commas and would send two mangled URIs as a SUCCESSFUL call.
func revealFile(path string) error {
	if !strings.Contains(path, ",") {
		uri := (&url.URL{Scheme: "file", Path: path}).String()
		if err := runLaunch("dbus-send", "--session", "--print-reply",
			"--dest=org.freedesktop.FileManager1", "--type=method_call",
			"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems",
			"array:string:"+uri, "string:"); err == nil {
			return nil
		}
	}
	return runLaunch("xdg-open", filepath.Dir(path))
}
