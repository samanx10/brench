//go:build windows

package clock

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// coarseStep is the runtime clock step above which QPC is used instead.
const coarseStep = 10 * time.Microsecond

var (
	useQPC  bool
	qpcProc uintptr   // address of kernel32!QueryPerformanceCounter
	qpcFreq int64     // ticks per second
	qpcBase int64     // counter value at anchor
	anchor  time.Time // time.Now at qpcBase
	info    Info
)

func init() {
	info = choose(os.Getenv("BRENCH_CLOCK"))
}

// choose picks the clock. BRENCH_CLOCK=runtime or =qpc forces a source (for
// diagnosis and before/after comparisons); otherwise QPC is used when the
// runtime clock's step is coarser than coarseStep.
func choose(force string) Info {
	step := runtimeStep()
	in := Info{Source: "runtime", RuntimeStep: step}
	if force == "runtime" {
		in.Reason = "forced by BRENCH_CLOCK=runtime"
		return in
	}
	if force != "qpc" && step > 0 && step <= coarseStep {
		in.Reason = fmt.Sprintf("time.Now's monotonic step is %v, fine enough", step)
		return in
	}
	if err := initQPC(); err != nil {
		in.Reason = "QueryPerformanceCounter unavailable (" + err.Error() + "); latencies are quantized to the runtime clock step"
		return in
	}
	useQPC = true
	in.Source = "qpc"
	if force == "qpc" {
		in.Reason = "forced by BRENCH_CLOCK=qpc"
	} else {
		in.Reason = fmt.Sprintf("time.Now's monotonic step is %v; using QueryPerformanceCounter (%d Hz)", step, qpcFreq)
	}
	return in
}

func initQPC() error {
	k32 := syscall.NewLazyDLL("kernel32.dll")
	p, f := k32.NewProc("QueryPerformanceCounter"), k32.NewProc("QueryPerformanceFrequency")
	if err := p.Find(); err != nil {
		return err
	}
	if err := f.Find(); err != nil {
		return err
	}
	var freq int64
	if r, _, err := syscall.SyscallN(f.Addr(), uintptr(unsafe.Pointer(&freq))); r == 0 || freq <= 0 {
		return fmt.Errorf("QueryPerformanceFrequency: %v", err)
	}
	qpcProc, qpcFreq = p.Addr(), freq
	anchor, qpcBase = time.Now(), qpc()
	return nil
}

// runtimeStep returns the smallest change seen in time.Now's monotonic
// reading over a few ticks, giving up after about 40 ms (0 = never moved).
func runtimeStep() time.Duration {
	deadline := 40 * time.Millisecond
	t0 := time.Now()
	prev := t0
	best := time.Duration(0)
	for changes := 0; changes < 3; {
		now := time.Now()
		if d := now.Sub(prev); d > 0 {
			if best == 0 || d < best {
				best = d
			}
			prev = now
			changes++
		}
		if now.Sub(t0) > deadline {
			break
		}
	}
	return best
}

func qpc() int64 {
	var v int64
	syscall.SyscallN(qpcProc, uintptr(unsafe.Pointer(&v)))
	return v
}

// Now returns the current time. When the runtime clock is coarse it is the
// start-up anchor plus the QueryPerformanceCounter time elapsed since, so its
// monotonic reading has the counter's resolution.
func Now() time.Time {
	if !useQPC {
		return time.Now()
	}
	return anchor.Add(ticksToDuration(qpc()-qpcBase, qpcFreq))
}
