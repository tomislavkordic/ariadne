//go:build !windows

package execfind

import "os"

// IsExecutable reports whether path is an executable regular file. Symlinks are
// followed by Stat, so a bin/foo → versions/x symlink counts.
func IsExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

func candidateNames(name string) []string { return []string{name} }
