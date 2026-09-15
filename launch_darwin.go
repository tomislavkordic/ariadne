//go:build darwin

package main

// The macOS launchers, all via `open`. Counterparts in launch_linux.go /
// launch_windows.go; every call funnels through runLaunch (timeout + hidden
// console where that concept exists).

// openDir opens a directory in Finder.
func openDir(dir string) error { return runLaunch("open", dir) }

// openFileDefault opens a file with its type's default application. Only for
// files THIS APP wrote (an exported handbook, the log) — never repo content.
func openFileDefault(path string) error { return runLaunch("open", path) }

// openFileAsText opens a file as TEXT regardless of its type — the fallback
// for a cited repo file when no editor is configured or detectable. -t is the
// load-bearing flag: a cited .command/.app/.scpt is *viewed*, never executed.
func openFileAsText(path string) error { return runLaunch("open", "-t", path) }

// revealFile selects the file in Finder.
func revealFile(path string) error { return runLaunch("open", "-R", path) }
