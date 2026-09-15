//go:build !windows

package sysproc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Own process group; the group-wide SIGKILL in killTree then takes down any
// helpers the child spawned (MCP servers, sub-tools, a browser's renderer/GPU
// processes) instead of orphaning them to launchd. Without this, canceling a
// run would signal only the direct child.
func group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree is what exec.Cmd.Cancel calls when the context ends, and that
// contract reads os.ErrProcessDone as "nothing left to kill": exec then reports
// ctx.Err() to the caller. Any other error is what Wait returns instead —
// "exec: canceling Cmd: no such process" in place of context.Canceled, which
// the engine's outcome classification would record as a failure rather than a
// cancel. ESRCH is what the group signal returns once the group is gone (the
// child exited and was reaped before the cancel landed), so it is mapped to
// the sentinel exec expects.
func killTree(cmd *exec.Cmd) error {
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// Console windows are a Windows concept.
func hide(*exec.Cmd) {}
