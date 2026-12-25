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
	s, err := startPTY(cmd, cols, rows)
	if err != nil {
		return capture{}, err
	}
	ctrlAt := -1
	if !s.wait(stopAfter) {
		ctrlAt = len(s.output())
		s.send([]byte{0x03})
		s.wait(timeout)
	}
	c, err := s.finish()
	c.ctrlAt = ctrlAt
	return c, err
}

// ptySession is one command running in a pseudo-console.
type ptySession struct {
	hpc, inW, outR, proc windows.Handle
	mu                   sync.Mutex
	buf                  []byte
	readDone             chan struct{}
}

// startPTY starts cmd inside a cols×rows ConPTY and keeps reading what it
// renders.
func startPTY(cmd []string, cols, rows int) (*ptySession, error) {
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		return nil, fmt.Errorf("output pipe: %w", err)
	}
	var hpc windows.Handle
	size := windows.Coord{X: int16(cols), Y: int16(rows)}
	if err := windows.CreatePseudoConsole(size, inR, outW, 0, &hpc); err != nil {
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}
	// The pseudo-console holds its own references now.
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)

	s := &ptySession{hpc: hpc, inW: inW, outR: outR, readDone: make(chan struct{})}
	go func() {
		defer close(s.readDone)
		p := make([]byte, 32<<10)
		for {
			var n uint32
			err := windows.ReadFile(outR, p, &n, nil)
			if n > 0 {
				s.mu.Lock()
				s.buf = append(s.buf, p[:n]...)
				s.mu.Unlock()
			}
			if err != nil || n == 0 {
				return
			}
		}
	}()

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The attribute value is the HPCON itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc)); err != nil {
		return nil, fmt.Errorf("attribute: %w", err)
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
		return nil, err
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		nil, nil, &si.StartupInfo, &pi); err != nil {
		windows.ClosePseudoConsole(hpc)
		return nil, fmt.Errorf("CreateProcess: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	s.proc = pi.Process
	return s, nil
}

// send writes keys to the console's input.
func (s *ptySession) send(b []byte) {
	var n uint32
	windows.WriteFile(s.inW, b, &n, nil)
}

// output is a copy of everything rendered so far.
func (s *ptySession) output() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.buf...)
}

// wait reports whether the command exited within d.
func (s *ptySession) wait(d time.Duration) bool {
	ev, _ := windows.WaitForSingleObject(s.proc, uint32(d/time.Millisecond))
	return ev != uint32(windows.WAIT_TIMEOUT)
}

// finish kills the command if it is still running, closes the console and
// returns the whole capture with the exit code.
func (s *ptySession) finish() (capture, error) {
	defer windows.CloseHandle(s.proc)
	if !s.wait(0) {
		windows.TerminateProcess(s.proc, 1)
		windows.WaitForSingleObject(s.proc, windows.INFINITE)
	}
	c := capture{exitCode: -1, ctrlAt: -1}
	var code uint32
	if err := windows.GetExitCodeProcess(s.proc, &code); err == nil {
		c.exitCode = int(code)
	}
	// Let conhost flush its last paint, then close; ClosePseudoConsole ends
	// the output pipe, which stops the reader.
	time.Sleep(500 * time.Millisecond)
	windows.ClosePseudoConsole(s.hpc)
	select {
	case <-s.readDone:
	case <-time.After(5 * time.Second):
		return c, errors.New("output pipe did not close")
	}
	windows.CloseHandle(s.outR)
	windows.CloseHandle(s.inW)
	c.out = s.output()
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
