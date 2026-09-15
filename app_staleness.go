package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"clew/internal/project"
)

// Staleness reports the facts of how stored reports compare to HEAD — no
// materiality verdict (whether the staleness matters is a judgment left to
// the reader; a file-diff heuristic can't decide it reliably, and a verdict
// trains false trust — see the "staleness = facts, not a verdict" note in
// CLAUDE.md). Behind/Ahead compare the single newest report (the knowledge
// high-water mark, what "What changed?" digests from); StaleReports/StaleSHAs
// cover the whole set: a report is stale when HEAD has commits it never saw
// (rev-list reportSHA..HEAD > 0).
type Staleness struct {
	LatestSHA string `json:"latest_sha"`
	HeadSHA   string `json:"head_sha"`
	Behind    int    `json:"behind"`
	Ahead     int    `json:"ahead"`
	// TotalReports/StaleReports count report IDENTITIES (report id + subject)
	// by their NEWEST run — what the reader sees as "reports". Counting every
	// stored run made the banner say "7 of 7 reports predate HEAD" over three
	// reports, and kept a regenerated report's superseded runs counted as stale
	// forever. StaleSHAs still covers EVERY run: the sidebar marks old runs
	// with it, and the dashboard's bulk action keys on the newest run's SHA.
	TotalReports int      `json:"total_reports"`
	StaleReports int      `json:"stale_reports"`
	StaleSHAs    []string `json:"stale_shas"`
	// The THIRD state, as the published pane has it: git could not answer for
	// these (a timeout, a wedged repository) — a failure, not a verdict. Counted
	// and listed apart from stale so the banner and the dashboard can say
	// "freshness unverified" and keep them OUT of the paid bulk regenerate,
	// instead of reading "we could not check" as "predates HEAD". Git's own
	// refusal (a SHA gone from history) stays stale: that IS an answer.
	UnverifiedReports int      `json:"unverified_reports"`
	UnverifiedSHAs    []string `json:"unverified_shas"`
	// LatestGone: git REFUSES the newest report's commit — it is not in this
	// clone's history (rewritten, force-pushed, a shallow clone). That is a
	// verdict, not a failure: the identity counts as stale and its SHA is
	// memoized as such, like any other refused SHA in the per-report loop,
	// while Behind/Ahead stay 0 because no range from a commit git does not
	// know can be counted. Said as its own fact so the banner states it
	// instead of "0 behind" (which reads as current) or "freshness unverified"
	// (which is the failure state, and would stay up for as long as that
	// report is the newest — every refresh refuses the same SHA). A git
	// FAILURE on the same comparison still fails the whole call.
	LatestGone bool `json:"latest_gone"`
}

// staleMemo caches "is this report's commit behind HEAD?" for one project at one
// HEAD. Whether a given commit is behind a given HEAD is immutable, so the only
// thing that can invalidate the whole set is HEAD moving — at which point the
// map is dropped wholesale rather than aged out per entry.
//
// This exists because ProjectStaleness costs one git subprocess per DISTINCT
// stored report SHA (measured ~8.5ms each), and that count grows with use: the
// retention cap bounds runs per report identity (25 by default), not the number
// of identities, so a well-used project reaches several hundred distinct commits
// and a single refresh spends seconds of sequential git. refreshProject calls it
// on project switch, checkout, delete, every run:done, and every HEAD change the
// 5s watcher observes; the frontend's 250ms debounce coalesces bursts but cannot
// make the individual call cheaper. Without this memo the app gets measurably
// slower the longer a project is used — the opposite of what it is for.
//
// Rejected alternative: one `git rev-list HEAD` into an ancestor set, replacing
// N subprocesses with 1. That command prints every reachable commit — one SHA per
// line, so tens of MB on a large repository — and git reads are bounded at
// ingest (project.maxGitOutput), which means the read would not merely be large:
// past the ceiling gitOut REFUSES a partial answer, so staleness would fail
// outright on exactly the big repositories the optimization is for. A bounded slow
// path beats a fast one that breaks at scale.
//
// What is NOT fixed: the first call for a project at a new HEAD still pays the
// full sequential cost. That is once per HEAD change rather than once per
// refresh, which is the difference between a cost and a leak.
type staleMemo struct {
	head  string
	bySHA map[string]bool
}

// staleLookup reports a cached staleness verdict for (project, head, sha).
// Deliberately an accessor pair rather than "hand out the map and let the caller
// walk it": Wails dispatches bound methods on multiple goroutines, so two
// concurrent ProjectStaleness calls would otherwise read and write one map
// unsynchronized. Locking per entry also keeps the mutex off the git
// subprocesses, so a slow project cannot block another project's refresh.
func (a *App) staleLookup(projectID, head, sha string) (stale bool, ok bool) {
	a.staleMu.Lock()
	defer a.staleMu.Unlock()
	m := a.staleCache[projectID]
	if m == nil || m.head != head {
		return false, false
	}
	stale, ok = m.bySHA[sha]
	return stale, ok
}

// staleRecord stores a verdict, dropping the whole memo when HEAD has moved.
func (a *App) staleRecord(projectID, head, sha string, stale bool) {
	a.staleMu.Lock()
	defer a.staleMu.Unlock()
	if a.staleCache == nil {
		a.staleCache = map[string]*staleMemo{}
	}
	m := a.staleCache[projectID]
	if m == nil || m.head != head {
		m = &staleMemo{head: head, bySHA: map[string]bool{}}
		a.staleCache[projectID] = m
	}
	m.bySHA[sha] = stale
}

// CommitsSince counts how many commits HEAD is ahead of sinceSHA — the basis
// for the handbook's per-section freshness ("this section trails HEAD by N
// commits"). Returns -1 (no error) when sinceSHA is no longer in history
// (rewritten/force-pushed). The two outcomes are SEPARATE on purpose: git's
// own refusal is a definite answer a caller may act on, while an
// infrastructure failure (a timeout on a wedged repo) stays an error — a
// caller that treats the two alike would present "we could not check" as a
// verdict.
func (a *App) CommitsSince(projectID, sinceSHA string) (int, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return 0, err
	}
	n, err := project.BehindCount(a.appCtx(), p.Path, sinceSHA)
	if err != nil && project.IsGitRefusal(err) {
		return -1, nil // sinceSHA gone from history
	}
	return n, err
}

// behind is project.BehindCountTo, or the test seam (see App.behindCount).
// head is the commit to compare against: the RESOLVED head in ProjectStaleness
// (so a verdict is exactly what its memo key says), "HEAD" where nothing is
// memoized (publishedFreshness).
func (a *App) behind(ctx context.Context, dir, sha, head string) (int, error) {
	if a.behindCount != nil {
		return a.behindCount(ctx, dir, sha, head)
	}
	return project.BehindCountTo(ctx, dir, sha, head)
}

func (a *App) ProjectStaleness(projectID string) (*Staleness, error) {
	p, err := a.projects.Get(projectID)
	if err != nil {
		return nil, err
	}
	// The 5s variant, like every other app-layer HEAD read: a local rev-parse
	// that has not answered in 5s is wedged, and this call runs on every
	// refresh — the full 60s gitTimeout would hold the banner that long.
	head, err := project.HeadSHAQuick(a.appCtx(), p.Path)
	if err != nil {
		return nil, err
	}
	all, err := a.store.List(projectID)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return &Staleness{HeadSHA: head}, nil
	}
	last := all[0] // List is newest-first
	// The headline comparison distinguishes git's REFUSAL from its failure the
	// way the per-report loop below does: a refusal (the SHA is gone from
	// history) is a definite answer — LatestGone, and the loop memoizes the
	// same SHA as stale — while a failure (a timeout, a wedged repository) is
	// an error for the whole call, since the caller cannot tell "unverified"
	// from "current" without it. Ahead is not asked for a refused SHA: git
	// would refuse the same commit again, at the cost of another subprocess.
	var behind, ahead int
	latestGone := false
	if behind, err = a.behind(a.appCtx(), p.Path, last.SHA, head); err != nil {
		if !definiteVerdict(err) {
			return nil, fmt.Errorf("comparing %s..HEAD: %w", last.SHA, err)
		}
		behind, latestGone = 0, true
	}
	if !latestGone {
		// Against the RESOLVED head, like Behind: the two figures describe
		// one Staleness whose HeadSHA is head, so a checkout landing between
		// the two rev-lists must not pair them across commits.
		if ahead, err = project.AheadCountTo(a.appCtx(), p.Path, last.SHA, head); err != nil {
			if !definiteVerdict(err) {
				return nil, fmt.Errorf("comparing %s..%s: %w", head, last.SHA, err)
			}
			ahead, latestGone = 0, true
		}
	}

	// Per-report staleness (is its commit behind HEAD?). Deduped within this call
	// AND memoized across calls at this HEAD (see staleMemo) — the subprocess per
	// distinct SHA is the expensive part and its answer cannot change while HEAD
	// holds still. A SHA git no longer knows (rewritten history) counts as stale.
	seenHere := map[string]bool{}
	seenIdentity := map[string]bool{}
	// gitDown: git failed (not refused) once in this call. A wedged repository
	// — a stale index.lock, an unmounted volume — will not answer the next
	// question either, and each one costs the full gitTimeout — fifty distinct
	// commits is fifty minutes per refresh. After the first failure the
	// remaining unmemoized SHAs are marked unverified WITHOUT asking; the next
	// refresh asks again (nothing is memoized for a failure).
	gitDown := false
	skipped := 0
	st := &Staleness{
		LatestSHA: last.SHA, HeadSHA: head, Behind: behind, Ahead: ahead, LatestGone: latestGone,
		StaleSHAs: []string{}, UnverifiedSHAs: []string{},
	}
	for _, m := range all {
		// all is newest-first, so the first run seen per identity is its newest:
		// the one the counts are about. Older runs still contribute their SHA.
		newestOfIdentity := false
		if key := m.ReportID + "\x00" + m.Subject; !seenIdentity[key] {
			seenIdentity[key] = true
			newestOfIdentity = true
			st.TotalReports++
		}
		isStale, cached := a.staleLookup(p.ID, head, m.SHA)
		if !cached {
			var n int
			var err error
			if gitDown {
				skipped++
				err = errGitDown
			} else {
				n, err = a.behind(a.appCtx(), p.Path, m.SHA, head)
			}
			if err != nil && !definiteVerdict(err) {
				gitDown = true
				// An INFRASTRUCTURE failure (a wedged repo, a timeout): git did
				// not answer, so this run is UNVERIFIED — neither current nor
				// stale — and nothing is memoized (the next refresh asks again).
				// Reading it as stale would feed the dashboard's paid "Regenerate
				// stale (N)" on the strength of a failure; reading it as current
				// would be the reassuring lie. The published pane draws the same
				// line (publishedFreshness).
				if newestOfIdentity {
					st.UnverifiedReports++
				}
				if !seenHere[m.SHA] {
					st.UnverifiedSHAs = append(st.UnverifiedSHAs, m.SHA)
				}
				seenHere[m.SHA] = true
				continue
			}
			// A DEFINITE verdict: a clean count, git's own refusal (the SHA is
			// gone from history — stale, and as immutable at this HEAD as any
			// other answer), or a ref this app refuses to hand to git at all
			// (project.ErrBadRef — a stamp that cannot be compared is stale,
			// and the same value is refused every time). All are memoized.
			isStale = err != nil || n > 0
			a.staleRecord(p.ID, head, m.SHA, isStale)
		}
		if isStale {
			if newestOfIdentity {
				st.StaleReports++
			}
			if !seenHere[m.SHA] {
				st.StaleSHAs = append(st.StaleSHAs, m.SHA)
			}
		}
		seenHere[m.SHA] = true
	}
	if skipped > 0 {
		log.Printf("clew: staleness for %s: git failed once, so %d further comparison(s) were marked unverified without asking; the next refresh asks again", p.Name, skipped)
	}
	return st, nil
}

// errGitDown stands in for the comparisons ProjectStaleness stopped making
// after git failed once (see gitDown). Not a git refusal, so it lands in the
// unverified branch like the failure it echoes. ListPublishedReports applies
// the same stop-after-one-failure rule with its own marker (a
// freshness{unverified: true} row, app_published.go), not this error.
var errGitDown = fmt.Errorf("skipped: git already failed in this call")

// definiteVerdict reports whether a comparison error is an ANSWER about the
// SHA rather than a failure to ask: git's own refusal (the commit is not in
// this clone's history), or this app's refusal to hand the ref to git at all
// (project.ErrBadRef — an empty or dash-leading stamp). Both are deterministic
// per SHA, so both are memoized as stale and neither sets gitDown: the next SHA
// in the loop is still asked about. Everything else — a timeout, a wedged
// repository, a missing binary — is "did not answer", the unverified branch.
func definiteVerdict(err error) bool {
	return project.IsGitRefusal(err) || errors.Is(err, project.ErrBadRef)
}
