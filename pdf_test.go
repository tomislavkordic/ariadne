package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPdfComplete(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// A file ending in the %%EOF trailer is complete.
	if !pdfComplete(write("done.pdf", "%PDF-1.4\n...body...\n%%EOF\n")) {
		t.Error("a file ending in the EOF trailer should be complete")
	}
	// A tiny file (shorter than the tail window) still works.
	if !pdfComplete(write("tiny.pdf", "%%EOF")) {
		t.Error("a short file ending in the EOF trailer should be complete")
	}
	// A partially-written file (no trailer yet) is not complete.
	if pdfComplete(write("partial.pdf", "%PDF-1.4\n...still writing...")) {
		t.Error("a file without the EOF trailer must not be complete")
	}
	// Empty and missing files are not complete.
	if pdfComplete(write("empty.pdf", "")) {
		t.Error("an empty file must not be complete")
	}
	if pdfComplete(filepath.Join(dir, "missing.pdf")) {
		t.Error("a missing file must not be complete")
	}
}

func TestChromiumCandidatesShape(t *testing.T) {
	c := chromiumCandidates()
	if len(c) == 0 {
		t.Fatal("expected candidate paths")
	}
	// Every candidate must be an absolute path ending in the browser binary.
	for _, p := range c {
		if !filepath.IsAbs(p) {
			t.Errorf("candidate not absolute: %q", p)
		}
	}
}

// htmlToPDF takes the browser as a parameter, so a fake one (a shell script)
// exercises the render loop without a real Chromium. Two paths matter: the
// browser writes a PDF then lingers (like --headless=new) → success + reaped;
// and the browser exits without output → fail FAST, not after the ctx timeout.
func TestHtmlToPDF(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}
	dir := t.TempDir()
	html := filepath.Join(dir, "in.html")
	if err := os.WriteFile(html, []byte("<html><body>x</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Writes a %%EOF-terminated file to the --print-to-pdf path, then lingers.
	// The output is REPLACED, not written into: rm + recreate at 0644 is the
	// mode a browser that unlinks-and-creates leaves behind, so the 0600 the
	// temp file was created with is gone by the time finishPDF runs and only
	// its own chmod can bring the export to exportPerm (asserted below).
	good := write("good.sh", `#!/bin/sh
for a in "$@"; do case "$a" in --print-to-pdf=*) out="${a#--print-to-pdf=}";; esac; done
rm -f "$out"
printf '%%PDF-1.4\n%%%%EOF\n' > "$out"
chmod 644 "$out"
sleep 30
`)
	// Exits immediately without producing anything.
	bad := write("bad.sh", "#!/bin/sh\nexit 1\n")

	// Happy path: completes quickly and the lingering process is reaped by the defer.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dest := filepath.Join(dir, "out.pdf")
	if err := htmlToPDF(ctx, good, html, dest); err != nil {
		t.Fatalf("happy path: %v", err)
	}
	if b, err := os.ReadFile(dest); err != nil || !strings.Contains(string(b), "%%EOF") {
		t.Errorf("dest missing or incomplete: %v", err)
	}
	// Invariant 22: every user-destination export lands at exportPerm. The
	// browser wrote the file at 0644 (above), so this is finishPDF's chmod.
	if fi, err := os.Stat(dest); err != nil {
		t.Errorf("stat dest: %v", err)
	} else if fi.Mode().Perm() != exportPerm {
		t.Errorf("dest mode = %o, want %o (finishPDF must chmod before the rename)", fi.Mode().Perm(), exportPerm)
	}

	// Crash path: must fail fast on process exit, NOT wait out the ctx deadline.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel2()
	start := time.Now()
	if err := htmlToPDF(ctx2, bad, html, filepath.Join(dir, "out2.pdf")); err == nil {
		t.Error("crash path should return an error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("crash path took %v — should fail fast on browser exit, not wait for ctx", elapsed)
	}
}
