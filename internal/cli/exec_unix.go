//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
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

// privateTempDir is dir when it is this user's own private directory
// (created 0700, or an older brench's 0755 one, tightened). /tmp is shared:
// a dir another user made first, a symlink or a group- or world-writable
// one could be read, or let a planted symlink truncate a file of ours, so a
// fresh private dir of a random name is used instead.
func privateTempDir(dir string) string {
	if err := os.MkdirAll(dir, 0o700); err == nil {
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() && fi.Mode().Perm()&0o022 == 0 {
				if fi.Mode().Perm()&0o077 == 0 || os.Chmod(dir, 0o700) == nil {
					return dir
				}
			}
		}
	}
	if d, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+"-*"); err == nil {
		return d
	}
	return dir
}
