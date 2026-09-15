//go:build windows

package sysproc

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// CREATE_NO_WINDOW: the child gets no console at all — quieter than
// HideWindow (which creates one and hides it). Not exported by the syscall
// package, and pulling in x/sys/windows for one constant is against the
// dependency bias.
const createNoWindow = 0x08000000

// A new process group isolates the child from our console-control events;
// CREATE_NO_WINDOW stops the agent/browser from flashing a console. Tree
// termination happens in killTree — Windows has no group-wide signal.
func group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow,
	}
}

// taskkill /T walks the child's process tree by parent PID — the closest
// Windows equivalent of the unix group SIGKILL. It can miss a descendant
// whose parent already exited (PID-chain break), which is why callers keep
// WaitDelay as the backstop. Falls back to killing the direct child if
// taskkill itself fails (it ships with every Windows since XP, but PATH can
// be strange).
func killTree(cmd *exec.Cmd) error {
	// Bounded: a wedged taskkill would otherwise park the Cancel goroutine
	// forever (WaitDelay frees Wait either way, but the kill intent would
	// silently leak). On expiry or failure, fall back to the direct kill.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	kill := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	hide(kill)
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

func hide(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
