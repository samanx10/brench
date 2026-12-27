package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestArrivalFlag(t *testing.T) {
	srv := target(t)
	fr, code, errs := runJSON(t, srv.URL, "--rate", "50", "-d", "1", "--arrival", "poisson", "--seed", "7")
	if code != ExitOK || fr.Test.Config.Arrival != "poisson" || fr.Test.Config.ArrivalSeed == 0 {
		t.Fatalf("exit %d, config %+v: %s", code, fr.Test.Config, errs)
	}
	// --seed fixes the arrival seed: the same seed, the same arrivals.
	fr2, _, _ := runJSON(t, srv.URL, "--rate", "50", "-d", "1", "--arrival", "poisson", "--seed", "7")
	if fr2.Test.Config.ArrivalSeed != fr.Test.Config.ArrivalSeed {
		t.Fatalf("seeds %d and %d differ", fr.Test.Config.ArrivalSeed, fr2.Test.Config.ArrivalSeed)
	}
	fr, code, _ = runJSON(t, srv.URL, "--rate", "50", "-n", "40", "--arrival", "burst")
	if code != ExitOK || fr.Test.Config.Arrival != "burst:10" || fr.Metrics.TotalRequests+fr.Metrics.DroppedIterations != 40 {
		t.Fatalf("exit %d, arrival %q, %d requests", code, fr.Test.Config.Arrival, fr.Metrics.TotalRequests)
	}
	usage(t, "add --rate", srv.URL, "--allow-private", "--arrival", "poisson", "-n", "5")
	usage(t, "use uniform", srv.URL, "--allow-private", "--rate", "5", "--arrival", "zipf")
	usage(t, "N from 1", srv.URL, "--allow-private", "--rate", "5", "--arrival", "burst:0")

	a, out, _, _ := testApp(t)
	if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "--rate", "50", "-d", "1", "--arrival", "poisson", "--seed", "3"}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "poisson arrivals (seed ") {
		t.Fatalf("header does not name the arrivals:\n%s", out)
	}
}

func TestTraceFlags(t *testing.T) {
	var seen atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Traceparent"), "00-") {
			seen.Add(1)
		}
		w.Header().Set("Server-Timing", "db;dur=8, app;dur=2")
	}))
	defer srv.Close()
	fr, code, errs := runJSON(t, srv.URL, "-n", "30", "--trace-url", "https://jaeger.example.com/trace/{trace_id}")
	if code != ExitOK || !fr.Test.Config.Trace || len(fr.Exemplars) == 0 || seen.Load() < 30 {
		t.Fatalf("exit %d, trace %v, %d exemplars, %d traced requests: %s", code, fr.Test.Config.Trace, len(fr.Exemplars), seen.Load(), errs)
	}
	if fr.ServerTiming == nil || fr.ServerTiming.Metrics[0].Name != "db" {
		t.Fatalf("server timing %+v", fr.ServerTiming)
	}
	usage(t, "has no {trace_id}", srv.URL, "--allow-private", "--trace-url", "https://x.example/trace")
	usage(t, "not an http(s) URL", srv.URL, "--allow-private", "--trace-url", "javascript:{trace_id}")

	t.Setenv("BRENCH_HYPERLINKS", "0")
	a, out, _, _ := testApp(t)
	if code := a.Main([]string{srv.URL, "--allow-private", "--no-live", "-n", "30", "--trace-url", "https://jaeger.example.com/trace/{trace_id}"}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"Traces", "open: https://jaeger.example.com/trace/{trace_id}", "Server says", "db", "of server time", "The server says db is 80% of its time"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report lacks %q:\n%s", want, out)
		}
	}
}

func TestTraceHyperlinks(t *testing.T) {
	r := models.FinalResult{Exemplars: []models.Exemplar{{TraceID: "abc", Kind: models.ExemplarSlowest, LatencyMs: 5, Status: 200}}}
	r.Test.Config.TraceURL = "https://t.example/{trace_id}"
	r.Metrics.TotalRequests = 1
	t.Setenv("BRENCH_HYPERLINKS", "1")
	var b strings.Builder
	p := &printer{w: &b, s: style{on: true}, tw: textWidth}
	p.traces(r)
	if !strings.Contains(b.String(), "\x1b]8;;https://t.example/abc\x1b\\abc\x1b]8;;\x1b\\") {
		t.Fatalf("no OSC 8 link:\n%q", b.String())
	}
	// A hyperlink takes no columns when the report is re-wrapped.
	line := "  " + osc8("https://t.example/abc", "abc") + " end"
	if got := reflow(line, 10); got != line {
		t.Fatalf("reflow changed a short linked line: %q", got)
	}
}
