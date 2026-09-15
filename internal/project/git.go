package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"clew/internal/sysproc"
	"clew/internal/textutil"
)

// gitTimeout bounds every git invocation. git can otherwise block forever on
// a stale index.lock, a hanging hook, or a wedged network mount — and these
// run on bound-method threads and in the head watcher, so a hang freezes the
// UI with no recovery. 60s is generous for any local operation here.
const gitTimeout = 60 * time.Second

// gitWaitDelay bounds how long cmd.Run may wait for git's stdout PIPE after
// git itself has exited or been killed — the timeout above covers only git.
const gitWaitDelay = 5 * time.Second

// Ingest ceilings. git is a child process whose output size is a property of the
// REPOSITORY, not of what we asked for, so every read has to be bounded before it
// lands in memory — bounding the result afterwards is not a bound at all. Measured
// on ordinary open-source repos, `git diff <root-commit>..HEAD` (which is what the
// diff feed asks for on a project with no prior report, since `from` falls back to
// the first commit) yields 5.8MB on zod and 3.4MB on ripgrep before any cap
// applies; a large monorepo is orders of magnitude past that, and up to
// max_concurrent_runs of them can be in flight at once.
//
// Two ceilings, because two kinds of caller want opposite things:
//
//	maxGitOutput – for a caller that does not expect truncation. Every such
//	  caller (rev-parse, ls-tree, shortlog, status) loses CORRECTNESS if silently
//	  shortened — a cut `ls-tree` would let ResolveUnique call an ambiguous path
//	  unique and send the source viewer to the wrong file — so gitOut turns an
//	  overflow into an error rather than returning a partial answer.
//	maxFeedBytes – for the feeds, where truncation is expected and routine. They
//	  get the byte count back and must label it in-band, the same rule capLines
//	  and headLines already follow: a partial digest presented as complete is the
//	  failure mode.
const (
	maxGitOutput = 8 << 20 // 8 MiB
	maxFeedBytes = 4 << 20 // 4 MiB
)

// ErrOverCeiling marks a read whose OUTPUT passed maxGitOutput: git itself ran
// and answered, and the answer is refused because a partial one would misstate
// a count or a listing. Wrapped (%w) into that refusal so a caller can tell it
// from a git FAILURE — a timeout, a wedged repository, a missing binary — with
// errors.Is: the one is a fact about one file or one commit and the next
// question is worth asking; the other predicts that the next question fails
// too (verifyBody stops asking after it, as ProjectStaleness does).
var ErrOverCeiling = errors.New("output exceeds the ingest ceiling")

// gitStderrCap bounds retained stderr, matching the agent adapter's and the PDF
// renderer's caps on the same problem. git's messages are short; this only stops a
// pathological child from growing our heap through the error path.
const gitStderrCap = 64 << 10 // 64 KiB

// gitCmd builds every git invocation in this file. Three things ride on it:
//
//   - `--no-optional-locks`: git's "optional" locks are the ones a READ command
//     takes to rewrite the index opportunistically — `git status` refreshes
//     stat data under .git/index.lock even though nothing asked it to write.
//     This app runs status in the background (Dirty at a run's start and end,
//     Checkout, the worktree review) inside a repository the user is working
//     in, so without the flag its status and the user's own `git commit` race
//     for the same lock file and either side fails with "Unable to create
//     index.lock". The flag (git >= 2.15, the floor this app supports; the
//     GIT_OPTIONAL_LOCKS=0 env form arrived in the same release) makes every
//     command here take only the locks its operation needs — a read stays a
//     read. A global option, so it sits before the subcommand like `-c`.
//   - `-c core.quotePath=false`: with git's default, any path outside ASCII is
//     printed C-quoted (`"docs/r\303\251sum\303\251.md"`) by ls-tree, ls-files,
//     status and numstat alike. The listings feed citation verification, the
//     file picker and the mentions index, all of which compare paths as
//     strings — so a citation to docs/résumé.md was marked broken, the picker
//     offered the escaped string, and the churn table showed octal to the
//     agent. Set once here rather than per command, so no listing can forget.
//     The args in error messages stay the caller's, without this prefix.
//   - sysproc.Group: git is killed as a process TREE on timeout or cancel, not
//     alone — a hook or maintenance helper it spawned otherwise survives the
//     kill (WaitDelay frees the pipe, the orphan keeps running), the same
//     reason the agent CLIs and the PDF browser are grouped.
var gitGlobalOptions = []string{"--no-optional-locks", "-c", "core.quotePath=false"}

func gitCmd(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append(append([]string(nil), gitGlobalOptions...), args...)...)
	sysproc.Group(cmd)
	cmd.Cancel = func() error { return sysproc.KillTree(cmd) }
	cmd.Dir = dir
	return cmd
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	return gitOutTimeout(ctx, dir, gitTimeout, args...)
}

// gitOutTimeout is gitOut with an explicit deadline, for callers on a hot path
// where the generous default would be a liability (see HeadSHAQuick). Output past
// maxGitOutput is an error — see the ceiling comment above.
func gitOutTimeout(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	out, dropped, err := gitOutLimit(ctx, dir, timeout, maxGitOutput, args...)
	if err != nil {
		return "", err
	}
	if dropped > 0 {
		return "", fmt.Errorf("git %s: %w (%d bytes, %d over) — refusing a partial result",
			strings.Join(args, " "), ErrOverCeiling, maxGitOutput, dropped)
	}
	return out, nil
}

// gitOutLimit runs git with stdout retained up to limit bytes, returning the
// retained output (trimmed) and how many bytes were dropped past the ceiling.
// Both streams go through textutil.CapWriter, so a child that never stops talking
// cannot grow this process's heap. The child still runs to completion and exits
// normally — CapWriter accepts every write and discards the overflow, rather than
// killing git with EPIPE the way a reader that stopped reading would.
//
// Callers that cannot tolerate a partial answer should use gitOut, which turns a
// non-zero dropped count into an error.
func gitOutLimit(ctx context.Context, dir string, timeout time.Duration, limit int, args ...string) (string, int, error) {
	// Derived from the CALLER's context, so both bounds apply: the per-call
	// timeout, and whatever the caller is already bounded by. That second half is
	// why these helpers take a ctx at all — on context.Background() a run's feed
	// phase would be reachable by neither Cancel nor max_run_minutes: canceling a
	// run would leave its git children running while the run kept its concurrency
	// slot, CancelAll's 3s join could expire with work still in flight, and
	// Authorship's per-directory fan-out could hold a slot for up to
	// maxAuthorshipDirs x gitTimeout — far past the wall-clock ceiling the run is
	// supposedly under.
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := gitCmd(cctx, dir, args...)
	out := &textutil.CapWriter{Max: limit}
	errb := &textutil.CapWriter{Max: gitStderrCap}
	cmd.Stdout = out
	cmd.Stderr = errb
	// The timeout bounds git; it does not bound cmd.Run, which waits for the
	// stdout PIPE to close — a hook or maintenance helper git spawned that
	// inherits stdout and outlives it would hold the slot open. WaitDelay
	// force-closes the pipes a few seconds after git itself is gone.
	cmd.WaitDelay = gitWaitDelay
	if err := cmd.Run(); err != nil {
		// Checked FIRST, and reported as itself: the caller's cancellation is not
		// this function's timeout and not a git failure. Wrapped with %w so a
		// caller can errors.Is it — the engine distinguishes a canceled run from
		// a failed one, and misattributing one as the other would put "git
		// timed out" in front of a user who pressed Cancel.
		if ctx.Err() != nil {
			return "", 0, fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
		}
		if cctx.Err() == context.DeadlineExceeded {
			return "", 0, fmt.Errorf("git %s: timed out after %s", strings.Join(args, " "), timeout)
		}
		// %w keeps the ExitError reachable for IsGitRefusal: whether git
		// ANSWERED "no" (non-zero exit) or the question never completed is a
		// distinction several callers' verdicts depend on.
		return "", 0, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.Head()), out.Dropped(), nil
}

// gitRaw runs git with stdout retained VERBATIM up to limit bytes — no
// TrimSpace, for the two callers that count or show file content and would be
// undercounted or mis-cut by a trimmed tail — and reports how git ended:
// exited=true with a nil error means git ran and exited non-zero (its own
// "no", e.g. a path absent at a commit), which those callers map to a
// negative answer rather than a failure. Context checks come BEFORE the
// ExitError branch, and must stay there: a killed child reports an ExitError
// too, so testing that first would read a canceled run as "path not present
// at this commit" — a false `missing` verdict telling the reader a good
// citation is broken.
func gitRaw(ctx context.Context, dir string, limit int, args ...string) (out []byte, dropped int, exited bool, err error) {
	cctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := gitCmd(cctx, dir, args...)
	ow := &textutil.CapWriter{Max: limit}
	errb := &textutil.CapWriter{Max: gitStderrCap}
	cmd.Stdout = ow
	cmd.Stderr = errb
	// The timeout bounds git; it does not bound cmd.Run, which waits for the
	// stdout PIPE to close — a hook or maintenance helper git spawned that
	// inherits stdout and outlives it would hold the slot open. WaitDelay
	// force-closes the pipes a few seconds after git itself is gone.
	cmd.WaitDelay = gitWaitDelay
	if rerr := cmd.Run(); rerr != nil {
		if ctx.Err() != nil {
			return nil, 0, false, fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
		}
		if cctx.Err() == context.DeadlineExceeded {
			return nil, 0, false, fmt.Errorf("git %s: timed out after %s", strings.Join(args, " "), gitTimeout)
		}
		var ee *exec.ExitError
		if errors.As(rerr, &ee) {
			return nil, 0, true, nil
		}
		return nil, 0, false, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), rerr, strings.TrimSpace(errb.String()))
	}
	return []byte(ow.Head()), ow.Dropped(), false, nil
}

// HeadSHA returns the full SHA of HEAD.
func HeadSHA(ctx context.Context, dir string) (string, error) {
	return gitOut(ctx, dir, "rev-parse", "HEAD")
}

// headPollTimeout bounds a single rev-parse in the head watcher's poll loop.
// That loop walks every registered project on a short ticker, so one wedged
// repository (stale index.lock, unresponsive network mount) must not hold the
// cycle for the full gitTimeout — during which NO project would get head
// updates and staleness would silently go quiet. A local rev-parse that hasn't
// answered in 5s isn't going to.
const headPollTimeout = 5 * time.Second

// HeadSHAQuick is HeadSHA with the short poll deadline, for the head watcher.
func HeadSHAQuick(ctx context.Context, dir string) (string, error) {
	return gitOutTimeout(ctx, dir, headPollTimeout, "rev-parse", "HEAD")
}

// IsGitRefusal reports whether err carries git's own non-zero exit — the
// answer "no" (an unknown ref, a commit rewritten out of history) — as
// opposed to an infrastructure failure (caller cancellation, a timeout, a
// wedged repo) where the question was never answered. Cancellation and
// deadline are excluded FIRST because a child killed mid-question also exits
// non-zero, and reading that as "git said no" fabricates a verdict out of a
// failure: a stale index.lock would report a commit sitting right there as
// "gone from history".
func IsGitRefusal(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var ee *exec.ExitError
	return errors.As(err, &ee)
}

// guardRef rejects a ref/range token that could be parsed as a git flag, and an
// EMPTY one. A real branch, tag, or SHA never starts with "-", so a dash-leading
// value is either a mistake or an attempt to smuggle a flag (e.g. --output=…,
// which turns git into an arbitrary file write) through a spec- or user-supplied
// ref. An empty ref is refused because git reads an empty range END as HEAD:
// `rev-list --count ..HEAD` is `HEAD..HEAD` and answers 0, so BehindCount("")
// would report "at HEAD" — a wrong VERDICT, not an error — and CountRange("",
// to) would count HEAD..to. Both take their ref from a bound method, so the
// guard, not the caller's discipline, is what keeps that answer honest.
// Centralized so every ref-taking helper is covered the same way — git's own
// parser rejects most dash values today, but that is luck, not an invariant.
//
// The refusal wraps ErrBadRef (%w), so a caller can tell it from a git failure:
// git never ran, and the same ref is refused every time.
func guardRef(refs ...string) error {
	for _, r := range refs {
		if strings.TrimSpace(r) == "" {
			return fmt.Errorf("%w: empty", ErrBadRef)
		}
		if strings.HasPrefix(r, "-") {
			return fmt.Errorf("%w %q", ErrBadRef, r)
		}
	}
	return nil
}

// ErrBadRef marks a ref this package refuses to hand to git at all (guardRef:
// empty, or dash-leading). It is neither a git REFUSAL (IsGitRefusal is false —
// git never ran) nor a git FAILURE: it is a definite fact about the ref,
// deterministic per value, so a caller sorting errors into "answered" and
// "did not answer" (ProjectStaleness) can treat it as a verdict about that ref
// and keep asking about the others, instead of reading it as git being down.
var ErrBadRef = errors.New("invalid ref")

// ResolveRef turns any ref (branch, tag, HEAD~3) into a full SHA. Every
// ref-taking command in this file passes the ref after --end-of-options, so
// the argv stays safe even if guardRef were ever loosened (Checkout's note).
func ResolveRef(ctx context.Context, dir, ref string) (string, error) {
	if err := guardRef(ref); err != nil {
		return "", err
	}
	return gitOut(ctx, dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

// MergeBase returns the best common ancestor of two refs (git merge-base), so a
// branch review can cover only the commits the branch adds over its base — the
// same range a pull request shows.
func MergeBase(ctx context.Context, dir, a, b string) (string, error) {
	if err := guardRef(a, b); err != nil {
		return "", err
	}
	return gitOut(ctx, dir, "merge-base", "--end-of-options", a, b)
}

// FileLinesAt returns the number of addressable lines of a repo-relative
// path at a commit, and whether the path exists there. A path that is
// absent at that commit (git show exits non-zero) yields (0, false, nil);
// only a genuine exec failure (git missing, unreadable dir) yields a
// non-nil error. Used to verify that a report's file:line citations
// resolve at the commit the report was generated against — so it does not
// go through gitOut, whose TrimSpace would drop trailing blank lines and
// undercount.
func FileLinesAt(ctx context.Context, dir, sha, path string) (int, bool, error) {
	if err := guardRef(sha); err != nil {
		return 0, false, err
	}
	// Bounded at ingest like every other git read: a repo can track a generated or
	// vendored file of arbitrary size, and this runs once per distinct cited path
	// when a report's citations are verified. An overflow is an ERROR rather than a
	// short count, because the count is the whole answer here — undercounting would
	// mark a perfectly good citation "out of range", i.e. tell the reader the
	// report is wrong when it is right.
	raw, dropped, exited, err := gitRaw(ctx, dir, maxGitOutput, "show", sha+":"+path)
	if err != nil {
		return 0, false, err
	}
	if exited {
		return 0, false, nil // path not present at this commit
	}
	if dropped > 0 {
		return 0, false, fmt.Errorf("git show %s:%s: %w (%d bytes, %d over) — refusing to report a partial line count",
			sha, path, ErrOverCeiling, maxGitOutput, dropped)
	}
	if len(raw) == 0 {
		return 0, true, nil
	}
	n := bytes.Count(raw, []byte{'\n'})
	if raw[len(raw)-1] != '\n' {
		n++ // final line without a trailing newline
	}
	return n, true, nil
}

// FileAt returns the content of a repo-relative path at a commit, whether the
// path exists there, and whether the content was truncated to maxBytes. Mirrors
// FileLinesAt: a path absent at that commit (git show exits non-zero) yields
// ("", false, false, nil), and only a genuine exec failure yields a non-nil
// error. Powers the in-app read-only source viewer, which shows a cited file
// exactly as of the report's commit — so a file:line lands on the right line no
// matter what the working tree looks like now. When truncation is needed the
// cut is taken at the last newline within maxBytes, so a partial final line is
// never shown; a lone over-long line with no newline is cut at the byte cap
// with any trailing partial UTF-8 rune trimmed (so no stray U+FFFD).
func FileAt(ctx context.Context, dir, sha, path string, maxBytes int) (content string, exists, truncated bool, err error) {
	if err := guardRef(sha); err != nil {
		return "", false, false, err
	}
	// maxBytes+1 at ingest: exactly enough for CutClean to see the overflow and
	// report truncated=true (which the viewer surfaces), and never more — so
	// clicking a citation into a huge generated file cannot pull it into memory
	// whole just to throw all but 512KB of it away.
	//
	// maxBytes <= 0 means "no cap" to CutClean (callers that want the whole file),
	// but an uncapped READ is precisely what these ceilings exist to prevent, so it
	// still gets the process-wide one — and any overflow there is flagged below,
	// since CutClean itself will not flag anything at maxBytes <= 0.
	limit := maxGitOutput
	if maxBytes > 0 {
		limit = maxBytes + 1
	}
	raw, dropped, exited, err := gitRaw(ctx, dir, limit, "show", sha+":"+path)
	if err != nil {
		return "", false, false, err
	}
	if exited {
		return "", false, false, nil // path not present at this commit
	}
	cut, truncated := textutil.CutClean(raw, maxBytes)
	if dropped > 0 {
		truncated = true // covers the maxBytes <= 0 case, where CutClean flags nothing
	}
	return string(cut), true, truncated, nil
}

// ListFilesAt returns every tracked file path at a commit (repo-relative,
// forward slashes, as git emits them). Used to resolve a citation that
// names a file by a bare or partial path.
func ListFilesAt(ctx context.Context, dir, sha string) ([]string, error) {
	if err := guardRef(sha); err != nil {
		return nil, err
	}
	out, err := gitOut(ctx, dir, "ls-tree", "-r", "--name-only", "--end-of-options", sha)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// ListFiles returns every tracked file in the working tree (repo-relative).
func ListFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := gitOut(ctx, dir, "ls-files")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// ResolveUnique returns the single file in files whose path equals rel or
// ends with "/"+rel — a path-suffix on a segment boundary — or ("", false)
// when zero or more than one file matches. This lets a citation like
// api.go or server/routes.go resolve to internal/api/api.go etc., but only
// when the match is unambiguous; an ambiguous basename (e.g. several
// main.go) stays unresolved rather than guessing.
func ResolveUnique(files []string, rel string) (string, bool) {
	rel = strings.TrimPrefix(rel, "./")
	suffix := "/" + rel
	var match string
	n := 0
	for _, f := range files {
		if f == rel || strings.HasSuffix(f, suffix) {
			match = f
			n++
			if n > 1 {
				return "", false // ambiguous — don't guess
			}
		}
	}
	return match, n == 1
}

// ResolveUniqueIn resolves a citation against the tracked files of the
// checkout at dir: ResolveUnique's suffix matching first, and when that
// matches nothing, the citation is retried with the checkout's OWN prefix
// stripped. Agents sometimes cite the absolute checkout path
// (/Users/x/repo/decode.go) or prefix the repository's directory name
// (repo/decode.go) — the citation-token regexp cannot match a leading "/",
// so the absolute form arrives as Users/x/repo/decode.go. Without the fold
// such a citation can never verify and indexes as a separate file, splitting
// the real file's mention count.
//
// The fold is deliberately CHECKOUT-AWARE, not a generic ends-with-a-
// tracked-path match: a generic fold fires on any hallucinated deeper path
// whose tail happens to be tracked (src/config.yaml verifying "ok" against a
// root-level config.yaml the agent never read), and when a checkout-directory
// segment collides with a tracked directory (a repo cloned into a folder
// named vendor, tracking both lib/util.go and vendor/lib/util.go) it folds
// onto the wrong file. Only a citation that actually spells THIS checkout's
// path is folded; everything else stays unresolved, exactly as it would with
// no fold at all. dir is used as a string — the fold never touches the
// filesystem, so a gone or symlink-aliased checkout degrades to no fold, not
// to an error.
func ResolveUniqueIn(dir string, files []string, rel string) (string, bool) {
	if match, ok := ResolveUnique(files, rel); ok {
		return match, true
	}
	d := strings.TrimSuffix(dir, "/")
	for _, prefix := range []string{
		strings.TrimPrefix(d, "/") + "/", // absolute citation, leading "/" lost to citationRe
		filepath.Base(d) + "/",           // repo-directory-name prefix
	} {
		if rest := strings.TrimPrefix(rel, prefix); rest != rel && rest != "" {
			// The stripped remainder spells the repo-relative path in full, so
			// an exact tracked match wins outright — handing it to the suffix
			// matcher would read root-level lib/util.go as ambiguous against a
			// tracked vendor/lib/util.go.
			for _, f := range files {
				if f == rest {
					return f, true
				}
			}
			return ResolveUnique(files, rest)
		}
	}
	return "", false
}

// BehindCount reports how many commits HEAD is ahead of since.
func BehindCount(ctx context.Context, dir, since string) (int, error) {
	return BehindCountTo(ctx, dir, since, "HEAD")
}

// BehindCountTo is BehindCount against an EXPLICIT end commit instead of the
// live HEAD. ProjectStaleness resolves HEAD once, memoizes verdicts under that
// SHA, and must compute each verdict against the same commit its memo key
// names — with "HEAD" a checkout mid-call recorded answers about the new HEAD
// under the old key.
func BehindCountTo(ctx context.Context, dir, since, to string) (int, error) {
	if err := guardRef(since, to); err != nil {
		return 0, err
	}
	out, err := gitOut(ctx, dir, "rev-list", "--count", "--end-of-options", since+".."+to)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// AheadCount reports how many commits sha is ahead of HEAD — non-zero
// when the working tree was checked out to an older or diverged point
// than the commit in question (e.g. the newest report's SHA).
func AheadCount(ctx context.Context, dir, sha string) (int, error) {
	return AheadCountTo(ctx, dir, sha, "HEAD")
}

// AheadCountTo is AheadCount against an EXPLICIT head instead of the live
// HEAD — BehindCountTo's mirror. ProjectStaleness resolves HEAD once and
// reports Behind and Ahead for the same Staleness, so both must be counted
// against the commit it names as HeadSHA: with "HEAD" a checkout mid-call
// pairs one commit's Behind with another's Ahead.
func AheadCountTo(ctx context.Context, dir, sha, head string) (int, error) {
	if err := guardRef(sha, head); err != nil {
		return 0, err
	}
	out, err := gitOut(ctx, dir, "rev-list", "--count", "--end-of-options", head+".."+sha)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// FirstCommit returns the root commit — the fallback baseline when a
// project has no prior reports to diff against.
func FirstCommit(ctx context.Context, dir string) (string, error) {
	out, err := gitOut(ctx, dir, "rev-list", "--max-parents=0", "--first-parent", "HEAD")
	if err != nil {
		return "", err
	}
	lines := strings.Split(out, "\n")
	return lines[len(lines)-1], nil
}

// RecentLog returns the last n commits, one line each.
func RecentLog(ctx context.Context, dir string, n int) (string, error) {
	return gitOut(ctx, dir, "log", "--oneline", "--no-decorate", "-n", strconv.Itoa(n))
}

// Churn aggregates per-file commit counts and line deltas over the
// trailing window — the raw material for the hotspots module.
func Churn(ctx context.Context, dir string, months int) (string, error) {
	// format:@ (not bare @): git only treats a bare string as a format
	// when it contains a % placeholder; bare "@" is a fatal error.
	//
	// Bounded at ingest: the numstat of a busy repo's six months is one line per
	// file per commit and reaches tens of MB, even though the table below is only
	// ever 30 rows. git log emits newest-first, so an overflow drops the OLDEST
	// commits of the window — which the window label then says outright, because a
	// count computed from part of a window must not read as the whole of it.
	out, dropped, err := gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
		"log", fmt.Sprintf("--since=%d months ago", months), "--numstat", "--format=format:@")
	if err != nil {
		return "", err
	}
	window := fmt.Sprintf("last %d months", months)
	if strings.TrimSpace(out) == "" {
		// Inactive repo (nothing committed inside the window): an empty
		// table silently starves the hotspots module. Widen to the most
		// recent commits and label the window honestly.
		out, dropped, err = gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
			"log", "-n", "200", "--numstat", "--format=format:@")
		if err != nil {
			return "", err
		}
		window = fmt.Sprintf("no commits in the last %d months — falling back to the 200 most recent commits", months)
	}
	if dropped > 0 {
		window += fmt.Sprintf("; history cut at the %d-byte read ceiling (%d bytes dropped), so these counts cover only the most recent commits in that window",
			maxFeedBytes, dropped)
	}
	type stat struct{ commits, adds, dels int }
	stats := map[string]*stat{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "@" || line == "" {
			continue
		}
		// numstat is TAB-separated (adds\tdels\tpath) — a whitespace split
		// would credit "docs/user guide.md" to "guide.md".
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		adds, _ := strconv.Atoi(parts[0]) // "-" for binary files parses to 0
		dels, _ := strconv.Atoi(parts[1])
		file := parts[2] // renames keep git's "{old => new}" form — one honest key
		s, ok := stats[file]
		if !ok {
			s = &stat{}
			stats[file] = s
		}
		s.commits++
		s.adds += adds
		s.dels += dels
	}
	type row struct {
		file string
		stat
	}
	rows := make([]row, 0, len(stats))
	for f, s := range stats {
		rows = append(rows, row{f, *s})
	}
	// Stable with a path tiebreak: ties reordering between runs made two
	// otherwise identical prompts differ, which defeats the agent's prompt cache.
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].commits != rows[j].commits {
			return rows[i].commits > rows[j].commits
		}
		return rows[i].file < rows[j].file
	})
	if len(rows) > 30 {
		rows = rows[:30]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "top files by commit count, %s (commits, +lines, -lines, path):\n", window)
	for _, r := range rows {
		fmt.Fprintf(&b, "%4d  +%-6d -%-6d %s\n", r.commits, r.adds, r.dels, r.file)
	}
	return b.String(), nil
}

// maxAuthorshipDirs caps the per-directory breakdown. Each directory costs its
// own `git shortlog` subprocess, individually bounded by gitTimeout but run
// SEQUENTIALLY — so an uncapped loop over a repo with hundreds of top-level
// directories spawns hundreds of git processes inside a run that is holding a
// concurrency slot, and emits a table no consumer has a use for. Every feed is
// bounded the same way (churn 30 rows, gitlog 30 commits, diff 80KB + 1000
// lines); this cap is authorship's.
//
// The cut is alphabetical, and says so in-band. Ranking by commit volume would
// be more useful but needs a shortlog per directory to decide — precisely the
// work the cap exists to avoid.
const maxAuthorshipDirs = 25

// Authorship summarises who has touched the repo, overall and per
// top-level directory — the raw material for the ownership module.
func Authorship(ctx context.Context, dir string) (string, error) {
	overall, err := gitOut(ctx, dir, "shortlog", "-sn", "--no-merges", "HEAD")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("commits per author (whole repo):\n" + headLines(overall, 15, "authors") + "\n")
	tops, err := gitOut(ctx, dir, "ls-tree", "-d", "--name-only", "HEAD")
	if err != nil {
		// The whole-repo table above still stands; say what is missing rather
		// than silently shipping a feed without its per-directory section — a
		// partial digest presented as complete is the failure mode every bound
		// here discloses against.
		log.Printf("clew: authorship per-directory breakdown unavailable (%v)", err)
		b.WriteString("\n(per-directory breakdown unavailable: listing top-level directories failed)\n")
	}
	if err == nil {
		var dirs []string
		for _, d := range strings.Split(tops, "\n") {
			if d != "" {
				dirs = append(dirs, d)
			}
		}
		shown := dirs
		if len(shown) > maxAuthorshipDirs {
			shown = shown[:maxAuthorshipDirs]
		}
		for _, d := range shown {
			per, perr := gitOut(ctx, dir, "shortlog", "-sn", "--no-merges", "HEAD", "--", d)
			if perr != nil {
				// One directory failing is tolerable and skipped. A
				// CANCELED caller is not: every remaining directory would fail the
				// same way, and skipping them all would return a partial table
				// reading as the complete set — a silently incomplete feed, which
				// is the failure mode this whole file is built to avoid. So the
				// loop bails and says why.
				if ctx.Err() != nil {
					return "", fmt.Errorf("authorship: %w", ctx.Err())
				}
				log.Printf("clew: authorship: skipping %s/ (%v)", d, perr)
				fmt.Fprintf(&b, "\n%s/: (breakdown unavailable)\n", d)
				continue
			}
			if per == "" {
				continue
			}
			b.WriteString("\n" + d + "/:\n" + headLines(per, 5, "authors") + "\n")
		}
		if n := len(dirs) - len(shown); n > 0 {
			noun := "directories"
			if n == 1 {
				noun = "directory"
			}
			fmt.Fprintf(&b, "\n… +%d more top-level %s not broken down (the first %d are listed, alphabetically)\n",
				n, noun, maxAuthorshipDirs)
		}
	}
	return b.String(), nil
}

// headLines keeps at most n lines of git output, appending a count of what it
// dropped. It is capLines' sibling for line-oriented lists that are already
// newline-clean (shortlog output); the two differ only in their note wording and
// in capLines' handling of trailing-newline blobs.
//
// It must not truncate silently: a list cut to its top entries reads as the
// complete set, and a consumer that cannot tell contributors are missing will
// state the remainder as fact. Same rule the diff feed follows.
func headLines(s string, n int, unit string) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n") +
		fmt.Sprintf("\n… +%d more %s", len(lines)-n, unit)
}

// Commit is one row of the UI's repo explorer.
type Commit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	Date    string `json:"date"` // ISO 8601
}

// Commits lists the n most recent commits reachable from HEAD.
func Commits(ctx context.Context, dir string, n int) ([]Commit, error) {
	out, err := gitOut(ctx, dir, "log", "-n", strconv.Itoa(n),
		"--format=format:%H%x1f%h%x1f%s%x1f%an%x1f%aI")
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, line := range strings.Split(out, "\n") {
		parts := strings.Split(line, "\x1f")
		if len(parts) != 5 {
			// %s is the raw subject, so a commit message containing our 0x1f
			// separator splits into too many fields and the row is dropped. Rare
			// and cosmetic (one missing explorer row), but log it — everywhere
			// else this codebase degrades silently, it says so in the log.
			log.Printf("clew: skipping unparseable git log line (%d fields, want 5)", len(parts))
			continue
		}
		commits = append(commits, Commit{
			SHA: parts[0], Short: parts[1], Subject: parts[2],
			Author: parts[3], Date: parts[4],
		})
	}
	return commits, nil
}

// Branches lists local branches plus the current one ("HEAD" when the
// repository is in detached-HEAD state).
func Branches(ctx context.Context, dir string) (branches []string, current string, err error) {
	// Local AND remote-tracking refs (`-a`): a pull request's base is often
	// origin/main on a machine where main was never pulled, and a branch that
	// was fetched but not checked out is otherwise invisible to Review a
	// branch. Remote refs print as origin/<name>, so they read as what they
	// are. Checkout still refuses a remote ref (it would detach HEAD).
	out, err := gitOut(ctx, dir, "branch", "-a", "--format=%(refname:short)")
	if err != nil {
		return nil, "", err
	}
	for _, b := range strings.Split(out, "\n") {
		b = strings.TrimSpace(b)
		// In detached-HEAD (and mid-rebase/bisect) state git lists a synthetic
		// "(HEAD detached at …)" / "(no branch)" entry. It isn't a real ref and
		// can't be checked out. A real branch name CAN legally start with "("
		// (check-ref-format allows it), so this filter trades that vanishingly
		// rare name for never offering the synthetic entry — accepted.
		// "origin/HEAD" is the remote's default-branch alias, not a branch:
		// DefaultBase reads it; listing it would offer a duplicate of its target.
		if b == "" || strings.HasPrefix(b, "(") || strings.HasSuffix(b, "/HEAD") {
			continue
		}
		branches = append(branches, b)
	}
	current, err = gitOut(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return nil, "", err
	}
	return branches, current, nil
}

// DefaultBase is the remote's default branch as a remote-tracking ref
// ("origin/main"), read from refs/remotes/origin/HEAD — the best guess for the
// base a branch review should diff against. "" when there is no origin or its
// HEAD is unset (a fresh local-only repository); never an error, the caller
// falls back to main/master by name.
func DefaultBase(ctx context.Context, dir string) string {
	out, err := gitOut(ctx, dir, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// CountRange reports how many commits `to` has that `from` does not
// (rev-list --count from..to) — the size of a branch review before it is
// paid for. Both refs are flag-injection-guarded like every ref on argv.
func CountRange(ctx context.Context, dir, from, to string) (int, error) {
	if err := guardRef(from, to); err != nil {
		return 0, err
	}
	out, err := gitOut(ctx, dir, "rev-list", "--count", "--end-of-options", from+".."+to)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// Dirty reports whether the working tree differs from HEAD.
//
// Untracked files count. That is not an accident of `--porcelain`: the agent
// reads the WORKING TREE, so a file present there but not in the commit is
// exactly the case that makes a report's commit stamp an incomplete description
// of what the agent saw. (It also means a repo carrying an uncommitted
// .clew/reports/ from Publish to repo reads as dirty until those files are
// committed — which is true, and committing them is the intended workflow.)
func Dirty(ctx context.Context, dir string) (bool, error) {
	out, err := gitOut(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil // gitOut already trims
}

// Checkout switches the working tree to a branch or commit. It refuses
// to run on a dirty tree — the app must never eat uncommitted work.
func Checkout(ctx context.Context, dir, ref string) error {
	// Refs here come from the repo-explorer's own branch/commit list, but guard
	// anyway (defense in depth) — see guardRef.
	if err := guardRef(ref); err != nil {
		return err
	}
	dirty, err := Dirty(ctx, dir)
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("working tree has uncommitted changes — commit or stash them first")
	}
	// --end-of-options as in Diff: guardRef already rejects a dash-leading ref,
	// this makes the argv safe even if that guard were ever loosened.
	_, err = gitOut(ctx, dir, "checkout", "--end-of-options", ref)
	return err
}

// Diff returns the diff and one-line log between two refs, capped so a
// large range cannot blow the agent's context window.
//
// The range token is passed after --end-of-options so git can never parse a
// crafted from/to as a flag. Untrusted per-project specs may declare the diff
// feed with string params (loadProjectSpecs clamps tools, not param types), and
// a value like "--output=/path" would otherwise turn `git log`/`git diff` into
// an arbitrary file write — verified: --end-of-options makes git refuse it while
// a legitimate "a..b" range still resolves.
// maxFeedLines caps the commit-log and diffstat sections of the diff feed. The
// diff body is capped by bytes (maxBytes); the log and stat are one line per
// commit / per file, so without a line cap a huge range — e.g. a fresh project
// where `from` falls back to the first commit (first-commit..HEAD over all
// history) — balloons the prompt to hundreds of KB even though the diff body
// truncates fine. 1000 leaves any realistic release range untouched.
const maxFeedLines = 1000

// capLines keeps at most max lines of git output (a trailing newline tolerated),
// appending a truncation note with the dropped count. Returns s unchanged when
// it fits.
func capLines(s string, max int, unit string) string {
	trimmed := strings.TrimRight(s, "\n")
	if trimmed == "" {
		return s
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") +
		fmt.Sprintf("\n… +%d more %s (truncated — read files directly if needed)", len(lines)-max, unit)
}

// capFeed bounds one section of the diff feed for the prompt: at most max lines
// (capLines), plus a note when the underlying READ was already cut at its byte
// ceiling. Both cuts have to be audible for the same reason: the consuming prompt
// is instructed to pass any truncation on to the reader, and it can only do that
// for truncation it can see.
func capFeed(s string, dropped, max int, unit string) string {
	out := capLines(s, max, unit)
	if dropped > 0 {
		out += fmt.Sprintf("\n… (%s list cut at the %d-byte read ceiling, %d bytes dropped — the range is larger than shown)",
			unit, maxFeedBytes, dropped)
	}
	return out
}

// DefaultDiffBytes is the diff feed's body budget — the value the engine passes,
// and the floor Diff falls back to for a caller that asks for a non-positive one.
// Named rather than repeated so the engine, the live smoke test and this fallback
// cannot drift apart on what "the diff cap" is.
const DefaultDiffBytes = 80_000

func Diff(ctx context.Context, dir, from, to string, maxBytes int) (string, error) {
	if err := guardRef(from, to); err != nil {
		return "", err
	}
	// A non-positive maxBytes is not "no cap" here, it is a trap: the body read
	// below would get a CapWriter{Max: 1} and CutClean's own maxBytes <= 0 branch
	// flags nothing, so the feed would return a ONE-BYTE diff labelled complete —
	// precisely the silently-partial digest every cap in this file exists to
	// prevent. FileAt handles the same input explicitly; so does this, rather
	// than relying on every caller to pass a sane number.
	if maxBytes <= 0 {
		maxBytes = DefaultDiffBytes
	}
	if to == WorktreeRef {
		return diffWorktree(ctx, dir, from, maxBytes)
	}
	rng := from + ".." + to
	// Every read here is bounded at ingest. The log and diffstat are one line per
	// commit / per file, so maxFeedBytes leaves the line cap as the binding
	// constraint in any realistic range while still bounding a pathological one.
	//
	// logOut, not `log`: this file imports the log package and uses it in Commits,
	// so shadowing the name here is a reading trap even though nothing in this
	// function logs today.
	logOut, logDropped, err := gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
		"log", "--oneline", "--no-decorate", "--end-of-options", rng)
	if err != nil {
		return "", err
	}
	// The diffstat is a convenience header, not the payload: if it fails, the
	// log and diff below still carry the range, so degrade to an empty stat
	// rather than failing the whole feed.
	stat, statDropped, _ := gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
		"diff", "--stat", "--end-of-options", rng)
	// maxBytes+1 for the body: exactly enough for CutClean to see that it
	// overflowed and set its truncation flag, and never a byte more — which is the
	// whole point, since this is the read that reaches multiple MB on an ordinary
	// repo when `from` has fallen back to the first commit.
	diff, _, err := gitOutLimit(ctx, dir, gitTimeout, maxBytes+1,
		"diff", "--end-of-options", rng)
	if err != nil {
		return "", err
	}
	cut, truncated := textutil.CutClean([]byte(diff), maxBytes)
	diff = string(cut)
	var b strings.Builder
	b.WriteString("commits in range:\n" + capFeed(logOut, logDropped, maxFeedLines, "commits") +
		"\n\ndiffstat:\n" + capFeed(stat, statDropped, maxFeedLines, "files") +
		"\n\ndiff:\n" + diff)
	if truncated {
		b.WriteString("\n\n[diff truncated — use the file tools to read anything you need in full]")
	}
	return b.String(), nil
}

// WorktreeRef is the `to` sentinel that makes Diff compare a ref against the
// UNCOMMITTED working tree instead of another commit. A sentinel rather than a
// new feed or module: the range is the only thing that differs, so `change-digest`
// digests uncommitted work with no new capability (`@last-report` sets the same
// precedent on the `from` side).
const WorktreeRef = "@worktree"

// diffWorktree is Diff's working-tree mode: `git diff <from>` with no second
// ref, i.e. everything not yet committed.
//
// Two honesty problems this has to solve that a commit range does not:
//
//   - There are NO commits, by definition. The commit-log section is replaced by
//     a statement of that, so a consumer told "if the range contains no commits,
//     say so and stop" does not mistake work-in-progress for an empty range.
//   - `git diff` does not show UNTRACKED files. Those are exactly the new files a
//     review most needs, and the dirty stamp already counts them — so they are
//     listed by path (bounded, and labelled when the list is cut) with a note
//     that the agent must read them itself. Listing paths, not contents: a new
//     file can be a megabyte, and the agent has Read.
func diffWorktree(ctx context.Context, dir, from string, maxBytes int) (string, error) {
	stat, statDropped, _ := gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
		"diff", "--stat", "--end-of-options", from)
	// maxBytes+1, like the range path: exactly enough for CutClean to see the
	// overflow and flag it.
	diff, _, err := gitOutLimit(ctx, dir, gitTimeout, maxBytes+1,
		"diff", "--end-of-options", from)
	if err != nil {
		return "", err
	}
	cut, truncated := textutil.CutClean([]byte(diff), maxBytes)
	diff = string(cut)

	// Untracked paths only (`?? `), one per line. A failure here degrades to
	// "could not be determined" rather than failing the feed: a diff without the
	// untracked list is still useful, a review that silently claims completeness
	// is not.
	untracked := "(could not be determined)"
	if st, stDropped, sErr := gitOutLimit(ctx, dir, gitTimeout, maxFeedBytes,
		"status", "--porcelain", "--untracked-files=all"); sErr == nil {
		var paths []string
		for _, ln := range strings.Split(st, "\n") {
			if p, ok := strings.CutPrefix(ln, "?? "); ok {
				paths = append(paths, strings.TrimSpace(p))
			}
		}
		if len(paths) == 0 {
			untracked = "(none)"
		} else {
			untracked = capFeed(strings.Join(paths, "\n"), stDropped, maxFeedLines, "untracked files")
		}
	}

	var b strings.Builder
	b.WriteString("comparing " + from + " to the UNCOMMITTED WORKING TREE.\n" +
		"There are no commits in this range — the changes below are unstaged and staged work in progress, so do not report this as an empty range.\n\n" +
		"diffstat:\n" + capFeed(stat, statDropped, maxFeedLines, "files") +
		"\n\ndiff (tracked files only):\n" + diff)
	if truncated {
		b.WriteString("\n\n[diff truncated — use the file tools to read anything you need in full]")
	}
	b.WriteString("\n\nuntracked files (NOT in the diff above — read them yourself if they matter):\n" + untracked)
	return b.String(), nil
}
