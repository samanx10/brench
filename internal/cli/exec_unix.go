//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the server in its own process group, so stopping
// it reaches every process it starts (go run's child, npm's node) and a
// Ctrl-C in brench's terminal is brench's to handle.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// setShellCmdLine does nothing: sh -c takes the command as one argument.
func setShellCmdLine(*exec.Cmd, string) {}

// interruptTree sends SIGTERM to the server's process group.
func interruptTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}

// killTree sends SIGKILL to the server's process group.
func killTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
