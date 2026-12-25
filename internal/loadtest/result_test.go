package loadtest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestReportV2Sections(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 2, RequestsPerSecond: 3000, Workers: 20, TimeoutSeconds: 5})
	if fr.SchemaVersion != 2 {
		t.Fatalf("schemaVersion %d", fr.SchemaVersion)
	}
	var inBars int64
	for _, b := range fr.Histogram {
		inBars += b.Count
	}
	if len(fr.Histogram) == 0 || len(fr.Histogram) > 81 || inBars != fr.Latency.Count {
		t.Fatalf("%d bars holding %d of %d requests", len(fr.Histogram), inBars, fr.Latency.Count)
	}
	// The sample is every request up to maxSamples, then a uniform reservoir.
	// A busy machine sends fewer than the 6000 scheduled requests (slots are
	// dropped when all 20 senders are behind), so the expected count follows
	// from what was actually sent rather than from the schedule.
	if want := min(int64(maxSamples), fr.Metrics.TotalRequests); int64(len(fr.Samples)) != want {
		t.Fatalf("%d samples from %d requests, want %d", len(fr.Samples), fr.Metrics.TotalRequests, want)
	}
	// The samples cover the run: the first lies in the first second that
	// had requests and the last in the last one (intended start times, so
	// a stall cannot move them out of their window).
	first, last := fr.Samples[0].T, fr.Samples[len(fr.Samples)-1].T
	var busy []models.IntervalStat
	for _, iv := range fr.Intervals {
		if iv.Requests > 0 {
			busy = append(busy, iv)
		}
	}
	if len(busy) == 0 || first > busy[0].T || last < busy[len(busy)-1].T-1 {
		t.Fatalf("samples span %.2f..%.2f s, want the whole window (busy intervals %+v)", first, last, busy)
	}
	env := fr.Environment
	if env == nil || env.GoVersion == "" || env.OS == "" || env.CPUs == 0 || env.GOMAXPROCS == 0 || env.BrenchVersion == "" {
		t.Fatalf("environment %+v", env)
	}
	if o := fr.Omission; o == nil || !o.Corrected || o.Executor != models.ExecutorConstantRate || o.Verdict == "" {
		t.Fatalf("omission %+v", fr.Omission)
	}

	// Nothing personal in the serialized report.
	raw, _ := json.Marshal(fr)
	host, _ := os.Hostname()
	if host != "" && strings.Contains(string(raw), host) {
		t.Fatalf("report contains the hostname %q", host)
	}
	if u := os.Getenv("USER"); u != "" && strings.Contains(string(raw), `"`+u+`"`) {
		t.Fatalf("report contains the user name")
	}
}

func TestClosedRunOmissionSaysQueueingIsHidden(t *testing.T) {
	srv := okServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	o := fr.Omission
	if o == nil || o.Corrected || o.HiddenP99Ms != 0 || fr.ServiceTime != nil {
		t.Fatalf("closed omission %+v service %+v", o, fr.ServiceTime)
	}
	if !strings.Contains(o.Verdict, "hidden") {
		t.Fatalf("verdict %q", o.Verdict)
	}
}

func TestOmissionVerdicts(t *testing.T) {
	mk := func(corrected, service time.Duration, n int) *totals {
		tt := &totals{}
		for i := 0; i < n; i++ {
			tt.latency.Record(corrected)
			tt.service.Record(service)
		}
		tt.ok = int64(n)
		tt.lateStarts = int64(n / 2)
		tt.backlogged = int64(n / 2)
		tt.maxQueueDelay = corrected - service
		return tt
	}
	o := buildOmission(models.ExecutorConstantRate, mk(500*time.Millisecond, 5*time.Millisecond, 100), 0)
	if o.HiddenP99Ms < 494 || o.LateStartsPct != 50 || o.MaxQueueDelayMs != 495 {
		t.Fatalf("%+v", o)
	}
	if !strings.Contains(o.Verdict, "500.0 ms") || !strings.Contains(o.Verdict, "100x") {
		t.Fatalf("verdict %q", o.Verdict)
	}
	if strings.Contains(o.Verdict, "would have reported") || !strings.Contains(o.Verdict, "typically report a lower p99") {
		t.Fatalf("closed-loop comparison must say lower, not equal to service time: %q", o.Verdict)
	}
	// Backlog or drops: within 10%, but not "no hidden queueing".
	o = buildOmission(models.ExecutorConstantRate, mk(5*time.Millisecond, 5*time.Millisecond, 100), 7)
	if strings.Contains(o.Verdict, "No hidden queueing") || !strings.Contains(o.Verdict, "within 10%") || !strings.Contains(o.Verdict, "7 scheduled requests were never sent") {
		t.Fatalf("verdict %q", o.Verdict)
	}
	// Clean: on schedule, no backlog, no stall.
	clean := mk(5*time.Millisecond, 5*time.Millisecond, 100)
	clean.backlogged = 0
	if o := buildOmission(models.ExecutorConstantRate, clean, 0); !strings.HasPrefix(o.Verdict, "No hidden queueing") {
		t.Fatalf("clean verdict %q", o.Verdict)
	}
	// A stall at the target: service p99 far above service p50 while requests
	// went out on schedule. Must not claim "no hidden queueing".
	stall := &totals{}
	for i := 0; i < 1000; i++ {
		d := 2 * time.Millisecond
		if i%50 == 0 {
			d = 300 * time.Millisecond
		}
		stall.latency.Record(d + 100*time.Microsecond)
		stall.service.Record(d)
	}
	stall.ok = 1000
	if o := buildOmission(models.ExecutorConstantRate, stall, 0); strings.Contains(o.Verdict, "No hidden queueing") || !strings.Contains(o.Verdict, "the target stalled") {
		t.Fatalf("stall verdict %q", o.Verdict)
	}
	// The same tail with time to first byte to match: still the target.
	for i := 0; i < 1000; i++ {
		d := 2 * time.Millisecond
		if i%50 == 0 {
			d = 300 * time.Millisecond
		}
		stall.phases.record(&phaseTimes{conn: connReused, d: [numPhases]time.Duration{-1, -1, -1, d, 0}})
	}
	if o := buildOmission(models.ExecutorConstantRate, stall, 0); !strings.Contains(o.Verdict, "the target stalled") {
		t.Fatalf("stall with ttfb verdict %q", o.Verdict)
	}
	// Slow service time but fast first byte: the load generator, not the
	// target (seen on a CPU-starved machine in distributed loopback runs).
	starved := &totals{}
	for i := 0; i < 1000; i++ {
		d := 2 * time.Millisecond
		if i%50 == 0 {
			d = 300 * time.Millisecond
		}
		starved.latency.Record(d + 100*time.Microsecond)
		starved.service.Record(d)
		starved.phases.record(&phaseTimes{conn: connReused, d: [numPhases]time.Duration{-1, -1, -1, time.Millisecond, d - time.Millisecond}})
	}
	starved.ok = 1000
	if o := buildOmission(models.ExecutorConstantRate, starved, 0); strings.Contains(o.Verdict, "target stalled") || !strings.Contains(o.Verdict, "load generator") {
		t.Fatalf("starved verdict %q", o.Verdict)
	}
	jitter := mk(3*time.Millisecond, 200*time.Microsecond, 100)
	jitter.backlogged = 0
	if o := buildOmission(models.ExecutorConstantRate, jitter, 0); !strings.Contains(o.Verdict, "load generator starting requests late") {
		t.Fatalf("lateness without a backlog must not be blamed on the target: %q", o.Verdict)
	}
	o = buildOmission(models.ExecutorConstantRate, &totals{}, 0)
	if !strings.HasPrefix(o.Verdict, "No requests") {
		t.Fatalf("verdict %q", o.Verdict)
	}
}

// Verdict sentences keep one unit: a sub-millisecond p50 next to a
// millisecond p99 reads "0.629 ms", not "629 µs".
func TestFmtDurKeepsMilliseconds(t *testing.T) {
	for d, want := range map[time.Duration]string{
		629 * time.Microsecond: "0.629 ms", 40 * time.Microsecond: "0.040 ms", 500 * time.Nanosecond: "<0.001 ms",
		1540 * time.Microsecond: "1.54 ms", 42 * time.Millisecond: "42.0 ms", 1310 * time.Millisecond: "1.31 s",
	} {
		if got := fmtDur(d); got != want {
			t.Errorf("fmtDur(%v) = %q, want %q", d, got, want)
		}
	}
}
