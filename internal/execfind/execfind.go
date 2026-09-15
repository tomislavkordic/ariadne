// Package execfind locates executable files on disk. It is the shared primitive
// behind resolving the agent CLIs (internal/agent) and the headless PDF browser
// (package main): both pick the first runnable binary from a list of candidate
// locations, so the platform-split executability check lives here once rather
// than in each caller (unix: the exec bit; Windows: the extension).
package execfind

import "path/filepath"

// First returns the first path in paths that IsExecutable, or "". Empty entries
// are skipped.
func First(paths []string) string {
	for _, p := range paths {
		if p != "" && IsExecutable(p) {
			return p
		}
	}
	return ""
}

// InDirs returns the first executable <dir>/<name> variant, or "". Empty dirs
// are skipped. On Windows the name is tried with the executable extensions
// (claude installs as an npm shim, claude.cmd); elsewhere the bare name is the
// only variant.
func InDirs(dirs []string, name string) string {
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for _, n := range candidateNames(name) {
			if cand := filepath.Join(d, n); IsExecutable(cand) {
				return cand
			}
		}
	}
	return ""
}
