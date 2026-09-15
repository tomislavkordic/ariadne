// Package atomicfile writes files crash-safely: a torn or interrupted write
// leaves the previous contents intact rather than a truncated file. Used for
// every JSON registry and report sidecar under ~/.clew, where a half-written
// projects.json or config.json would otherwise fail to parse and, via the
// startup must(), keep the app from launching.
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// WriteFile writes data to path atomically: it writes a temp file in the same
// directory, fsyncs it, renames it over path, then fsyncs the directory. os.Rename
// is atomic on POSIX (and MoveFileEx(REPLACE_EXISTING) on Windows, the closest
// equivalent NTFS offers), so a reader ever sees only the old file or the complete
// new one — never a partial write. perm is applied to the final file (on Windows
// only the read-only bit is expressible; ~/.clew privacy there rests on the
// per-user profile ACL instead of modes). The directory fsync below is best-effort
// by design, which is also what makes it safe on Windows, where directory handles
// refuse Sync.
//
// The trailing directory fsync is what makes the rename itself durable, not just
// atomic. Without it a power loss can lose the directory entry while keeping the
// file data, and the pair of writes in report.Store.Save is where that matters:
// Save writes the body and THEN the sidecar, relying on the order to guarantee
// that a crash can only ever strand a body (invisible to List, reclaimed by
// SweepOrphans). If the two renames could land out of order, a crash could instead
// leave a sidecar with no body — a report that lists in the sidebar and errors on
// open, which nothing sweeps because SweepOrphans deliberately never deletes a
// body's metadata. Ordering the renames durably keeps that one-directional
// guarantee true, so the store's crash story stays the one its comments describe.
func WriteFile(path string, data []byte, perm os.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// On any error path, drop the temp file; after a successful rename it is
	// already gone, so the Remove simply no-ops.
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpName, path); err != nil {
		return err
	}
	// Persist the directory entry the rename just created. Best-effort: the data is
	// already durable and the rename already atomic, so a filesystem that refuses
	// to open or sync a directory (some network mounts) must not turn a completed
	// write into a reported failure — err is deliberately left nil here.
	if dir, derr := os.Open(filepath.Dir(path)); derr == nil {
		_ = dir.Sync()
		dir.Close()
	}
	return nil
}

// SetAside moves a corrupt file out of the way as <path>.invalid, keeping the
// user's bytes for inspection. A second corruption must not overwrite the first
// set-aside — that is the one copy of whatever was there — so when .invalid is
// already taken the suffix carries a timestamp. Returns the destination.
func SetAside(path string) (string, error) {
	dst := path + ".invalid"
	if _, err := os.Lstat(dst); err == nil {
		dst = fmt.Sprintf("%s.invalid.%d", path, time.Now().UnixNano())
	}
	return dst, os.Rename(path, dst)
}
