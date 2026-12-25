// Command clockprobe measures the observed step of Go's monotonic and wall
// clocks and how late time.Sleep wakes up (the Sprint 7 macOS clock check).
package main

import (
	"fmt"
	"runtime"
	"sort"
	"time"
)

func q(d []time.Duration, p float64) time.Duration { return d[int(p*float64(len(d)-1))] }

func summary(name string, d []time.Duration) {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	fmt.Printf("%-28s n=%d min=%v p50=%v p90=%v p99=%v max=%v\n", name, len(d), d[0], q(d, .5), q(d, .9), q(d, .99), d[len(d)-1])
}

func main() {
	fmt.Println(runtime.GOOS, runtime.GOARCH, runtime.Version(), "GOMAXPROCS", runtime.GOMAXPROCS(0))
	const n = 20000
	var mono, wall []time.Duration
	base := time.Now()
	last := time.Since(base)
	for len(mono) < n {
		if d := time.Since(base); d != last {
			mono = append(mono, d-last)
			last = d
		}
	}
	lw := time.Now().UnixNano()
	for len(wall) < n {
		if w := time.Now().UnixNano(); w != lw {
			wall = append(wall, time.Duration(w-lw))
			lw = w
		}
	}
	summary("step time.Since (monotonic)", mono)
	summary("step UnixNano (wall)", wall)
	for _, s := range []time.Duration{50 * time.Microsecond, 200 * time.Microsecond, time.Millisecond} {
		var late []time.Duration
		for i := 0; i < 2000; i++ {
			t := time.Now()
			time.Sleep(s)
			late = append(late, time.Since(t)-s)
		}
		summary(fmt.Sprintf("sleep %v overshoot", s), late)
	}
	for _, s := range []time.Duration{200 * time.Microsecond, time.Millisecond} {
		var late []time.Duration
		for i := 0; i < 2000; i++ {
			t := time.Now()
			<-time.After(s)
			late = append(late, time.Since(t)-s)
		}
		summary(fmt.Sprintf("time.After %v overshoot", s), late)
	}
}
