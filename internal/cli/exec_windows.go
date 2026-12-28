//go:build windows

package cli

import (
	"os/exec"
	"strconv"
	"syscall"
)

const createNewProcessGroup = 0x00000200

// setProcessGroup starts the server in a new process group: a Ctrl-C in
// brench's console is brench's to handle, and CTRL_BREAK can be sent to the
// server's group alone.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// setShellCmdLine hands cmd.exe the command line exactly as the user wrote
// it. Go would quote the command as one argument and escape its inner
// quotes as \", which cmd does not understand; cmd /s /c "..." strips only
// the outer quotes and runs the rest verbatim.
func setShellCmdLine(cmd *exec.Cmd, command string) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = `cmd /s /c "` + command + `"`
}

var procGenerateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

// interruptTree sends CTRL_BREAK to the server's process group (servers
// that handle os.Interrupt shut down cleanly). Without a shared console it
// does nothing and killTree ends the tree.
func interruptTree(cmd *exec.Cmd) {
	if cmd.Process == nil || procGenerateConsoleCtrlEvent.Find() != nil {
		return
	}
	const ctrlBreakEvent = 1
	_, _, _ = procGenerateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(cmd.Process.Pid))
}

// killTree ends the server and every process it started (taskkill /T /F).
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if kill.Run() != nil {
		_ = cmd.Process.Kill()
	}
}

// privateTempDir is dir: the temp folder on Windows is the user's own.
func privateTempDir(dir string) string { return dir }
