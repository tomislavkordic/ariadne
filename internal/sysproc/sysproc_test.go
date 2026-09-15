//go:build !windows

// Drives /bin/sh children; the Windows half needs its own fixtures, runnable
// only on a Windows machine.
package sysproc

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

// KillTree must take down the child AND its descendants. Spawn a shell that
// spawns a sleeper; after KillTree, Wait must return promptly instead of
// blocking on the grandchild holding the pipes. The pipe is the point: with no
// Stdout/Stderr writer os/exec opens no pipe, Wait returns the instant the
// shell dies whether or not the sleeper survived, and the test could not fail.
// A non-*os.File writer makes exec create the pipe and the copy goroutine Wait
// joins — the production shape (CapWriter) — so a surviving grandchild holding
// its inherited stdout is exactly what would hang this.
func TestKillTreeKillsDescendants(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "sleep 30 & wait")
	var sink bytes.Buffer
	cmd.Stdout = &sink
	cmd.Stderr = &sink
	Group(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := KillTree(cmd); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done: // killed — the error itself is expected (signal: killed)
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return after KillTree — descendants survived")
	}
}

// A second KillTree on a group that is already gone reports os.ErrProcessDone,
// the value exec.Cmd.Cancel reads as "nothing left to kill" so Wait returns
// ctx.Err() rather than "canceling Cmd: no such process".
func TestKillTreeOnAReapedGroupIsProcessDone(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	Group(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := KillTree(cmd); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait() // reaps the leader; the group has no member left
	if err := KillTree(cmd); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("KillTree on a reaped group = %v, want os.ErrProcessDone", err)
	}
}

// A cmd that never started is a safe no-op, not a panic.
func TestKillTreeBeforeStart(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "true")
	Group(cmd)
	if err := KillTree(cmd); err != nil {
		t.Fatal(err)
	}
}
