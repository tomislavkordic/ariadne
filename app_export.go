package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"clew/internal/atomicfile"
	"clew/internal/module"
	"clew/internal/report"
)

// ExportReport writes the report's raw source (.md/.mmd/.json) to a location the
// user picks via the native save dialog.
//
// Returns "saved" on a written file and "" when the dialog was cancelled, the
// same contract as ExportStatic and ExportPDF. Returning only an error would
// leave the caller unable to tell a cancel from a success — the UI would say
// nothing either way, and a failed write (read-only volume, full disk) would go
// on the floor silently.
func (a *App) ExportReport(projectID, id string) (string, error) {
	m, body, err := a.store.Get(projectID, id)
	if err != nil {
		return "", err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export report",
		DefaultFilename: fmt.Sprintf("%s-%s%s", m.ModuleID, report.Short(m.SHA), report.Ext(module.ReportKind(m.Kind))),
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := writeExport(dest, []byte(body)); err != nil {
		return "", err
	}
	return "saved", nil
}

// exportPerm is the mode every user-destination export lands with. 0600, matching
// the store, NOT the 0644 a bare os.WriteFile would leave: a report body embeds
// code excerpts, configuration the agent read, and — for security-map — a
// description of where this project's secrets and trust boundaries are. Exporting
// is "put a copy here", not "publish to everyone with an account on this
// machine"; the user can widen it, and cannot unwiden what already leaked.
//
// PublishReport is deliberately the exception at 0644: it writes INTO the repo
// for the team to commit, so readable-by-others is the entire point (and git
// records only the exec bit anyway).
const exportPerm = 0o600

// writeExport puts bytes at a user-chosen destination atomically and
// owner-only. Atomic because the alternative leaves a TRUNCATED file at a path
// the user picked and will hand to someone: os.WriteFile truncates first and
// then writes, so a failure mid-write yields a half-written handbook that still
// opens — the store has used temp+fsync+rename from the start for exactly this,
// and an export is the copy most likely to be read somewhere else. The temp file
// is created in the destination's own directory, so the rename never crosses a
// filesystem.
func writeExport(dest string, data []byte) error {
	return atomicfile.WriteFile(dest, data, exportPerm)
}

// PublishReport writes a report into the project repo as a committable Markdown
// doc at <project>/.clew/reports/<report-id>.md — a stable path, so re-publishing
// the same report updates that file in place (a clean git diff to review). Unlike
// ExportReport (raw body to any location the user picks), this is the deliberate
// "share with the team" path: a fixed in-repo location plus a provenance header
// (module, commit, date). Returns the repo-relative path written.
func (a *App) PublishReport(projectID, id string) (string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	m, body, err := a.store.Get(projectID, id)
	if err != nil {
		return "", err
	}
	dir, err := reportsDir(p.Path)
	if err != nil {
		return "", err
	}
	name := publishName(m.ReportID)
	if err := atomicfile.WriteFile(filepath.Join(dir, name), []byte(publishedDoc(m, body)), 0o644); err != nil {
		return "", err
	}
	return filepath.Join(".clew", "reports", name), nil
}

// reportsDir returns <projectPath>/.clew/reports (creating it) after confirming
// it does not resolve outside the project via symlinks — a cloned repo could
// commit `.clew -> /elsewhere` or `.clew/reports -> /elsewhere` to redirect a
// published report out of the tree. Like resolveCitation, containment is checked
// against symlink-resolved paths; unlike a read, a write must check BEFORE it
// creates anything.
//
// Order matters: os.MkdirAll follows a symlinked parent, so checking only after
// creation would already have created the reports directory at the symlink's
// target (verified: with `.clew -> /outside`, MkdirAll succeeds and creates
// /outside/reports) — the publish is refused, but the stray directory is
// created outside the repo. So every existing path component is resolved and
// checked first, then created, then re-checked (the final check also closes the
// gap where a symlink appears between the check and the mkdir).
func reportsDir(projectPath string) (string, error) {
	return clewSubdir(projectPath, "reports", "publish")
}

// clewSubdir is the one symlink-safe way to CREATE <projectPath>/.clew/<sub>
// for a write into the repo — publishing a report (reportsDir) and scaffolding
// a project module (CreateModuleTemplate) both go through it, so a repo that
// commits `.clew -> /elsewhere` cannot redirect either. `verb` names the action
// in the refusal ("refusing to publish: …").
func clewSubdir(projectPath, sub, verb string) (string, error) {
	root, err := filepath.EvalSymlinks(projectPath)
	if err != nil {
		return "", err
	}
	// Resolve-and-check each component that already exists, outermost first. A
	// component that does not exist yet can't escape — MkdirAll will create it
	// as a real directory under an already-verified parent.
	clew := filepath.Join(projectPath, ".clew")
	dir := filepath.Join(clew, sub)
	for _, p := range []string{clew, dir} {
		real, rerr := filepath.EvalSymlinks(p)
		if os.IsNotExist(rerr) {
			continue
		}
		if rerr != nil {
			return "", rerr
		}
		if !withinRoot(root, real) {
			return "", fmt.Errorf("refusing to %s: %s resolves outside the project", verb, filepath.Base(p))
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !withinRoot(root, real) {
		return "", fmt.Errorf("refusing to %s: .clew/%s resolves outside the project", verb, sub)
	}
	return dir, nil
}

// publishName turns a report ID into a safe single-segment Markdown filename.
func publishName(reportID string) string {
	name := filepath.Base(reportID)
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "report"
	}
	return name + ".md"
}

// publishedDoc renders a stored report as a self-describing Markdown doc: a
// provenance line (module, commit, date) over the body. Mermaid and JSON bodies
// are fenced under the title so they render on GitHub; Markdown bodies (which
// already carry their own heading) pass through verbatim.
func publishedDoc(m report.Meta, body string) string {
	var b strings.Builder
	// A dirty-tree note goes AFTER the date, so report.provenanceRe (which
	// anchors only module/commit/date and lets the surrounding prose drift) still
	// parses the header. This is the surface where the caveat matters most: a
	// teammate reading a committed doc has no other way to learn that it also
	// reflects work that was never committed.
	dirtyNote := ""
	if m.Dirty {
		dirtyNote = " (generated from a working tree with uncommitted changes, so it may describe work not in that commit)"
	}
	fmt.Fprintf(&b, "> _Generated by Ariadne — module `%s`, commit `%s`, %s%s. Regenerate and re-publish to refresh._\n\n",
		m.ModuleID, report.Short(m.SHA), m.CreatedAt.Format("2006-01-02"), dirtyNote)
	switch module.ReportKind(m.Kind) {
	case module.KindMermaid:
		fmt.Fprintf(&b, "# %s\n\n```mermaid\n%s\n```\n", m.Title, strings.TrimSpace(body))
	case module.KindJSON:
		fmt.Fprintf(&b, "# %s\n\n```json\n%s\n```\n", m.Title, strings.TrimSpace(body))
	default:
		b.WriteString(strings.TrimRight(body, "\n"))
		b.WriteString("\n")
	}
	return b.String()
}

// ExportStatic writes a self-contained HTML export (built by the frontend from
// the rendered report) to a user-chosen path.
// Returns "saved" on write, "" when the save dialog was cancelled (so the UI can
// confirm a real export and stay silent on cancel — mirrors ExportPDF).
func (a *App) ExportStatic(projectID, id, html string) (string, error) {
	m, _, err := a.store.Get(projectID, id)
	if err != nil {
		return "", err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export as web page",
		DefaultFilename: fmt.Sprintf("%s-%s.html", m.ModuleID, report.Short(m.SHA)),
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := writeExport(dest, []byte(html)); err != nil {
		return "", err
	}
	return "saved", nil
}

// ExportHandbook writes a whole-project onboarding handbook — one self-contained
// HTML page bundling the latest report per area, assembled and rendered on the
// frontend — to a user-chosen path. Returns "saved" on write, "" on cancel
// (mirrors ExportStatic).
func (a *App) ExportHandbook(projectID, html string) (string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export onboarding handbook",
		DefaultFilename: fmt.Sprintf("%s-handbook.html", p.Name),
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := writeExport(dest, []byte(html)); err != nil {
		return "", err
	}
	return "saved", nil
}

// ExportHandbookPDF renders the same handbook HTML the frontend builds to a PDF
// (headless Chromium, or the browser-⌘P fallback). A whole handbook is larger
// than one report, so it gets a longer render budget than ExportPDF.
func (a *App) ExportHandbookPDF(projectID, html string) (string, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	return a.htmlToPDFFile(html, "Export handbook as PDF",
		fmt.Sprintf("%s-handbook.pdf", p.Name), 120*time.Second)
}

// ExportPDF renders a report to a PDF the user picks via the save dialog. The
// frontend passes the same self-contained HTML it builds for ExportStatic; we
// print it out of process with a headless Chromium browser, because WKWebView
// ignores JavaScript window.print() so nothing prints from inside the app.
// When no Chromium browser is installed, it falls back to opening the
// print-ready page in the default browser for a manual ⌘P → Save as PDF.
//
// It returns a status the frontend turns into feedback: "saved" (a PDF was
// written to the chosen path), "browser" (fell back to opening the page for a
// manual save), or "" (the user cancelled the save dialog).
func (a *App) ExportPDF(projectID, id, html string) (string, error) {
	m, _, err := a.store.Get(projectID, id)
	if err != nil {
		return "", err
	}
	return a.htmlToPDFFile(html, "Export as PDF",
		fmt.Sprintf("%s-%s.pdf", m.ModuleID, report.Short(m.SHA)), 60*time.Second)
}

// htmlToPDFFile renders a self-contained HTML string to a user-chosen .pdf via
// headless Chromium, falling back to opening the print-ready page in the default
// browser (⌘P → Save as PDF) when no Chromium is installed. Shared by the
// single-report export and the whole-project handbook. Returns "saved" on a
// written PDF, "browser" on the fallback, or "" if the user cancels the dialog.
func (a *App) htmlToPDFFile(html, dialogTitle, defaultName string, timeout time.Duration) (string, error) {
	tmp, err := os.CreateTemp("", "clew-pdf-*.html")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(html); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return "", err
	}
	tmp.Close()

	browser := findChromium()
	if browser == "" {
		// No headless renderer: open the print-ready page in the default
		// browser so the user can ⌘P → Save as PDF. `open` returns before the
		// browser has read the file, so we deliberately leave it in place (the
		// OS reaps its temp dir).
		if err := openFileDefault(tmpPath); err != nil {
			return "", err
		}
		return "browser", nil
	}
	defer os.Remove(tmpPath)

	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           dialogTitle,
		DefaultFilename: defaultName,
	})
	if err != nil {
		return "", err
	}
	if dest == "" {
		return "", nil // cancelled
	}
	// appCtx, not a.ctx: Wails never cancels its lifecycle context, so a quit
	// mid-render would leave the browser running — and --headless=new
	// frequently never exits on its own (pdf.go). shutdown cancels appCtx,
	// which kills the browser's whole group through cmd.Cancel.
	ctx, cancel := context.WithTimeout(a.appCtx(), timeout)
	defer cancel()
	if err := htmlToPDF(ctx, browser, tmpPath, dest); err != nil {
		return "", err
	}
	return "saved", nil
}

// ExportAnswer saves one Q&A answer as a Markdown file — the only knowledge
// the app produces that otherwise cannot be kept. The header carries the same
// provenance discipline reports get: which project, when, and the question it
// answers — a saved answer found in a folder a month later must say what it
// is. Returns "saved" or "" for a canceled dialog, like every exporter here.
func (a *App) ExportAnswer(projectID, question, answer string) (string, error) {
	proj, err := a.projects.Get(projectID)
	if err != nil {
		return "", err
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export answer",
		DefaultFilename: fmt.Sprintf("%s-answer.md", proj.Name),
	})
	if err != nil || dest == "" {
		return "", err
	}
	doc := fmt.Sprintf("> _Q&A about %s — asked %s, saved from Ariadne. Answers are generated and were current for the repository state at the time of asking._\n\n**Q:** %s\n\n%s\n",
		proj.Name, time.Now().Format("2006-01-02"), question, answer)
	if err := writeExport(dest, []byte(doc)); err != nil {
		return "", err
	}
	return "saved", nil
}
