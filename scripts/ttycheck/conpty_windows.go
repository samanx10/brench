//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSetConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

// runPTY starts cmd inside a cols×rows ConPTY, sends Ctrl-C (byte 0x03, which
// conhost turns into CTRL_C_EVENT for the attached processes) after
// stopAfter, and returns everything the pseudo-console rendered.
func runPTY(cmd []string, cols, rows int, stopAfter, timeout time.Duration) (capture, error) {
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return capture{}, fmt.Errorf("input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		return capture{}, fmt.Errorf("output pipe: %w", err)
	}
	var hpc windows.Handle
	size := windows.Coord{X: int16(cols), Y: int16(rows)}
	if err := windows.CreatePseudoConsole(size, inR, outW, 0, &hpc); err != nil {
		return capture{}, fmt.Errorf("CreatePseudoConsole: %w", err)
	}
	// The pseudo-console holds its own references now.
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)

	var (
		mu  sync.Mutex
		buf []byte
	)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		p := make([]byte, 32<<10)
		for {
			var n uint32
			err := windows.ReadFile(outR, p, &n, nil)
			if n > 0 {
				mu.Lock()
				buf = append(buf, p[:n]...)
				mu.Unlock()
			}
			if err != nil || n == 0 {
				return
			}
		}
	}()

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return capture{}, err
	}
	defer attrs.Delete()
	// The attribute value is the HPCON itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc)); err != nil {
		return capture{}, fmt.Errorf("attribute: %w", err)
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	// No std handles: without this flag a child of a process whose stdio is
	// redirected inherits those pipes instead of the pseudo-console.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.ProcThreadAttributeList = attrs.List()

	// Children inherit "ignore Ctrl-C" (SetConsoleCtrlHandler(NULL, TRUE)),
	// and shells and CI runners often start us with it set. Clear it so the
	// command reacts to Ctrl-C like it would in a fresh terminal.
	procSetConsoleCtrlHandler.Call(0, 0)

	line, err := windows.UTF16PtrFromString(cmdLine(cmd))
	if err != nil {
		return capture{}, err
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		nil, nil, &si.StartupInfo, &pi); err != nil {
		windows.ClosePseudoConsole(hpc)
		return capture{}, fmt.Errorf("CreateProcess: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)

	c := capture{exitCode: -1, ctrlAt: -1}
	ev, _ := windows.WaitForSingleObject(pi.Process, uint32(stopAfter/time.Millisecond))
	if ev == uint32(windows.WAIT_TIMEOUT) {
		mu.Lock()
		c.ctrlAt = len(buf)
		mu.Unlock()
		var n uint32
		windows.WriteFile(inW, []byte{0x03}, &n, nil)
		ev, _ = windows.WaitForSingleObject(pi.Process, uint32(timeout/time.Millisecond))
		if ev == uint32(windows.WAIT_TIMEOUT) {
			windows.TerminateProcess(pi.Process, 1)
			windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		}
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err == nil {
		c.exitCode = int(code)
	}
	// Let conhost flush its last paint, then close; ClosePseudoConsole ends
	// the output pipe, which stops the reader.
	time.Sleep(500 * time.Millisecond)
	windows.ClosePseudoConsole(hpc)
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		return c, errors.New("output pipe did not close")
	}
	windows.CloseHandle(outR)
	windows.CloseHandle(inW)
	mu.Lock()
	c.out = buf
	mu.Unlock()
	return c, nil
}

// cmdLine quotes argv the way CommandLineToArgvW reads it back.
func cmdLine(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = syscall.EscapeArg(a)
	}
	return strings.Join(q, " ")
}
