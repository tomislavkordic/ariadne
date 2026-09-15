package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"clew/internal/execfind"
	"clew/internal/sysproc"
	"clew/internal/textutil"
)

// findChromium returns the path to the first installed Chromium-family browser,
// or "" if none is present.
func findChromium() string { return execfind.First(chromiumCandidates()) }

// sweepStalePDFTemps removes .clew-pdf-* temps older than a day from dir —
// the leftovers of an export interrupted by a crash. See the call site.
func sweepStalePDFTemps(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, ".clew-pdf-*.pdf"))
	for _, m := range matches {
		if fi, err := os.Lstat(m); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > 24*time.Hour {
			os.Remove(m)
		}
	}
}

// browserStderrCap bounds the retained browser stderr — see textutil.CapWriter.
const browserStderrCap = 64 << 10 // 64 KiB

// htmlToPDF renders the self-contained HTML at htmlPath to dest using a headless
// Chromium browser. A throwaway --user-data-dir keeps it from clashing with the
// user's running browser profile; ctx bounds a render that never produces output.
//
// It renders to a temp file in dest's directory and renames it into place only
// once complete, so a pre-existing file at dest is never mistaken for our output
// and a failed render never leaves a half-written PDF there.
//
// Crucially it does NOT wait for the browser to exit: `--headless=new
// --print-to-pdf` writes the PDF in a second or two but on macOS frequently never
// terminates. Waiting on exit would hang until ctx's deadline and then report a
// failure despite a perfectly good PDF. Instead we poll the output until it ends
// with the PDF %%EOF trailer, then kill the browser's whole process group. If the
// browser exits first without a complete PDF, we fail fast rather than wait out ctx.
func htmlToPDF(ctx context.Context, browser, htmlPath, dest string) error {
	profile, err := os.MkdirTemp("", "clew-print-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)

	// Reap temps a crash stranded here on an earlier export: they live in the
	// USER's chosen directory (necessarily — the final rename must stay on one
	// filesystem), which no sweep of ~/.clew ever visits, so without this they
	// accumulate forever. Best-effort, with the same 24h age guard as
	// config.SweepTempFiles — a younger temp may belong to a concurrent export.
	sweepStalePDFTemps(filepath.Dir(dest))
	// Same directory as dest so the final rename is atomic (same filesystem).
	out, err := os.CreateTemp(filepath.Dir(dest), ".clew-pdf-*.pdf")
	if err != nil {
		return err
	}
	outPath := out.Name()
	out.Close()
	defer os.Remove(outPath) // no-op once renamed into place

	// Percent-encode the path into a proper file URL so a temp dir containing a
	// space or other reserved character (TMPDIR is not always tidy) can't produce
	// a malformed URL that the browser silently fails to load.
	pageURL := (&url.URL{Scheme: "file", Path: htmlPath}).String()
	cmd := exec.CommandContext(ctx, browser,
		"--headless=new",
		"--disable-gpu",
		"--disable-crashpad", // the crashpad handler can hang headless startup
		"--no-first-run",
		"--no-default-browser-check",
		"--user-data-dir="+profile,
		"--no-pdf-header-footer",
		"--print-to-pdf="+outPath,
		pageURL,
	)
	// Tree-terminable so the deferred kill takes the browser's renderer/GPU
	// helpers down with it, not just the parent process (sysproc). cmd.Cancel
	// kills the GROUP when ctx ends (exec's default kills only the parent):
	// the caller derives ctx from the app's own context, so a quit mid-render
	// takes the browser down from exec's watcher rather than relying on the
	// defer below — which never runs when the process exits. A quit that
	// outruns even that kill is the residual window.
	sysproc.Group(cmd)
	cmd.Cancel = func() error { return sysproc.KillTree(cmd) }
	// If a helper re-setsid's out of the group and keeps stderr open, it would
	// survive the group SIGKILL and cmd.Wait() would never return — hanging the
	// <-done in the cleanup defer forever. WaitDelay force-closes the inherited
	// pipes so Wait returns. Mirrors the agent adapter's guard.
	cmd.WaitDelay = 5 * time.Second
	// Capped for the same reason as the agent adapter's: a headless browser can
	// run for the whole render budget writing warnings, and only the head is ever
	// surfaced (Clip, 300 chars in fail()).
	stderr := textutil.CapWriter{Max: browserStderrCap}
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	// The browser (--headless=new) usually never exits on its own, so we don't
	// wait on it in the happy path — but whatever happens below, SIGKILL the
	// whole group and reap it so nothing lingers.
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	defer func() {
		// Skipped once Wait has returned (the browser exited and was reaped):
		// a group SIGKILL then could target a reused pid. This NARROWS the
		// window rather than closing it — the tree can still exit between the
		// select and the kill — which is acceptable: a pgid is not reusable
		// while any member lives.
		select {
		case <-done:
		default:
			_ = sysproc.KillTree(cmd)
			<-done
		}
	}()

	fail := func(reason string) error {
		// Rune-safe truncation: browser stderr embeds file paths, which routinely
		// contain multibyte characters (a byte-sliced cut would show mojibake).
		msg := textutil.Clip(stderr.String(), 300)
		if msg == "" {
			return fmt.Errorf("%s", reason)
		}
		return fmt.Errorf("%s: %s", reason, msg)
	}

	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fail("the browser did not produce a PDF in time")
		case <-done:
			// The browser exited before we saw a complete PDF. Re-check once (it
			// may have flushed the file just before exiting), otherwise report the
			// crash now instead of waiting out the timeout.
			if pdfComplete(outPath) {
				return finishPDF(outPath, dest)
			}
			return fail("the browser exited without producing a PDF")
		case <-ticker.C:
			if pdfComplete(outPath) {
				return finishPDF(outPath, dest)
			}
		}
	}
}

// pdfComplete reports whether path is a fully-written PDF. A valid PDF ends with
// the %%EOF trailer, so once it appears at the end of the file the render is
// done — even though the browser process may still be running. Reading only the
// tail avoids matching an intermediate %%EOF in a partially-written file.
// finishPDF moves the completed temp PDF into place with the export mode set
// explicitly. The two other export paths go through writeExport (0600); this one
// cannot — Chromium writes the file, and whether it truncates the 0600 temp in
// place or unlinks and recreates it at the browser's own umask is the browser's
// business, not a mode this app may rely on (TestHtmlToPDF's fake does the
// latter). Chmod first, then the atomic rename, so the destination never exists
// at a looser mode than exportPerm.
func finishPDF(outPath, dest string) error {
	if err := os.Chmod(outPath, exportPerm); err != nil {
		return err
	}
	return os.Rename(outPath, dest)
}

func pdfComplete(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false
	}
	n := int64(64)
	if fi.Size() < n {
		n = fi.Size()
	}
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, fi.Size()-n); err != nil {
		return false
	}
	return bytes.Contains(buf, []byte("%%EOF"))
}
