package agent

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"clew/internal/sysproc"
	"clew/internal/textutil"
)

// cliWaitDelay is cmd.WaitDelay for every agent subprocess: how long after
// ctx is done (or after Wait observes the exit) os/exec waits for a pipe
// holder before force-closing the parent's pipe ends. A variable so a test can
// lower it (TestRunCancelReturnsWithinWaitDelay); production keeps 10s.
var cliWaitDelay = 10 * time.Second

// runCLI is the ONE subprocess procedure both adapters run a CLI agent
// through. The adapters keep what differs — their argv, how the prompt and
// system prompt are assembled, their stream parser, and any before/after
// housekeeping (codex tightens its session dir) — and hand the rest here, so
// the discipline below exists once: two Run bodies carrying the same fourteen
// steps would drift the way two copies of anything drift, and a fix to one
// would have to be made twice.
//
// The discipline, in order:
//   - the process runs in the repository (dir) under agentEnv, so an agent that
//     shells out to git/node/rg finds them even from a launchd-minimal PATH;
//   - it is tree-terminable (sysproc.Group + Cancel = KillTree) so helpers die
//     with it, and WaitDelay force-closes the pipes if a survivor holds them;
//   - stdin carries the prompt (never argv: size-capped, visible in ps);
//   - stderr is CAPPED (stderrCap) — a chatty child must not grow our heap;
//   - stdout is parsed line by line, then DRAINED to EOF before Wait: a line
//     past the parser's 8 MB cap ends the parse early, and a child parked in
//     write(2) behind a full pipe would otherwise wedge Wait forever (WaitDelay
//     cannot help — the child has neither exited nor been canceled);
//   - a parse error kills the child (its output is abandoned, so a child left
//     running would only bill) and outranks the exit error; an exit error is
//     reported with the head of stderr; an empty result with no error is
//     itself an error.
//
// `name` is the CLI's display name for error messages; `install` the remedy
// for a failed start.
func runCLI(ctx context.Context, name, bin string, args []string, dir, stdin string, events chan<- Event,
	parse func(io.Reader, chan<- Event) (Result, error), install string) (Result, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = agentEnv(bin)
	sysproc.Group(cmd)
	cmd.Cancel = func() error { return sysproc.KillTree(cmd) }
	cmd.WaitDelay = cliWaitDelay
	cmd.Stdin = strings.NewReader(stdin)
	stderr := textutil.CapWriter{Max: stderrCap}
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("starting %s: %w (%s)", name, err, install)
	}
	res, runErr := parse(stdout, events)
	// A parse that gave up (an oversized line, a malformed stream) has
	// abandoned the child's output: nothing it emits from here on can become
	// a result, and a child that runs on is billing tokens for nothing. So
	// the tree is killed before the drain, which then ends at the EOF the kill
	// produces. The parse error stays the reported one — Wait's kill error
	// below never replaces a non-nil runErr.
	if runErr != nil {
		_ = cmd.Cancel()
	}
	// Unbounded in TIME by design — it ends at EOF, when the child exits or ctx
	// kills it, like the normal read path — but constant in MEMORY, the bound
	// that matters for a child we do not control. In the ordinary case parse
	// already reached EOF and this copies nothing. (StdoutPipe's own contract:
	// it is incorrect to call Wait before all reads from the pipe completed.)
	//
	// One shape depends on CANCELLATION to end: the child has exited but a
	// grandchild that left the process group (setsid) still holds the write
	// end of stdout. KillTree cannot reach it, and WaitDelay's timer starts
	// only when ctx is done or when Wait observes the exit — neither has
	// happened while this read blocks — so EOF arrives only after the run's
	// ctx ends (the engine's max_run_minutes timeout, or the user's Cancel)
	// plus cliWaitDelay, when os/exec force-closes the pipe. With
	// max_run_minutes = 0 that is the user's click, and the slot is held
	// until then. TestRunCancelReturnsWithinWaitDelay pins the cancel half.
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil && runErr == nil {
		runErr = fmt.Errorf("%s exited: %w: %s", name, err, textutil.Clip(stderr.String(), 400))
	}
	if res.Text == "" && runErr == nil {
		runErr = fmt.Errorf("agent produced no result text")
	}
	return res, runErr
}
