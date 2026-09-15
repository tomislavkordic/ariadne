//go:build darwin

package main

import (
	"os"
	"path/filepath"
)

// chromiumCandidates lists the well-known macOS install paths of Chromium-family
// browsers, in preference order, under both /Applications and ~/Applications.
// Any of them can render HTML to PDF headlessly with --print-to-pdf — the
// out-of-process print path the desktop build needs, since WKWebView ignores
// JavaScript window.print(). Counterparts in chromium_linux.go /
// chromium_windows.go.
func chromiumCandidates() []string {
	rel := []string{
		"Google Chrome.app/Contents/MacOS/Google Chrome",
		"Chromium.app/Contents/MacOS/Chromium",
		"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"Brave Browser.app/Contents/MacOS/Brave Browser",
	}
	roots := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	var out []string
	for _, r := range roots {
		for _, b := range rel {
			out = append(out, filepath.Join(r, b))
		}
	}
	return out
}
