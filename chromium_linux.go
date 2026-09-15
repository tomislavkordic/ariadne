//go:build linux

package main

import "os/exec"

// chromiumCandidates: on Linux the Chromium-family browsers live on PATH under
// distro-varying names, so LookPath does the discovery; the /usr/bin fallbacks
// cover a launcher-started app with a stripped PATH. Same preference order as
// the other platforms.
func chromiumCandidates() []string {
	var out []string
	for _, name := range []string{
		"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
		"microsoft-edge", "brave-browser",
	} {
		if p, err := exec.LookPath(name); err == nil {
			out = append(out, p)
		}
		out = append(out, "/usr/bin/"+name)
	}
	return out
}
