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
	if len(fr.Samples) != maxSamples {
		t.Fatalf("%d samples from %d requests, want %d", len(fr.Samples), fr.Metrics.TotalRequests, maxSamples)
	}
	first, last := fr.Samples[0].T, fr.Samples[len(fr.Samples)-1].T
	if first > 0.1 || last < 1.9 {
		t.Fatalf("samples span %.2f..%.2f s, want the whole 2 s window", first, last)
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
	o = buildOmission(models.ExecutorConstantRate, mk(5*time.Millisecond, 5*time.Millisecond, 100), 7)
	if !strings.HasPrefix(o.Verdict, "No hidden queueing") || !strings.Contains(o.Verdict, "7 scheduled requests were never sent") {
		t.Fatalf("verdict %q", o.Verdict)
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
