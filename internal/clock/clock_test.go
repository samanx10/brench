package clock

import (
	"os"
	"sort"
	"testing"
	"time"
)

func TestMonotonic(t *testing.T) {
	prev := Now()
	for i := 0; i < 1_000_000; i++ {
		now := Now()
		if now.Before(prev) {
			t.Fatalf("clock went backwards at read %d: %v after %v", i, now.Sub(prev), prev)
		}
		prev = now
	}
}

func TestSinceUntil(t *testing.T) {
	a := Now()
	time.Sleep(2 * time.Millisecond)
	if d := Since(a); d < time.Millisecond || d > time.Second {
		t.Fatalf("Since after a 2 ms sleep = %v", d)
	}
	if d := Until(a.Add(time.Hour)); d < 59*time.Minute || d > time.Hour {
		t.Fatalf("Until = %v", d)
	}
}

// TestTracksRuntimeClock checks that Now does not drift from time.Now over a
// short interval (beyond the runtime clock's own step).
func TestTracksRuntimeClock(t *testing.T) {
	a, ra := Now(), time.Now()
	time.Sleep(200 * time.Millisecond)
	d, rd := Since(a), time.Since(ra)
	if diff := (d - rd).Abs(); diff > 20*time.Millisecond {
		t.Fatalf("clock elapsed %v, runtime elapsed %v", d, rd)
	}
}

// TestResolution reports the observed step and fails when it is coarser than
// 10 µs. Scheduling noise on a shared CI runner can only make steps larger
// when the reader is descheduled; the median step is what is checked, so the
// test is robust, but BRENCH_SKIP_CLOCK_RESOLUTION=1 skips it.
func TestResolution(t *testing.T) {
	if os.Getenv("BRENCH_SKIP_CLOCK_RESOLUTION") != "" {
		t.Skip("BRENCH_SKIP_CLOCK_RESOLUTION set")
	}
	in := Describe()
	t.Logf("source=%s runtimeStep=%v reason=%q", in.Source, in.RuntimeStep, in.Reason)
	if in.Source == "runtime" && in.Reason == "forced by BRENCH_CLOCK=runtime" {
		t.Skip("runtime clock forced")
	}
	var steps []time.Duration
	prev := Now()
	deadline := prev.Add(200 * time.Millisecond)
	for len(steps) < 1000 {
		now := Now()
		if now.After(deadline) {
			break
		}
		if d := now.Sub(prev); d > 0 {
			steps = append(steps, d)
			prev = now
		}
	}
	if len(steps) < 10 {
		t.Fatalf("only %d clock changes in 200 ms", len(steps))
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i] < steps[j] })
	med := steps[len(steps)/2]
	t.Logf("steps=%d min=%v median=%v max=%v", len(steps), steps[0], med, steps[len(steps)-1])
	if med > 10*time.Microsecond {
		t.Fatalf("median clock step %v, want <= 10µs", med)
	}
}

func TestTicksToDuration(t *testing.T) {
	cases := []struct {
		ticks, freq int64
		want        time.Duration
	}{
		{10_000_000, 10_000_000, time.Second},
		{3_000_000, 3_000_000, time.Second},
		{3, 3_000_000, time.Microsecond},
		{24 * 3600 * 3_579_545, 3_579_545, 24 * time.Hour}, // would overflow ticks*1e9
	}
	for _, c := range cases {
		if got := ticksToDuration(c.ticks, c.freq); got != c.want {
			t.Errorf("ticks %d at %d Hz = %v, want %v", c.ticks, c.freq, got, c.want)
		}
	}
}

func BenchmarkNow(b *testing.B) {
	b.ReportAllocs()
	var t time.Time
	for i := 0; i < b.N; i++ {
		t = Now()
	}
	_ = t
}

func BenchmarkTimeNow(b *testing.B) {
	b.ReportAllocs()
	var t time.Time
	for i := 0; i < b.N; i++ {
		t = time.Now()
	}
	_ = t
}

func BenchmarkSinceParallel(b *testing.B) {
	b.ReportAllocs()
	start := Now()
	b.RunParallel(func(pb *testing.PB) {
		var d time.Duration
		for pb.Next() {
			d += Since(start)
		}
		_ = d
	})
}
