package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"clew/internal/agent"
	"clew/internal/project"
)

// --- projects ---

type ProjectInfo struct {
	project.Project
	HeadSHA string `json:"head_sha"`
	// Missing says the registered folder is not there any more (moved,
	// deleted, an unmounted volume). The picker lists such a project like any
	// other — its reports are still stored and it is still removable — but
	// marks it, because an empty HeadSHA alone cannot tell "folder gone" from
	// "repository with no commits yet".
	Missing bool `json:"missing,omitempty"`
}

// ListProjects returns every registered project with its current HEAD.
//
// HeadSHAQuick, not HeadSHA: this walks all projects in sequence on the startup
// path, so it has exactly the hazard the head watcher documents — one wedged
// repository (stale index.lock, unresponsive network mount) would hold the whole
// list for the full 60s gitTimeout, with the window already up and empty. A
// missing SHA degrades to "" here anyway, so the short deadline costs nothing.
func (a *App) ListProjects() ([]ProjectInfo, error) {
	out := []ProjectInfo{}
	for _, p := range a.projects.List() {
		if err := probeFolder(p.Path, folderProbeTimeout, os.Stat); err != nil {
			// No git call for a folder that is not there: the answer is known,
			// and a stat is cheap on a MISSING path (ENOENT is immediate). It
			// is NOT cheap on a hung network mount — there it blocks for as
			// long as the kernel does, and Go cannot cancel it — so the probe
			// is bounded (probeFolder): a folder that has not answered within
			// the head poll's own deadline is listed as missing for this call
			// rather than holding the whole picker.
			out = append(out, ProjectInfo{Project: p, Missing: true})
			continue
		}
		sha, _ := project.HeadSHAQuick(a.appCtx(), p.Path)
		out = append(out, ProjectInfo{Project: p, HeadSHA: sha})
	}
	return out, nil
}

// AddProject registers a git repository chosen via the native directory dialog.
// Nothing runs automatically — every module is on demand.
func (a *App) AddProject() (*ProjectInfo, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose a git repository"})
	if err != nil || dir == "" {
		return nil, err
	}
	p, err := a.projects.Add(dir)
	if err != nil {
		return nil, err
	}
	// HeadSHAQuick for the same reason ListProjects uses it: this is a bound
	// call, and a wedged repo (unresponsive network mount) must stall the add
	// flow for seconds, not the full git timeout. The SHA is best-effort here
	// either way.
	sha, _ := project.HeadSHAQuick(a.appCtx(), p.Path)
	return &ProjectInfo{Project: p, HeadSHA: sha}, nil
}

// RelocateProject points a registered project at a folder chosen via the
// native directory dialog — the repository moved or was renamed — keeping its
// id, so its stored reports, marks and threads stay attached (project.Registry
// .Relocate). A cancelled dialog returns nil, nil like AddProject.
func (a *App) RelocateProject(id string) (*ProjectInfo, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Choose the repository's new location"})
	if err != nil || dir == "" {
		return nil, err
	}
	return a.relocateProject(id, dir)
}

// relocateProject is RelocateProject after the dialog, so a test can drive it.
// The staleness memo is dropped like RemoveProject's: it is keyed by HEAD, so
// it would stay correct, but a path change is the one moment the memo's
// project could be a different clone, and one dropped entry costs a rev-list.
func (a *App) relocateProject(id, dir string) (*ProjectInfo, error) {
	p, err := a.projects.Relocate(id, dir)
	if err != nil {
		return nil, err
	}
	a.staleMu.Lock()
	delete(a.staleCache, id)
	a.staleMu.Unlock()
	sha, _ := project.HeadSHAQuick(a.appCtx(), p.Path)
	return &ProjectInfo{Project: p, HeadSHA: sha}, nil
}

// RemoveProject unregisters a repository. Its reports stay on disk on purpose —
// makeID is path-deterministic, so re-adding the repo at the SAME path restores
// them (a repo that moved is relocated instead, see RelocateProject) — but the
// in-memory staleness memo is dropped, mirroring the frontend's forgetProjectPrefs
// clearing that project's localStorage keys. Nothing else ever evicts a memo (it
// is keyed by project and only replaced when that project's HEAD moves), so a
// removed project's entry would otherwise sit there for the process lifetime.
func (a *App) RemoveProject(id string) error {
	if err := a.projects.Remove(id); err != nil {
		return err
	}
	a.staleMu.Lock()
	delete(a.staleCache, id)
	a.staleMu.Unlock()
	return nil
}

// OpenPath opens a file cited in a report (repo-relative) at a line —
// VS Code with --goto for line accuracy, else the OS default handler.
// The path is validated to resolve inside the project (see resolveCitation),
// since it originates from agent-generated report text.
func (a *App) OpenPath(projectID, relPath string, line int) error {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return err
	}
	target, err := resolveCitation(a.appCtx(), p.Path, relPath)
	if err != nil {
		return err
	}
	return a.openInEditor(target, line)
}

// openInEditor opens an ABSOLUTE path in the user's editor: the configured
// editor_command first (re-read per call, so a Settings change applies without
// a restart), then VS Code, then macOS `open -t`.
//
// Binaries named without a path are found with agent.LookPathUser — the login
// shell's PATH and the well-known install directories, not only the PATH this
// process inherited. A packaged app launched from Finder inherits launchd's
// minimal PATH (the problem internal/agent/resolve.go documents for the agent
// CLIs), so exec.LookPath("code") failed there and "Open in editor" fell to
// TextEdit on a machine with VS Code installed, while a configured `zed
// {file}` failed at exec; under `wails dev` neither showed.
//
// Split out of OpenPath so the module scaffold can reuse it. The two callers
// differ in what they may open, and that difference stays with them: OpenPath
// resolves an agent-authored citation inside a project (resolveCitation guards
// the traversal), while the scaffold passes a path it just created itself. This
// helper takes the path as already-vetted and only decides *how* to open it.
func (a *App) openInEditor(target string, line int) error {
	a.cfgMu.Lock()
	tmpl := a.cfg.EditorCommand
	a.cfgMu.Unlock()
	if argv := editorArgv(tmpl, target, line); len(argv) > 0 {
		if !strings.ContainsRune(argv[0], filepath.Separator) {
			bin, ok := agent.LookPathUser(argv[0])
			if !ok {
				return fmt.Errorf("editor command %q: not found on PATH (the login shell's included) — set its full path in Settings → Tools", argv[0])
			}
			argv[0] = bin
		}
		return runLaunch(argv[0], argv[1:]...)
	} else if strings.TrimSpace(tmpl) != "" {
		// A template that tokenised to nothing usable (argv[0] a placeholder —
		// only possible by hand-editing config.json; SaveSettings refuses it)
		// falls back to the auto-detected editor, audibly.
		log.Printf("clew: editor_command %q is not usable (its command is a placeholder); opening with the default editor instead", tmpl)
	}
	if code, ok := agent.LookPathUser("code"); ok {
		loc := target
		if line > 0 {
			loc = fmt.Sprintf("%s:%d", target, line)
		}
		return runLaunch(code, "--goto", loc)
	}
	// No VS Code on PATH: open as TEXT, never by type association — a cited
	// .command/.bat/.desktop must be *viewed*, not executed. Per-platform in
	// launch_*.go; on Linux this fails closed (no portable as-text opener).
	return openFileAsText(target)
}

// editorArgv expands the configured editor template into argv, or returns nil
// when no template is set (the caller then auto-detects).
//
// Substitution happens AFTER tokenising, never before: the file path comes from
// an agent-authored citation and can contain spaces, so expanding first and
// splitting after would break one argument into several. It is also why the
// result is exec'd directly rather than handed to a shell — with no shell there
// is no metacharacter in a path that can become syntax.
//
// {line} resolves to 1 when the caller has no line (opening a whole file), so a
// template like `zed {file}:{line}` can't produce a trailing-colon path that
// some editors reject.
// A template whose COMMAND token is itself a placeholder returns nil too — the
// caller logs and falls back to the auto-detected editor.
func editorArgv(tmpl, file string, line int) []string {
	fields := tokenizeCommand(tmpl)
	if len(fields) == 0 {
		return nil
	}
	// validateSettings refuses a placeholder command token where it is typed;
	// this is the same check for a hand-edited config.json — "{file}" as the
	// command would exec the cited repository file.
	if strings.Contains(fields[0], "{file}") || strings.Contains(fields[0], "{line}") {
		return nil
	}
	if line < 1 {
		line = 1
	}
	sawFile := false
	argv := make([]string, 0, len(fields)+1)
	for _, f := range fields {
		if strings.Contains(f, "{file}") {
			sawFile = true
		}
		f = strings.ReplaceAll(f, "{file}", file)
		f = strings.ReplaceAll(f, "{line}", strconv.Itoa(line))
		argv = append(argv, f)
	}
	if !sawFile {
		// A template that never names the file still has to open it; appending is
		// the only placement that is right for every editor.
		argv = append(argv, file)
	}
	return argv
}

// tokenizeCommand splits a command template on whitespace, honouring "double
// quotes" so an editor living under a path with spaces can be written plainly.
// Deliberately not a full shell lexer: there is no shell here, so anything it
// would add (globs, variables, pipes) is not meaningful.
func tokenizeCommand(s string) []string {
	var out []string
	var cur strings.Builder
	quoted, has := false, false
	flush := func() {
		if has {
			out = append(out, cur.String())
			cur.Reset()
			has = false
		}
	}
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
			has = true // `""` is a deliberate empty argument
		case !quoted && (r == ' ' || r == '\t' || r == '\n'):
			flush()
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	flush()
	return out
}

// OpenExternal opens an http(s) URL in the user's default browser. Links inside
// report/Q&A bodies are agent-generated from an untrusted repo, so the frontend
// routes clicks here instead of letting them navigate the WKWebView — which
// holds the Go bridge — away from the app. Non-http(s) schemes are refused.
func (a *App) OpenExternal(rawURL string) error {
	if err := externalURLOK(rawURL); err != nil {
		return err
	}
	runtime.BrowserOpenURL(a.ctx, rawURL)
	return nil
}

// externalURLOK admits only http(s) URLs. Split out from OpenExternal for the
// same reason resolveCitation is split out of OpenPath: the guard is the part
// worth testing, and it can't be exercised through the bound method without
// handing a URL to the real system browser. Scheme comparison is
// case-insensitive because url.Parse does not normalize it and "JavaScript:" is
// the same scheme to a browser as "javascript:".
func externalURLOK(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return nil
	}
	return fmt.Errorf("refusing to open non-http(s) URL")
}

// withinRoot reports whether p is root itself or a path beneath it.
//
// This is the shared containment PRIMITIVE, and deliberately the only shared
// part. Three callers resolve a path against a repo and then ask it — and they
// are not variants of one function, they differ where it counts:
//
//	resolveCitation      a FILE, agent-named, with a unique-suffix fallback
//	reportsDir           a DIR on the WRITE path: checks each existing component,
//	                     creates, then re-checks (closing the create-time gap)
//	publishedDirForRead  the same dir on the READ path: creates NOTHING, and an
//	                     absent directory is ("", nil), not an error
//
// Folding them together would collapse a handful of lines and lose exactly the
// asymmetry that makes each correct — a read path that creates a directory in
// someone's working tree is a bug, and a write path that skips the post-mkdir
// re-check is a hole. A FOURTH caller should call this and own its own
// resolve/create policy rather than reaching for one of the three above.
func withinRoot(root, p string) bool {
	return p == root || strings.HasPrefix(p, root+string(os.PathSeparator))
}

// resolveCitation turns a report-cited (repo-relative, agent-generated) path
// into the absolute file to open, refusing anything that escapes the project.
// It guards twice: lexically (filepath.Clean neutralizes ../ and absolute
// paths joined under root), then — because Clean is purely textual — by
// resolving symlinks and re-checking, so a link inside the repo cannot point
// the editor at a file outside it. Split out from OpenPath so the guard is
// unit-testable without launching an editor.
func resolveCitation(ctx context.Context, repoPath, relPath string) (string, error) {
	root, err := filepath.Abs(repoPath)
	if err != nil {
		return "", err
	}
	target := filepath.Clean(filepath.Join(root, relPath))
	if !withinRoot(root, target) {
		return "", fmt.Errorf("refusing to open path outside the project: %s", relPath)
	}
	if _, err := os.Stat(target); err != nil {
		// A bare/partial citation (api.go) may uniquely match a deeper
		// tracked file (internal/api/api.go), and an absolute/repo-prefixed
		// one folds onto the checkout's own path; open that if unambiguous.
		files, lerr := project.ListFiles(ctx, repoPath)
		match, ok := project.ResolveUniqueIn(repoPath, files, filepath.ToSlash(relPath))
		if lerr != nil || !ok {
			return "", fmt.Errorf("%s not found in the repository", relPath)
		}
		target = filepath.Join(root, filepath.FromSlash(match))
	}
	// Resolve symlinks on both sides (the repo path itself may be symlinked,
	// e.g. under /var → /private/var on macOS) and re-check containment.
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !withinRoot(realRoot, realTarget) {
		return "", fmt.Errorf("refusing to open path that resolves outside the project: %s", relPath)
	}
	return realTarget, nil
}

// --- repo explorer ---

// RepoInfo backs the sidebar's git explorer.
type RepoInfo struct {
	Branches []string         `json:"branches"` // local and remote-tracking (origin/<name>)
	Current  string           `json:"current"`  // "HEAD" when detached
	Commits  []project.Commit `json:"commits"`
	// DefaultBase is origin's default branch as a remote-tracking ref
	// ("origin/main"), or "" — the Review a branch dialog's first guess for
	// the base (project.DefaultBase).
	DefaultBase string `json:"default_base,omitempty"`
}

func (a *App) RepoExplorer(projectID string) (*RepoInfo, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	branches, current, err := project.Branches(a.appCtx(), p.Path)
	if err != nil {
		return nil, err
	}
	commits, err := project.Commits(a.appCtx(), p.Path, 30)
	if err != nil {
		return nil, err
	}
	return &RepoInfo{Branches: branches, Current: current, Commits: commits, DefaultBase: project.DefaultBase(a.appCtx(), p.Path)}, nil
}

// CheckoutRef switches the project's working tree to a branch or
// commit. Refuses on a dirty tree; the head watcher broadcasts the
// resulting HEAD change to the UI.
func (a *App) CheckoutRef(projectID, ref string) error {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return err
	}
	return project.Checkout(a.appCtx(), p.Path, ref)
}
