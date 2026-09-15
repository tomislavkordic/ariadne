// Package sysproc is the platform-split subprocess plumbing shared by every
// place this app spawns children it must control:
//
//   - Group/KillTree: whole-tree termination for the long-running children
//     that must never orphan (the agent CLIs, the headless PDF browser). On
//     unix that is a process group + group-wide SIGKILL — helpers the child
//     spawned die with it instead of reparenting to launchd and, for an
//     agent, continuing to bill. Windows has no process-group signal, so the
//     tree is killed by PID instead.
//
//   - Hide: console-window suppression for short-lived helpers (git, the
//     launchers). A GUI process on Windows that execs a console binary
//     flashes a console window per call — and this app runs git on every
//     refresh. A no-op on unix, where the concept does not exist.
//
// The split lives HERE, once, because the callers' rationale is identical and
// the syscall surface is what differs: SysProcAttr has different fields per
// GOOS, and syscall.Kill does not exist on Windows, so the per-OS files are
// the only ones that mention either.
package sysproc

import "os/exec"

// Group arranges for cmd to be terminable as a tree (see KillTree), and hides
// any console window it would otherwise open on Windows. Must be called
// before cmd starts.
func Group(cmd *exec.Cmd) { group(cmd) }

// KillTree terminates cmd and every process it spawned. Safe on a cmd that
// never started (returns nil). Callers still pair this with exec.Cmd.WaitDelay:
// a descendant that escaped the tree (unix: re-setsid; Windows: a breakaway)
// can survive and hold the pipes, and WaitDelay is what unblocks Wait then.
func KillTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return killTree(cmd)
}

// Hide suppresses the console window a console-subsystem child would open on
// Windows. No-op elsewhere. Must be called before cmd starts, and is safe to
// combine with nothing else — it does not group the child.
func Hide(cmd *exec.Cmd) { hide(cmd) }
