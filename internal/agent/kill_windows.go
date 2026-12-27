//go:build windows

package agent

import (
	"os/exec"
	"strconv"
	"syscall"
)

// hideConsoleWindow starts a console program without any visible window.
// bivir code is a GUI-subsystem app, so without these flags Windows would pop
// up a console window for every command the agent runs.
func hideConsoleWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// configureShellCmd prepares cmd so killTree can stop all child processes and
// the command runs invisibly. On Windows the tree is terminated with
// taskkill /T, so nothing else is needed here.
func configureShellCmd(cmd *exec.Cmd) {
	hideConsoleWindow(cmd)
}

// killTree terminates a command and all of its child processes.
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	hideConsoleWindow(kill)
	_ = kill.Run()
	_ = cmd.Process.Kill()
}
