package loadtest

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// A run whose SLO is clearly broken stops soon after --abort-after, keeps
// the part that ran and says why.
func TestAbortOnFailStopsTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	cfg := models.TestConfig{
		URL: srv.URL, Method: "GET", Workers: 4, RequestsPerSecond: 400, DurationSeconds: 20, TimeoutSeconds: 2,
		SLO: "error-rate{status=5xx}<1%", AbortOnFail: true, AbortAfterSeconds: 1,
	}
	start := time.Now()
	e := NewEngine("t", cfg, testLimits())
	// The engine's log lines, this one included, go to its own logger.
	var logBuf lockedBuffer
	e.SetLogger(slog.New(slog.NewTextHandler(&logBuf, nil)))
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitDone(t, e, 15*time.Second)
	fr := e.FinalResult()
	if !strings.Contains(logBuf.String(), "SLO failed, stopping the run") {
		t.Errorf("the abort was not logged to the engine's logger:\n%s", logBuf.String())
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("the run took %v: it should stop about a second after the delay", took)
	}
	a := fr.Aborted
	if a == nil {
		t.Fatalf("not aborted: status %s, %d requests", fr.Test.Status, fr.Metrics.TotalRequests)
	}
	if fr.Test.Status != models.StatusCancelled {
		t.Errorf("status %s, want cancelled", fr.Test.Status)
	}
	if a.Check != "error-rate{status=5xx}<1%" || a.Actual != 100 || a.Unit != "%" || a.Requests < 100 || a.AtSeconds < 1 {
		t.Errorf("abort info %+v", a)
	}
	if !strings.Contains(a.Reason, "by --abort-on-fail") || !strings.Contains(a.Reason, "error-rate{status=5xx}<1% missed") {
		t.Errorf("reason %q", a.Reason)
	}
	if fr.DurationSec >= 10 || fr.DurationSec < 1 {
		t.Errorf("measured %vs: the numbers must cover only the part that ran", fr.DurationSec)
	}
	if fr.SLO == nil || fr.SLO.Pass {
		t.Errorf("the SLO of an aborted run must read missed: %+v", fr.SLO)
	}
}

// A passing SLO, or a percentile with too few requests to judge, never stops
// the run.
func TestAbortOnFailKeepsGoing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Millisecond)
	}))
	defer srv.Close()
	for _, spec := range []string{
		"error-rate<1%,p50<2s",       // met
		"p999<1ms",                   // missed, but p99.9 needs 10,000 requests; 3 s at 50/s is 150
		"requests>100000,rps>100000", // judged at the end only
	} {
		cfg := models.TestConfig{
			URL: srv.URL, Method: "GET", Workers: 2, RequestsPerSecond: 50, DurationSeconds: 3, TimeoutSeconds: 2,
			SLO: spec, AbortOnFail: true, AbortAfterSeconds: 1,
		}
		fr := runEngine(t, cfg)
		if fr.Aborted != nil || fr.Test.Status != models.StatusCompleted {
			t.Errorf("%s: aborted %+v, status %s", spec, fr.Aborted, fr.Test.Status)
		}
	}
}

func TestAbortOnFailNeedsSLO(t *testing.T) {
	err := ValidateConfig(models.TestConfig{URL: "http://127.0.0.1:1/", Method: "GET", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 1, AbortOnFail: true}, testLimits())
	if err == nil || !strings.Contains(err.Error(), "give the checks with --slo") {
		t.Errorf("err = %v", err)
	}
}

func TestSLOStepNamesChecked(t *testing.T) {
	cfg := models.TestConfig{URL: "http://127.0.0.1:1/", Method: "GET", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 1,
		Scenario: &models.Scenario{Steps: []models.Step{{Name: "login", Method: "POST", URL: "http://127.0.0.1:1/login"}, {URL: "http://127.0.0.1:1/items?x=1"}}}}
	for spec, want := range map[string]string{
		"p99{step=login}<1s":        "",
		"p99{step=LOGIN}<1s":        "",
		`p99{step="GET /items"}<1s`: "",
		"p99{step=logout}<1s":       `no step named "logout" (steps: login, GET /items)`,
	} {
		c := cfg
		c.SLO = spec
		err := ValidateConfig(c, testLimits())
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", spec, err, want)
		}
	}
	c := cfg
	c.Scenario, c.SLO = nil, "p99{step=login}<1s"
	if err := ValidateConfig(c, testLimits()); err == nil || !strings.Contains(err.Error(), "needs a scenario") {
		t.Errorf("no scenario: err = %v", err)
	}
}

// lockedBuffer is a bytes.Buffer safe for a logger and a test to share.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
