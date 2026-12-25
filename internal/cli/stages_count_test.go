package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// -n with --stages: rate stages end their schedule after n requests (the
// duration stays the stages'); worker stages stop at the count.
func TestRequestsWithStages(t *testing.T) {
	srv := target(t)
	// 1s:40,1s:40 schedules 20 then 40: request 30 is the last, the next
	// would be due at 1.25 s.
	fr, code, errs := runJSON(t, srv.URL, "--stages", "1s:40,1s:40", "-n", "30")
	if code != ExitOK || fr.Test.Config.DurationSeconds != 2 || fr.Test.Status != models.StatusCompleted {
		t.Fatalf("exit %d, config %+v, status %s: %s", code, fr.Test.Config, fr.Test.Status, errs)
	}
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; sent != 30 || fr.DurationSec != 1.25 {
		t.Fatalf("sent + dropped = %d in %vs, want 30 in 1.25s", sent, fr.DurationSec)
	}
	if !strings.Contains(errs, "the schedule ends after 30 requests, 1.25s into the stages' 2s") {
		t.Fatalf("no note: %s", errs)
	}
	// All 60 slots: the whole stages.
	fr, code, errs = runJSON(t, srv.URL, "--stages", "1s:40,1s:40", "-n", "60")
	if sent := fr.Metrics.TotalRequests + fr.Metrics.DroppedIterations; code != ExitOK || sent != 60 || fr.DurationSec != 2 {
		t.Fatalf("exit %d, sent %d in %vs: %s", code, sent, fr.DurationSec, errs)
	}
	usage(t, "the stages schedule only 60 requests in all", srv.URL, "--allow-private", "--stages", "1s:40,1s:40", "-n", "61")

	// Worker stages: the count ends the run before the stages do.
	fr, code, errs = runJSON(t, srv.URL, "--stages", "1s:2w,2s:2w", "-n", "25")
	if code != ExitOK || fr.Metrics.TotalRequests != 25 || fr.Test.Status != models.StatusCompleted || fr.Test.Config.DurationSeconds != 3 {
		t.Fatalf("exit %d, %d requests, status %s, config %+v: %s", code, fr.Metrics.TotalRequests, fr.Test.Status, fr.Test.Config, errs)
	}
	if !strings.Contains(errs, "whichever comes first") {
		t.Fatalf("no note: %s", errs)
	}
}

// --max-rate caps worker stages; on rate stages it is refused.
func TestMaxRateWithWorkerStages(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "--stages", "1s:4w,1s:4w", "--max-rate", "40")
	cfg := fr.Test.Config
	if code != ExitOK || cfg.Executor != models.ExecutorClosed || cfg.RequestsPerSecond != 40 || cfg.Workers != 4 || len(cfg.Stages) != 2 {
		t.Fatalf("exit %d, config %+v: %s", code, cfg, errs)
	}
	if n := fr.Metrics.TotalRequests; n < 40 || n > 83 {
		t.Fatalf("%d requests in 2 s capped at 40/s", n)
	}
	if fr.Intervals[1].Workers != 4 {
		t.Fatalf("windows %+v", fr.Intervals)
	}
	usage(t, "rate stages already set the rate", srv.URL, "--allow-private", "--stages", "1s:10", "--max-rate", "5")
	usage(t, "drop --executor", srv.URL, "--allow-private", "--stages", "1s:4w", "--max-rate", "5", "--executor", "constant-rate")

	// requestsPerSecond in a config file with worker stages is the same cap.
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(p, []byte("url: "+srv.URL+"\nrequestsPerSecond: 30\nstages:\n  - {durationSeconds: 1, workers: 2}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fr, code, errs = runJSON(t, "run", "-f", p)
	if code != ExitOK || fr.Test.Config.Executor != models.ExecutorClosed || fr.Metrics.TotalRequests > 32 || fr.Metrics.TotalRequests == 0 {
		t.Fatalf("config: exit %d, %+v, %d requests: %s", code, fr.Test.Config, fr.Metrics.TotalRequests, errs)
	}
}
