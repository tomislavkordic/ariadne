package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"clew/internal/project"
	"clew/internal/report"
	"clew/internal/textutil"
)

// Reading back what PublishReport writes: the reports a team commits under
// <project>/.clew/reports/ travel with the clone, so a newcomer sees the team's
// vetted knowledge without paying to regenerate it.
//
// These are kept strictly apart from the local store. They are NOT copied into
// ~/.clew and never become Metas: a published file is untrusted repo content
// whose provenance is a parsed line of prose, while a Meta is something this app
// generated and can verify. The UI labels them accordingly.

const (
	// maxPublishedBytes caps one published file. Bodies are prose; the cap stops
	// a repo (hostile or just careless) from making the webview render an
	// unbounded blob. Mirrors the source viewer's maxViewBytes.
	maxPublishedBytes = 512 * 1024
	// maxPublishedListBytes caps what the LISTING reads of each file: the
	// provenance header (first 5 non-blank lines) and the title (first
	// heading within 40 lines) — a few KB. Reading every file to the full cap
	// on a hot path (refreshProject, after every run and head move) pulled up
	// to maxPublishedFiles × maxPublishedBytes through memory to show a title
	// and a staleness word. Only ReadPublishedReport reads to the full cap and
	// reports Truncated.
	maxPublishedListBytes = 64 * 1024
	// maxPublishedFiles caps the listing. A repo could commit thousands of
	// files into .clew/reports; the sidebar has no use for them and parsing
	// every one on each project switch would not be free.
	maxPublishedFiles = 200
)

// PublishedReport is one entry of the repo's published set, as the UI sees it.
type PublishedReport struct {
	report.Published
	Title string `json:"title"`
	// Path is repo-relative, for display and for "open in editor".
	Path string `json:"path"`
	// Skipped is set on the FIRST entry only (first after the sort, so it lands
	// on the row shown first), and only when maxPublishedFiles
	// cut the listing short: how many further .md files were not listed. The
	// codebase does not truncate silently anywhere else (capLines appends
	// "+N more", the prior: feed emits an omitted-marker), and a reader who
	// cannot tell that knowledge is missing is worse off than one who can.
	// Every candidate that survives the cap becomes an entry — an unreadable one
	// is listed with Unreadable set — so this counts the cap alone.
	Skipped int `json:"skipped,omitempty"`
	// Unreadable marks a file that is present but could not be read (bad modes,
	// a fifo, a symlinked entry). It is listed rather than dropped for the same
	// reason an unparseable header is: silently hiding a teammate's published
	// report is the worse failure, and hiding every one of them would render a
	// directory full of unreadable files as "this repo publishes nothing".
	// Such an entry carries no Body, provenance, or staleness.
	Unreadable bool `json:"unreadable,omitempty"`
}

// publishedDirForRead resolves <projectPath>/.clew/reports for READING, refusing
// a path that escapes the repo via symlinks.
//
// It deliberately does not create anything — unlike reportsDir, which is the
// write path. A repo with no published reports must simply come back empty, not
// have a directory made in someone's working tree as a side effect of opening a
// project. Returns ("", nil) when the directory does not exist.
func publishedDirForRead(projectPath string) (string, error) {
	root, err := filepath.EvalSymlinks(projectPath)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(projectPath, ".clew", "reports")
	real, err := filepath.EvalSymlinks(dir)
	if os.IsNotExist(err) {
		return "", nil // nothing published — not an error
	}
	if err != nil {
		return "", err
	}
	// A cloned repo can commit `.clew/reports -> /elsewhere` (or a symlinked
	// `.clew`); reading through it would pull arbitrary files off this machine
	// into the app and present them as the team's reports.
	if !withinRoot(root, real) {
		return "", fmt.Errorf("refusing to read: .clew/reports resolves outside the project")
	}
	return real, nil
}

// publishedEntry resolves a caller-supplied published file NAME to its path
// under the already-contained dir, and is the ONE place that decides what a
// name may address: every consumer of a published name — the reader, the
// listing, RevealPublished — goes through it, so a tightening here reaches all
// of them. name must be a bare file name; anything with a path separator is
// refused rather than joined, so a crafted name cannot walk out of the
// published directory. Only a regular file is admitted (Lstat, so a symlink is
// judged as itself): a fifo would block the read, and a symlinked entry could
// point outside the checked directory. The FileInfo is Lstat's — a reader that
// opens the path re-checks the opened handle (readPublishedFile), since the
// two name the path twice.
func publishedEntry(dir, name string) (string, os.FileInfo, error) {
	if name != filepath.Base(name) || strings.ContainsAny(name, `/\`+"\x00") {
		return "", nil, fmt.Errorf("invalid published report name %q", name)
	}
	full := filepath.Join(dir, name)
	fi, err := os.Lstat(full)
	if err != nil {
		return "", nil, err
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", name)
	}
	return full, fi, nil
}

// readPublishedFile reads one published doc under dir, capped at max bytes
// (maxPublishedBytes for the reader, maxPublishedListBytes for the listing).
// The name is admitted by publishedEntry — bare, regular file.
func readPublishedFile(dir, name string, max int) (string, bool, error) {
	full, fi, err := publishedEntry(dir, name)
	if err != nil {
		return "", false, err
	}
	// Bound the read itself, not the result. A repo can commit a huge .md, and
	// os.ReadFile would pull all of it into memory before any cap applied —
	// once per file, for up to maxPublishedFiles files, every time a project
	// opens. LimitReader stops at one byte past the cap: enough for CutClean to
	// see that it overflowed, never more than that regardless of file size.
	f, err := os.Open(full)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	// Re-check on the OPENED handle: the Lstat above and this Open name the
	// path twice, so a symlink swapped in between would be followed. f.Stat
	// asks about the object actually opened — but a symlink's TARGET is a
	// regular file too, so the mode check alone closes only the fifo gap;
	// SameFile (device + inode) is what refuses a swapped-in link to a file
	// elsewhere.
	fi2, err := f.Stat()
	if err != nil || !fi2.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s is not a regular file", name)
	}
	if !os.SameFile(fi, fi2) {
		// Also the benign case: an atomic replace (a pull, an editor save)
		// between Lstat and Open — say so rather than "not a regular file".
		return "", false, fmt.Errorf("%s changed while being read — refresh to retry", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return "", false, err
	}
	// CutClean cuts on a line boundary (a fence or diff hunk split mid-line
	// renders broken) and trims a trailing partial rune.
	cut, truncated := textutil.CutClean(b, max)
	return string(cut), truncated, nil
}

// ListPublishedReports returns the reports committed under the project's
// .clew/reports, newest-provenance first, with each one's staleness against the
// current HEAD. An empty result means the repo publishes nothing — not an error.
//
// Headers only: entries carry no Body (see ReadPublishedReport for that), so the
// listing stays small no matter how much the repo publishes.
//
// Staleness is the point: a team's published overview can be hundreds of commits
// behind, and the reader needs to know that before trusting it. A published SHA
// that is not in this clone's history (rewritten, or from a fork) is reported as
// unknown rather than as zero commits behind.
func (a *App) ListPublishedReports(projectID string) ([]PublishedReport, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	dir, err := publishedDirForRead(p.Path)
	if err != nil {
		return nil, err
	}
	out := []PublishedReport{}
	if dir == "" {
		return out, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	// Count the candidates up front so "N more not shown" is an actual count
	// rather than "we stopped looking".
	candidates := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			candidates++
		}
	}
	behindBySHA := map[string]freshness{}
	// gitDown/skipped: as in ProjectStaleness — after git FAILS once (not
	// refuses), the remaining commits are marked unverified without asking,
	// since each ask costs the full gitTimeout against a repository that is
	// not answering.
	gitDown := false
	skipped := 0
	for _, e := range entries {
		if len(out) >= maxPublishedFiles {
			break
		}
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		body, _, rerr := readPublishedFile(dir, e.Name(), maxPublishedListBytes)
		if rerr != nil {
			// List it as unreadable instead of dropping it: one bad entry must
			// not hide the rest, and it must not vanish either — a directory
			// where every file is unreadable would otherwise be indistinguishable
			// from one that publishes nothing. Logged because it is a silent
			// degradation otherwise, which is what clew.log exists for.
			log.Printf("clew: published report %s is unreadable: %v", e.Name(), rerr)
			out = append(out, PublishedReport{
				Published:  report.Published{Name: e.Name()},
				Title:      strings.TrimSuffix(e.Name(), ".md"),
				Path:       filepath.Join(".clew", "reports", e.Name()),
				Unreadable: true,
			})
			continue
		}
		pub := report.ParsePublished(e.Name(), body)
		// Truncated is the READER's fact (ReadPublishedReport): the listing read
		// only the head of the file on purpose, so its cut says nothing about
		// the document.
		title := report.PublishedTitle(pub)
		// The listing is headers only. Keeping the bodies would ship the full
		// text of every published file over the bridge on each project open
		// (up to maxPublishedFiles of them) when the sidebar shows a title and
		// a staleness word; ReadPublishedReport is the single body path.
		pub.Body = ""
		if pub.SHA != "" {
			got, seen := behindBySHA[pub.SHA]
			if !seen {
				if gitDown {
					skipped++
					got = freshness{unverified: true}
				} else {
					got = a.publishedFreshness(a.appCtx(), p.Path, pub.SHA)
					gitDown = got.unverified
				}
				behindBySHA[pub.SHA] = got
			}
			pub.Behind, pub.SHAKnown, pub.Unverified = got.n, got.known, got.unverified
		}
		out = append(out, PublishedReport{
			Published: pub,
			Title:     title,
			Path:      filepath.Join(".clew", "reports", e.Name()),
		})
	}
	// Newest provenance first, so the freshest team knowledge reads first;
	// undated files (unparsed header) sort last, then by name for stability.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date
		}
		return out[i].Name < out[j].Name
	})
	if n := candidates - len(out); n > 0 && len(out) > 0 {
		out[0].Skipped = n // after sorting, so it lands on the row shown first
	}
	if skipped > 0 {
		log.Printf("clew: published reports for %s: git failed once, so %d further commit(s) were marked unverified without asking; the next refresh asks again", p.Name, skipped)
	}
	return out, nil
}

// VerifyPublishedReport checks a published report's file:line citations against
// the commit its provenance header names — the same check VerifyCitations runs
// for a report we generated, pointed at someone else's commit.
//
// This is what makes those citations safe to make clickable. The commit is a
// claim in untrusted repo content, so two things can go wrong and both are
// reported rather than papered over: the header may not parse at all (no commit
// to verify against), or it may name a commit this clone does not have
// (rewritten, or published from a fork). Either way SHAKnown is false and the
// caller must leave the citations as plain text — offering a click that lands on
// the wrong revision, or silently on HEAD, would be worse than not offering one.
//
// The file is re-read here rather than trusting a body passed in from the
// client, so provenance parsing stays in exactly one place.
func (a *App) VerifyPublishedReport(projectID, name string) (*CitationReport, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	pub, err := a.ReadPublishedReport(projectID, name)
	if err != nil {
		return nil, err
	}
	if !pub.ProvenanceOK || pub.SHA == "" {
		// Nothing to verify against; not an error — the reader still gets the doc.
		return &CitationReport{SHAKnown: false, Results: []CitationResult{}}, nil
	}
	// verifyBody resolves the ref first and reports SHAKnown=false when the
	// commit is absent, so a short SHA from a fork degrades instead of erroring.
	return verifyBody(a.appCtx(), p.Path, pub.SHA, pub.Body)
}

// freshness is a published commit's relation to HEAD in three honest states:
// known (Behind counts), gone from this clone (git's own refusal — a verdict),
// or UNVERIFIED (an infrastructure failure: a timeout, a wedged repository).
// The last two must not read alike: "commit not in history" is a claim about
// the repository, and a transient failure presented as that claim is exactly
// the "didn't look" verdict the staleness memo refuses to cache (app_staleness.go).
type freshness struct {
	n          int
	known      bool
	unverified bool
}

func (a *App) publishedFreshness(ctx context.Context, dir, sha string) freshness {
	// Live HEAD: nothing here is memoized, so there is no key to keep in step.
	n, err := a.behind(ctx, dir, sha, "HEAD")
	switch {
	case err == nil:
		a.freshnessWarned.Delete(sha) // answered again: the next failure is news
		return freshness{n: n, known: true}
	case project.IsGitRefusal(err):
		return freshness{}
	default:
		// Once per commit per process: a wedged repository lists every published
		// file on every refresh, and a line per file per refresh buries the log.
		if _, seen := a.freshnessWarned.LoadOrStore(sha, struct{}{}); !seen {
			log.Printf("clew: published report at %s: could not compare with HEAD (%v); freshness unverified (not repeated for this commit)", report.Short(sha), err)
		}
		return freshness{unverified: true}
	}
}

// ReadPublishedReport returns one published doc's body plus its provenance and
// staleness — the same treatment ListPublishedReports gives, for the single file
// the reader opened.
func (a *App) ReadPublishedReport(projectID, name string) (*PublishedReport, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	dir, err := publishedDirForRead(p.Path)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fmt.Errorf("this repository publishes no reports")
	}
	body, truncated, err := readPublishedFile(dir, name, maxPublishedBytes)
	if err != nil {
		return nil, err
	}
	pub := report.ParsePublished(name, body)
	pub.Truncated = truncated
	if pub.SHA != "" {
		f := a.publishedFreshness(a.appCtx(), p.Path, pub.SHA)
		pub.Behind, pub.SHAKnown, pub.Unverified = f.n, f.known, f.unverified
	}
	return &PublishedReport{
		Published: pub,
		Title:     report.PublishedTitle(pub),
		Path:      filepath.Join(".clew", "reports", name),
	}, nil
}

// RevealPublished selects a published file in the OS file manager — the
// counterpart of RevealReport for a teammate's committed doc. Same containment
// as every published read: the directory is checked for a symlink escape, and
// the name is admitted by publishedEntry (bare base name, regular file) — the
// same function the reader uses, so the two cannot drift apart.
func (a *App) RevealPublished(projectID, name string) error {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return err
	}
	dir, err := publishedDirForRead(p.Path)
	if err != nil {
		return err
	}
	if dir == "" {
		return fmt.Errorf("this repository publishes no reports")
	}
	full, _, err := publishedEntry(dir, name)
	if err != nil {
		return err
	}
	return revealFile(full)
}
