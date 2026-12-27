//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// configureShellCmd starts the shell in its own process group so that killTree
// can take down the shell and every child it spawned.
func configureShellCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree terminates a command and its process group.
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	// Negative pid targets the whole process group created by configureShellCmd.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
