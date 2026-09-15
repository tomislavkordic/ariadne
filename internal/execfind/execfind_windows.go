//go:build windows

package execfind

import (
	"os"
	"path/filepath"
	"strings"
)

// Windows has no exec bit: executability is the extension. The fixed list
// mirrors the useful core of PATHEXT rather than consulting it — a machine
// with a hostile PATHEXT should not widen what this app treats as runnable.
var executableExts = []string{".exe", ".cmd", ".bat", ".com"}

// IsExecutable reports whether path is a regular file with an executable
// extension. Symlinks are followed by Stat.
func IsExecutable(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range executableExts {
		if ext == e {
			return true
		}
	}
	return false
}

// candidateNames tries the bare name (already carrying an extension, e.g. a
// full chrome.exe path) and each executable extension — npm installs the
// agent CLIs as .cmd shims on Windows.
func candidateNames(name string) []string {
	out := []string{name}
	for _, e := range executableExts {
		out = append(out, name+e)
	}
	return out
}
