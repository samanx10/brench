package loadtest

import (
	"runtime"
	"time"

	"github.com/samanx10/brench/internal/clock"
)

// Client CPU: how busy brench itself was during the measured window. A
// load generator that runs out of CPU sends late and reads late, so the
// target's numbers are then a floor of what it can do, and the report says
// so (insights rule client-bottleneck).
//
// The engine reads the process's CPU time (user + system, every goroutine
// and every engine in the process) when the measured window starts and
// when it ends, and divides the difference by the window's wall time times
// the CPUs Go may use (GOMAXPROCS, which follows a container's CPU limit,
// at most runtime.NumCPU). 100% means every CPU brench may use was busy the
// whole time. Two samples per run; nothing on the request path.

// cpuSample is the process CPU time at a wall-clock instant.
type cpuSample struct {
	at  time.Time
	cpu time.Duration
	ok  bool
}

func takeCPUSample() cpuSample {
	cpu, ok := processCPU()
	return cpuSample{at: clock.Now(), cpu: cpu, ok: ok}
}

// minCPUWindow is the shortest window a CPU share is reported for: the
// process times tick at about 15.6 ms on Windows.
const minCPUWindow = 500 * time.Millisecond

// cpuPercent is the CPU share between a and b, 0-100 of the CPUs Go may
// use; 0 when it could not be measured.
func cpuPercent(a, b cpuSample) float64 {
	if !a.ok || !b.ok {
		return 0
	}
	wall := b.at.Sub(a.at)
	if wall < minCPUWindow || b.cpu < a.cpu {
		return 0
	}
	cpus := min(runtime.GOMAXPROCS(0), runtime.NumCPU())
	pct := float64(b.cpu-a.cpu) / (float64(wall) * float64(max(cpus, 1))) * 100
	return roundTo(min(pct, 100), 1)
}
