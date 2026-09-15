package main

import (
	"context"
	"errors"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"clew/internal/project"
	"clew/internal/report"
)

// --- citation verification ---

// CitationResult is the verification status of one file:line citation,
// checked against the commit the report was generated at.
type CitationResult struct {
	File string `json:"file"`
	Line int    `json:"line"`
	// Status is "ok" | "missing" | "out_of_range" | "unverified". "unverified"
	// means the check did not complete, for either of two reasons: the document
	// cited more distinct files than maxVerifiedFiles allows us to spend git on,
	// or the tree listing that resolves a bare citation failed. It is
	// deliberately NOT folded into "missing" — the citation may well be perfect,
	// and calling an unchecked citation broken is the same lie in the other
	// direction.
	Status   string `json:"status"`
	Lines    int    `json:"lines"`              // the file's line count at the SHA (0 when missing)
	Resolved string `json:"resolved,omitempty"` // the full path a bare/partial citation uniquely resolved to
}

// CitationReport summarizes citation verification for a single report.
// SHAKnown is false when the generation commit is no longer in history
// (rewritten/force-pushed), which makes the citations unverifiable.
//
// OK + Broken + Unverified == Total. Unverified is its own count rather than
// part of Broken so the UI can never present "we didn't check" as "this is
// wrong" — see maxVerifiedFiles.
type CitationReport struct {
	SHA        string           `json:"sha"`
	SHAKnown   bool             `json:"sha_known"`
	Total      int              `json:"total"`
	OK         int              `json:"ok"`
	Broken     int              `json:"broken"`
	Unverified int              `json:"unverified"`
	Results    []CitationResult `json:"results"`
}

// Bounds for the two SWEEPS — full-text search and the reverse citation index.
// Unlike every other read here, these open every stored report of a project
// rather than one the user named, so their cost is a property of how long the
// project has been used: retention caps runs per report IDENTITY, not the number
// of identities, so each deep-dive topic and each subject keeps its own history
// and the total body volume grows without limit. Unbounded, these would be the
// one exception to the bounded-ingest invariant (docs/invariants/08) — and
// search runs on a debounced keystroke.
//
// Two ceilings, the same split internal/project/git.go makes: per-body, so one
// pathological report cannot be read whole into memory, and per-SWEEP, so a
// thousand ordinary ones cannot either. Both are far above any real report (agent
// markdown runs to tens of KB), and both are DISCLOSED rather than silently
// applied — a sweep that stopped early is not a sweep that found nothing.
const (
	maxScanBodyBytes  = 2 << 20  // 2 MiB per report body
	maxScanTotalBytes = 48 << 20 // 48 MiB per sweep
)

// maxVerifiedFiles bounds how many DISTINCT cited paths one document may spend
// git subprocesses on. Verification costs a sequential `git show` per distinct
// path (two, when a bare citation has to be resolved against the tree), and the
// citations come from untrusted content: a report is agent output shaped by
// whatever repository it was pointed at, and a PUBLISHED doc is a file the repo
// simply committed. The read of that file is capped at maxPublishedBytes, but
// half a megabyte of "a1.go:1 a2.go:1 …" is still tens of thousands of distinct
// paths — and verification fires automatically when the doc is opened, with no
// progress indicator and no way to cancel a bound method.
//
// So this is the same bound the feeds already carry, applied to the dimension
// that matters here: not bytes kept, not bytes read, but SUBPROCESSES SPAWNED
// (see the maxAuthorshipDirs note in internal/project/git.go — the identical
// trap, one directory-shortlog per top-level directory). 200 is far above any
// honest report: the largest built-in module output cites a few dozen paths.
//
// The budget is spent on git work, not on results — a citation to a path already
// verified still gets its status, since answering it costs nothing.
const maxVerifiedFiles = 200

// VerifyCitations checks every file:line citation in a markdown report
// against the commit the report was generated at (Meta.SHA): does the file
// exist there, and does it have the cited line? This catches citations the
// agent got wrong or hallucinated. Non-markdown reports carry no prose
// citations and return an empty (Total 0) report.
func (a *App) VerifyCitations(projectID, reportID string) (*CitationReport, error) {
	m, body, err := a.store.Get(projectID, reportID)
	if err != nil {
		return nil, err
	}
	if m.Kind != "markdown" {
		return &CitationReport{SHA: m.SHA, SHAKnown: true, Results: []CitationResult{}}, nil
	}
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	return verifyBody(a.appCtx(), p.Path, m.SHA, body)
}

// VerifyText checks the citations in an arbitrary body — a Q&A answer —
// against the working tree's HEAD, the state the agent read when it wrote
// the answer. Lets follow-up answers carry the same verified, clickable
// citations as reports. HEAD is read with the 5s HeadSHAQuick like every other
// app-layer HEAD read: this runs on a debounced keystroke, and a rev-parse
// that has not answered in 5s is wedged.
func (a *App) VerifyText(projectID, body string) (*CitationReport, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	head, err := project.HeadSHAQuick(a.appCtx(), p.Path)
	if err != nil {
		return nil, err
	}
	return verifyBody(a.appCtx(), p.Path, head, body)
}

// verifyBody is the shared core: classify each distinct file:line citation
// in body against the repo at path's given sha (does the file exist, does
// it have the line?), resolving bare/partial citations to a unique deeper
// path. SHAKnown is false when sha is no longer in history.
//
// The git work it does is bounded by maxVerifiedFiles distinct paths, because
// the citations come from untrusted content and each new path costs a
// subprocess. Citations past that budget come back with status "unverified" —
// present and counted, but not checked.
func verifyBody(ctx context.Context, path, sha, body string) (*CitationReport, error) {
	return verifyBodyWith(ctx, path, sha, body, project.FileLinesAt)
}

// linesAtFunc is project.FileLinesAt's shape — the one git read verifyBody
// makes per cited path, and the seam a test uses to make git FAIL (not refuse),
// the branch a real repository cannot be made to take on demand.
type linesAtFunc func(ctx context.Context, dir, sha, path string) (int, bool, error)

// errCiteGitDown stands in for the reads verifyBody stopped making after git
// failed once — its cause is the earlier failure, which is what gets logged.
var errCiteGitDown = errors.New("skipped: git already failed while verifying this document")

func verifyBodyWith(ctx context.Context, path, sha, body string, linesAt linesAtFunc) (*CitationReport, error) {
	out := &CitationReport{SHA: sha, SHAKnown: true, Results: []CitationResult{}}
	if _, err := project.ResolveRef(ctx, path, sha); err != nil {
		// SHAKnown=false is a VERDICT ("this commit was rewritten out of
		// history"), so only git's own refusal may set it. An infrastructure
		// failure — cancellation, a timeout on a wedged repo — is an error:
		// mapping it to the verdict would state, about a commit sitting right
		// there, that it is gone.
		if !project.IsGitRefusal(err) {
			return nil, err
		}
		out.SHAKnown = false
		return out, nil
	}

	// Dedupe by file:startline (the key the frontend matches on), keeping
	// the widest range end so `x.go:20` and `x.go:20-999` verify together.
	type key struct {
		file string
		line int
	}
	end := map[key]int{}
	var order []key
	for _, c := range report.ExtractCitations(body) {
		k := key{c.File, c.Line}
		if e, ok := end[k]; !ok {
			end[k] = c.End
			order = append(order, k)
		} else if c.End > e {
			end[k] = c.End
		}
	}

	// Per cited path: line count at the SHA (-1 = unresolved) and, when the
	// exact path was absent but a unique suffix match exists, the path it
	// resolved to. `atSHA` (all tracked files at the commit) is listed
	// lazily on the first miss so clean reports pay nothing.
	type fileInfo struct {
		lines    int
		resolved string
		// unknown marks a path we could not finish checking (the tree listing
		// failed, so the bare/partial resolution step never ran). Distinct from
		// lines < 0, which means we DID look and the path is genuinely absent.
		unknown bool
	}
	cache := map[string]fileInfo{}
	var atSHA []string
	listed := false
	listErr := false
	// gitDown: git FAILED once in this call — not a refusal (an absent path is
	// git's answer), not the caller's cancellation (which aborts), and not the
	// ingest ceiling (project.ErrOverCeiling: git answered, about one file).
	// A wedged repository — a stale index.lock, an unmounted volume — does not
	// answer the next question either, and each ask costs the full gitTimeout;
	// verification fires on report open, with up to maxVerifiedFiles new paths
	// to ask about. After the first failure every remaining NEW path is
	// reported unverified WITHOUT a subprocess and the count is logged once;
	// the next open asks again. Same rule as ProjectStaleness and
	// ListPublishedReports.
	gitDown := false
	skipped := 0
	// failed classifies a git error from one of the three reads below: true
	// when it is the kind that predicts the next read fails too.
	failed := func(err error) bool {
		return err != nil && ctx.Err() == nil && !errors.Is(err, project.ErrOverCeiling)
	}

	for _, k := range order {
		info, done := cache[k.file]
		if !done {
			// Out of git budget for new paths (see maxVerifiedFiles). Report the
			// citation as unverified rather than dropping it: the reader still sees
			// every citation the document made, and the badge says how many went
			// unchecked instead of quietly implying the rest were all fine.
			if len(cache) >= maxVerifiedFiles {
				out.Results = append(out.Results, CitationResult{
					File: k.file, Line: k.line, Status: "unverified",
				})
				out.Total++
				out.Unverified++
				continue
			}
			var n int
			var exists bool
			var ferr error
			if gitDown {
				skipped++
				ferr = errCiteGitDown
			} else {
				n, exists, ferr = linesAt(ctx, path, sha, k.file)
			}
			if ferr != nil {
				// One unreadable path must not destroy the whole report. Returning
				// the error here would discard up to 199 perfectly good verdicts
				// because ONE cited file tripped something — and the trigger is
				// real, not theoretical: FileLinesAt refuses a file past the 8MiB
				// ingest ceiling rather than return a short line count, so a report
				// that happens to cite one big generated or vendored file would lose
				// its entire citation badge. "unverified" already exists for exactly
				// this shape of answer (we could not check), and it is counted apart
				// from broken so the badge's denominator stays honest.
				//
				// A canceled caller is the one case that still aborts: every
				// remaining path would fail identically, and a report of 200
				// "unverified" would present a canceled request as a completed check
				// that found nothing verifiable. Same rule as project.Authorship.
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if !gitDown {
					log.Printf("clew: could not check %s at %s (%v); reporting that citation unverified rather than missing", k.file, report.Short(sha), ferr)
					gitDown = failed(ferr)
				}
				info = fileInfo{lines: -1, unknown: true}
				cache[k.file] = info
				out.Results = append(out.Results, CitationResult{
					File: k.file, Line: k.line, Status: "unverified",
				})
				out.Total++
				out.Unverified++
				continue
			}
			if exists {
				info = fileInfo{lines: n}
			} else {
				info = fileInfo{lines: -1}
				if !listed {
					var lerr error
					atSHA, lerr = project.ListFilesAt(ctx, path, sha)
					listed = true
					// The listing is what turns an absent EXACT path into a resolved
					// one, so losing it does not mean the citation is broken — it means
					// the check could not be completed. Reporting "missing" here would
					// state, in red, that a file the reader can open is not in the
					// commit. It is a real failure mode rather than a theoretical one:
					// gitOut REFUSES a partial answer past its 8MiB ceiling precisely so
					// ResolveUnique can never call an ambiguous path unique, so a big
					// enough repository fails this listing by design (a damaged object
					// store does too).
					if lerr != nil {
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						listErr = true
						log.Printf("clew: listing files at %s failed (%v); citations whose exact path is absent will be reported unverified rather than missing", report.Short(sha), lerr)
						// A listing git refused at a commit it resolved (a damaged
						// object store) will not answer `git show` either.
						gitDown = failed(lerr)
					}
				}
				// A bare/partial citation (api.go) may uniquely match a
				// deeper path (internal/api/api.go), and an absolute or
				// repo-prefixed one folds onto the tracked path it ends
				// with; resolve either if so.
				if match, ok := project.ResolveUniqueIn(path, atSHA, k.file); ok {
					// Same degradation discipline as the exact-path read
					// above: the listing says this file EXISTS, so a failed
					// read (the 8MiB ceiling, a transient error) means "could
					// not check", never "missing" — and a canceled caller
					// aborts rather than fabricating a completed verdict.
					var n2 int
					var ex2 bool
					var ferr2 error
					if gitDown {
						ferr2 = errCiteGitDown
					} else {
						n2, ex2, ferr2 = linesAt(ctx, path, sha, match)
					}
					switch {
					case ferr2 != nil:
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						if !gitDown {
							log.Printf("clew: could not check %s (resolved from %s) at %s (%v); reporting that citation unverified rather than missing", match, k.file, report.Short(sha), ferr2)
							gitDown = failed(ferr2)
						}
						info.unknown = true
					case ex2:
						info = fileInfo{lines: n2, resolved: match}
					}
				} else if listErr {
					// Absent exact path, and the resolution step never ran. We know
					// less than "missing" claims.
					info.unknown = true
				}
			}
			cache[k.file] = info
		}
		res := CitationResult{File: k.file, Line: k.line, Resolved: info.resolved}
		switch {
		case info.unknown:
			res.Status = "unverified"
		case info.lines < 0:
			res.Status = "missing"
		case max(k.line, end[k]) > info.lines:
			res.Status, res.Lines = "out_of_range", info.lines
		default:
			res.Status, res.Lines = "ok", info.lines
		}
		out.Results = append(out.Results, res)
		out.Total++
		switch res.Status {
		case "ok":
			out.OK++
		case "unverified":
			out.Unverified++
		default:
			out.Broken++
		}
	}
	if skipped > 0 {
		log.Printf("clew: verifying citations at %s: git failed once, so %d further path(s) were reported unverified without asking; the next open asks again", report.Short(sha), skipped)
	}
	return out, nil
}

// --- reverse citation index ("what do my reports say about this file?") ---

// FileMention is one place a stored report refers to a repo file — the report,
// the cited line, and the prose around it.
type FileMention struct {
	ReportID  string    `json:"report_id"`
	Title     string    `json:"title"`
	ModuleID  string    `json:"module_id"`
	SHA       string    `json:"sha"`
	CreatedAt time.Time `json:"created_at"`
	Cite      string    `json:"cite"` // the token as written in the report, e.g. "engine.go:42" — the find seed
	Line      int       `json:"line"`
	Snippet   string    `json:"snippet"`
}

// FileIndexEntry groups every report mention of one repo file — the inverse of
// a report's citation list. Path is the file the citations resolve to.
type FileIndexEntry struct {
	Path     string        `json:"path"`
	Count    int           `json:"count"`   // total mentions
	Reports  int           `json:"reports"` // distinct reports
	Mentions []FileMention `json:"mentions"`
}

// FileIndex is the reverse citation index plus the sweep's own honesty bit.
// Partial is a property of the SWEEP, not of any entry, and it lives on the
// RESULT rather than riding the first entry precisely so it survives an EMPTY
// one: every body unreadable (or a query-shaped budget exhaustion) must not
// render each tracked file as "no mentions" with no trace that nothing was
// actually read. The UI says "some reports weren't fully scanned", because
// "no mentions" and "we stopped looking" are different answers and only one
// of them is a coverage gap.
type FileIndex struct {
	Entries []FileIndexEntry `json:"entries"`
	// Partial: the sweep did not read every report in full — the per-sweep
	// budget ran out, a body was cut at maxScanBodyBytes, or a body could not
	// be read at all.
	Partial bool `json:"partial"`
}

// scanBudget tracks a sweep's remaining read allowance. remaining() shrinks the
// per-body cap as the total is consumed, so the LAST report scanned is bounded by
// what is left rather than getting a fresh 2 MiB; done() stops the walk. Nothing
// is silently dropped — both callers surface partial on their first result.
type scanBudget struct {
	spent   int
	partial bool
}

func (b *scanBudget) remaining() int {
	left := maxScanTotalBytes - b.spent
	if left > maxScanBodyBytes {
		return maxScanBodyBytes
	}
	return left
}

// done reports that the sweep must stop. It also records that stopping made the
// answer partial: a walk cut short has not seen the reports it never opened.
func (b *scanBudget) done() bool {
	if b.remaining() > 0 {
		return false
	}
	b.partial = true
	return true
}

// FileMentions builds the reverse citation index for a project: for every file
// cited by any markdown report, the reports that cite it and the prose around
// each citation. Bare/partial citations (engine.go) resolve to their unique
// full path (internal/run/engine.go) against the current tree, so all forms of
// a path group together — matching how the in-report citation badges resolve.
// Non-markdown reports carry no prose citations. Only the NEWEST run of each
// report identity (report id + subject) is indexed: the store keeps up to
// max_runs_per_module runs per identity, and counting superseded runs would
// show "3 mentions · 3 reports" for one report generated three times — the
// dialog's "what your reports say" means the current knowledge base, the same
// run the sidebar and the handbook take as representing a report. Entries are
// sorted most-mentioned first; each entry's mentions are newest-report first.
func (a *App) FileMentions(projectID string) (*FileIndex, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	metas, err := a.store.List(projectID) // newest first
	if err != nil {
		return nil, err
	}
	// Best-effort: without the listing the index still builds, but citations
	// that need resolution stay under their literal form (bare names split from
	// full paths). Degrading is fine; degrading silently is not.
	files, lerr := project.ListFiles(a.appCtx(), p.Path) // HEAD-tracked files
	if lerr != nil {
		log.Printf("clew: listing tracked files for the citation index failed (%v); citations will index under their literal form", lerr)
	}
	fileSet := make(map[string]bool, len(files))
	for _, f := range files {
		fileSet[f] = true
	}
	// Resolve a citation's path — bare, partial, or absolute/repo-prefixed —
	// to a unique tracked file, cached since the same token recurs across
	// reports. Folding matters for the INDEX, not just verification: an
	// unfolded alias splits a file's mention count into two entries. An exact
	// tracked path is kept as-is (ResolveUnique would reject it when it's also
	// a suffix of a deeper path); an unresolved token stays under its literal
	// form.
	resolved := map[string]string{}
	resolve := func(f string) string {
		if r, ok := resolved[f]; ok {
			return r
		}
		r := f
		if !fileSet[f] {
			if match, ok := project.ResolveUniqueIn(p.Path, files, f); ok {
				r = match
			}
		}
		resolved[f] = r
		return r
	}

	index := map[string]*FileIndexEntry{}
	var order []string
	var budget scanBudget
	seenIdentity := map[string]bool{} // metas are newest first, so the first run per identity is the current one
	for _, m := range metas {
		if m.Kind != "markdown" {
			continue
		}
		if key := m.ReportID + "\x00" + m.Subject; seenIdentity[key] {
			continue
		} else {
			seenIdentity[key] = true
		}
		if budget.done() {
			break
		}
		body, cut, rerr := a.store.ReadHead(m, budget.remaining())
		if rerr != nil {
			// A body that can't be read is a report the sweep never saw — its
			// citations must not read as absent, so the answer is partial.
			budget.partial = true
			continue
		}
		budget.spent += len(body)
		budget.partial = budget.partial || cut
		seen := map[string]bool{} // one mention per distinct token within a report
		for _, c := range report.ExtractCitationsWithContext(body) {
			cite := c.File + ":" + strconv.Itoa(c.Line)
			if c.End > c.Line {
				cite += "-" + strconv.Itoa(c.End)
			}
			if seen[cite] {
				continue
			}
			seen[cite] = true
			path := resolve(c.File)
			e := index[path]
			if e == nil {
				e = &FileIndexEntry{Path: path}
				index[path] = e
				order = append(order, path)
			}
			e.Mentions = append(e.Mentions, FileMention{
				ReportID:  m.ID,
				Title:     m.Title,
				ModuleID:  m.ModuleID,
				SHA:       m.SHA,
				CreatedAt: m.CreatedAt,
				Cite:      cite,
				Line:      c.Line,
				Snippet:   c.Snippet,
			})
		}
	}

	out := make([]FileIndexEntry, 0, len(order))
	for _, path := range order {
		e := index[path]
		e.Count = len(e.Mentions)
		reps := map[string]bool{}
		for _, mn := range e.Mentions {
			reps[mn.ReportID] = true
		}
		e.Reports = len(reps)
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Path < out[j].Path
	})
	return &FileIndex{Entries: out, Partial: budget.partial}, nil
}

// --- global content search (command palette) ---

// SearchHit is one report whose body contains the query, with the first
// matching line for context.
type SearchHit struct {
	ReportID string `json:"report_id"`
	Title    string `json:"title"`
	ModuleID string `json:"module_id"`
	Line     int    `json:"line"`
	Snippet  string `json:"snippet"`
}

// SearchResult is the content search's hits plus the sweep's honesty bit — on
// the RESULT, not the first hit, so an empty answer can still say "we stopped
// reading" (see FileIndex.Partial for the full reasoning). Partial covers
// every way the sweep can leave a report unread: budget, byte cut, unreadable
// body, or the hit cap.
type SearchResult struct {
	Hits    []SearchHit `json:"hits"`
	Partial bool        `json:"partial"`
}

// SearchReports finds the first line of each of a project's reports that
// contains query (case-insensitive) — a content search across the whole
// knowledge base for the command palette. One hit per report IDENTITY (report
// id + subject), from its newest run only — the same rule FileMentions
// applies: the store keeps history, and a superseded run's line offered
// beside its successor's is the same knowledge twice, crowding the hit cap
// with what the reader has already moved past. Newest-first, capped so a
// broad query stays cheap.
func (a *App) SearchReports(projectID, query string) (*SearchResult, error) {
	needle := strings.ToLower(strings.TrimSpace(query))
	hits := []SearchHit{}
	if needle == "" {
		return &SearchResult{Hits: hits}, nil
	}
	metas, err := a.store.List(projectID)
	if err != nil {
		return nil, err
	}
	seenIdentity := map[string]bool{}
	var budget scanBudget
	// Partial covers EVERY way the sweep can leave a report unread — the
	// per-body byte cut, the total byte budget (done() records that itself),
	// an unreadable body, and the hit cap below. A cap that exits silently
	// would present a truncated result as a complete one, which is the exact
	// confusion Partial exists to prevent.
	for idx, m := range metas {
		if key := m.ReportID + "\x00" + m.Subject; seenIdentity[key] {
			continue // a superseded run of an identity already searched
		} else {
			seenIdentity[key] = true
		}
		if budget.done() {
			break
		}
		body, cut, err := a.store.ReadHead(m, budget.remaining())
		if err != nil {
			budget.partial = true // this report's lines were never seen
			continue
		}
		budget.spent += len(body)
		budget.partial = budget.partial || cut
		// One lowercase pass per body, split alongside the original: lowering
		// never touches a newline, so the two line lists align, and the snippet
		// comes from the original line. Per-line ToLower allocated once per
		// line of up to 48 MiB on every debounced keystroke.
		lines := strings.Split(body, "\n")
		lower := strings.Split(strings.ToLower(body), "\n")
		for i, line := range lines {
			if i >= len(lower) || !strings.Contains(lower[i], needle) {
				continue
			}
			snip := strings.TrimSpace(line)
			if r := []rune(snip); len(r) > 120 {
				snip = string(r[:120]) + "…"
			}
			hits = append(hits, SearchHit{
				ReportID: m.ID, Title: m.Title, ModuleID: m.ModuleID,
				Line: i + 1, Snippet: snip,
			})
			break // first match per report
		}
		if len(hits) >= 40 {
			if idx < len(metas)-1 {
				budget.partial = true // stopped collecting with reports unread
			}
			break
		}
	}
	return &SearchResult{Hits: hits, Partial: budget.partial}, nil
}

// --- source viewer ---

// maxViewBytes caps the file content the in-app read-only source viewer loads.
// Cited source files are far smaller in practice; the cap bounds a pathological
// or generated file so the webview never renders an unbounded blob.
const maxViewBytes = 512 * 1024

// FileView is a repo file's content at a specific commit, for the read-only
// source viewer that opens when a file:line citation is clicked. Path is the
// resolved tracked path (a bare/partial citation like api.go resolves to
// internal/api/api.go); SHA echoes the commit actually read (an empty request
// SHA resolves to HEAD). Exists is false when the path is absent at that commit
// or the commit is no longer in history — the UI then offers "open in editor"
// (the working-tree file) instead. Truncated is true when Content hit the cap.
type FileView struct {
	Path   string `json:"path"`
	SHA    string `json:"sha"`
	Exists bool   `json:"exists"`
	// CommitKnown says the commit is still in this clone's history. Exists is
	// false both for a path absent at a known commit and for a commit that is
	// gone, and the viewer must word those apart: "the file isn't there at that
	// commit" is a claim only a known commit supports.
	CommitKnown bool `json:"commit_known"`
	Truncated   bool `json:"truncated"`
	// MaxBytes is the ceiling Content was read under, so the viewer can state the
	// limit it is actually showing rather than keeping its own copy of the number.
	// A literal in the footer would be a claim about a value the UI cannot see,
	// and goes quietly false the moment either side changes.
	MaxBytes int    `json:"max_bytes"`
	Content  string `json:"content"`
}

// ViewFile loads a repo file's content at a commit for the in-app viewer. An
// empty sha resolves to HEAD (Q&A citations are HEAD-scoped; a report citation
// passes the report's own SHA), so a citation always renders against the commit
// it belongs to and its line matches. The cited path is resolved the same way
// citation verification resolves it — the exact tracked path, else a unique
// bare/partial suffix match (so api.go and internal/api/api.go agree). A path
// absent at the commit, or a commit no longer in history, returns Exists=false
// rather than an error, so the UI can fall back to the external editor.
func (a *App) ViewFile(projectID, sha, path string) (*FileView, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	if sha == "" {
		// The 5s HeadSHAQuick, like every other app-layer HEAD read: a click
		// on a citation must not hold the viewer for the full gitTimeout.
		if sha, err = project.HeadSHAQuick(a.appCtx(), p.Path); err != nil {
			return nil, err
		}
	}
	out := &FileView{SHA: sha, Path: path, MaxBytes: maxViewBytes}
	if _, err := project.ResolveRef(a.appCtx(), p.Path, sha); err != nil {
		// Only git's own refusal means the commit is gone (→ the UI's
		// open-in-editor fallback); an infrastructure failure is an error,
		// not a verdict about the commit.
		if !project.IsGitRefusal(err) {
			return nil, err
		}
		return out, nil // commit gone from history → not viewable here (CommitKnown false)
	}
	out.CommitKnown = true
	content, exists, truncated, err := project.FileAt(a.appCtx(), p.Path, sha, path, maxViewBytes)
	if err != nil {
		return nil, err
	}
	if !exists {
		// A bare/partial citation (api.go) may name a unique deeper tracked
		// path (internal/api/api.go), and an absolute or repo-prefixed one
		// the tracked path it ends with; resolve as verifyBody does.
		files, lerr := project.ListFilesAt(a.appCtx(), p.Path, sha)
		if lerr != nil {
			// Degrading is right (the UI falls back to "Open in editor");
			// degrading silently is not — same rule as verifyBody's listing.
			log.Printf("clew: listing files at %s for the source viewer failed (%v); citation %q stays unresolved", report.Short(sha), lerr, path)
		} else {
			if match, ok := project.ResolveUniqueIn(p.Path, files, path); ok {
				c2, ex2, tr2, ferr := project.FileAt(a.appCtx(), p.Path, sha, match, maxViewBytes)
				switch {
				case ferr != nil:
					// Same rule as verifyBody's resolved read: the UI falls back
					// to "Open in editor", and the log says why.
					log.Printf("clew: reading %s (resolved from %q) at %s for the source viewer failed (%v); offering the editor instead", match, path, report.Short(sha), ferr)
				case ex2:
					out.Path, content, exists, truncated = match, c2, true, tr2
				}
			}
		}
	}
	out.Content, out.Exists, out.Truncated = content, exists, truncated
	return out, nil
}
