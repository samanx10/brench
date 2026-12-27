package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

var traceparentRe = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-01$`)

func TestTraceparentFormat(t *testing.T) {
	var ids traceIDs
	var buf [traceparentLen]byte
	seen := map[string]bool{}
	for range 1000 {
		ids.fresh()
		ids.write(buf[:])
		v := string(buf[:])
		m := traceparentRe.FindStringSubmatch(v)
		if m == nil {
			t.Fatalf("bad traceparent %q", v)
		}
		if m[1] == strings.Repeat("0", 32) || m[2] == strings.Repeat("0", 16) {
			t.Fatalf("all-zero id in %q", v)
		}
		if seen[m[1]] {
			t.Fatalf("trace id repeated: %s", m[1])
		}
		seen[m[1]] = true
	}
	if !traceparentRe.MatchString(tracePlaceholder) {
		t.Fatalf("placeholder %q has the wrong shape", tracePlaceholder)
	}
}

func TestTraceparentNoAllocs(t *testing.T) {
	var ids traceIDs
	var buf [traceparentLen]byte
	if n := testing.AllocsPerRun(1000, func() { ids.fresh(); ids.write(buf[:]) }); n != 0 {
		t.Fatalf("fresh+write allocates %.0f times per request", n)
	}
}

func TestExemplarHeapKeepsSlowest(t *testing.T) {
	var h exemplarHeap
	for i := range 1000 {
		h.offer(exemplarItem{latency: time.Duration((i*7919)%1000) * time.Millisecond})
	}
	if len(h) != maxExemplars {
		t.Fatalf("kept %d", len(h))
	}
	for _, it := range h {
		if it.latency < 990*time.Millisecond {
			t.Fatalf("kept %v, not among the 10 slowest", it.latency)
		}
	}
}

func TestValidateTraceURL(t *testing.T) {
	for _, tc := range []struct {
		in, err string
	}{
		{"", ""},
		{"https://tempo.example/trace/{trace_id}", ""},
		{"http://localhost:3000/explore?traceId={trace_id}&x=1", ""},
		{"https://tempo.example/trace/", "has no {trace_id}"},
		{"ftp://x/{trace_id}", "not an http(s) URL"},
		{"/trace/{trace_id}", "not an http(s) URL"},
		{"https://x/" + strings.Repeat("a", 1100) + "{trace_id}", "over 1024"},
	} {
		err := validateTraceURL(tc.in)
		if (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%q: got %v, want %q", tc.in, err, tc.err)
		}
	}
	if got := TraceLink("https://t/trace/{trace_id}?a={trace_id}", "abc"); got != "https://t/trace/abc?a=abc" {
		t.Fatalf("link %q", got)
	}
}

// traceServer records every traceparent it gets; requests whose id is in
// slowIDs-to-be (every 25th) sleep, and every 40th answers 500.
type traceServer struct {
	*httptest.Server
	mu      sync.Mutex
	ids     map[string]int // trace id -> times seen
	slow    map[string]bool
	failed  map[string]bool
	bad     int
	missing int
	n       int
}

func newTraceServer(t *testing.T) *traceServer {
	s := &traceServer{ids: map[string]int{}, slow: map[string]bool{}, failed: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tp := r.Header.Get("Traceparent")
		s.mu.Lock()
		s.n++
		n := s.n
		m := traceparentRe.FindStringSubmatch(tp)
		switch {
		case tp == "":
			s.missing++
		case m == nil || m[1] == strings.Repeat("0", 32):
			s.bad++
		default:
			s.ids[m[1]]++
		}
		slow := n%25 == 0 && m != nil
		fail := n%40 == 0 && m != nil
		if slow {
			s.slow[m[1]] = true
		}
		if fail {
			s.failed[m[1]] = true
		}
		s.mu.Unlock()
		if slow {
			time.Sleep(100 * time.Millisecond)
		}
		if fail {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(s.Close)
	return s
}

// Every request carries a fresh, valid traceparent on every send path, and
// the report's exemplars name the slowest and the failed requests.
func TestTraceExemplarsEveryPath(t *testing.T) {
	cases := []struct {
		name string
		h1   bool
		cfg  func(url string) models.TestConfig
	}{
		{"h1 static GET", true, func(u string) models.TestConfig { return models.TestConfig{URL: u} }},
		{"h1 static POST", true, func(u string) models.TestConfig {
			return models.TestConfig{URL: u, Method: "POST", Body: `{"a":1}`}
		}},
		{"nethttp static", false, func(u string) models.TestConfig { return models.TestConfig{URL: u} }},
		{"templated", true, func(u string) models.TestConfig { return models.TestConfig{URL: u + "/?r={{.RandInt}}"} }},
		{"scenario cookies", true, func(u string) models.TestConfig {
			return models.TestConfig{URL: u, Scenario: &models.Scenario{Cookies: true, Steps: []models.Step{{Name: "a", URL: u + "/a"}, {Name: "b", URL: u + "/b"}}}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := useH1
			useH1 = tc.h1
			defer func() { useH1 = old }()
			srv := newTraceServer(t)
			cfg := tc.cfg(srv.URL)
			cfg.DurationSeconds, cfg.Workers, cfg.TimeoutSeconds, cfg.Trace = 1, 4, 5, true
			fr := runEngine(t, cfg)
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if srv.missing != 0 || srv.bad != 0 {
				t.Fatalf("%d requests without traceparent, %d with a bad one", srv.missing, srv.bad)
			}
			for id, n := range srv.ids {
				if n != 1 {
					t.Fatalf("trace id %s sent %d times", id, n)
				}
			}
			if len(srv.slow) < 5 {
				t.Fatalf("too few slow requests (%d) to test", len(srv.slow))
			}
			var slow, slowHit, failed int
			for _, ex := range fr.Exemplars {
				if srv.ids[ex.TraceID] != 1 {
					t.Fatalf("exemplar %s was never sent", ex.TraceID)
				}
				if len(ex.SpanID) != 16 {
					t.Fatalf("span id %q", ex.SpanID)
				}
				switch ex.Kind {
				case models.ExemplarSlowest:
					slow++
					if srv.slow[ex.TraceID] {
						slowHit++
					}
				case models.ExemplarFailed:
					failed++
					if !srv.failed[ex.TraceID] || ex.Status != 500 {
						t.Errorf("failed exemplar %+v was not a 500", ex)
					}
				}
			}
			// A busy machine can make an ordinary request slow too, but
			// most of the slowest must be the ones the server held 100 ms.
			if slowHit < maxExemplars*6/10 {
				t.Fatalf("only %d of the %d slowest exemplars were requests the server held", slowHit, slow)
			}
			if slow != maxExemplars || failed == 0 {
				t.Fatalf("got %d slowest and %d failed exemplars: %+v", slow, failed, fr.Exemplars)
			}
			for i := 1; i < slow; i++ {
				if fr.Exemplars[i].LatencyMs > fr.Exemplars[i-1].LatencyMs {
					t.Fatalf("exemplars not slowest first")
				}
			}
			if cfg.Scenario != nil && fr.Exemplars[0].Step == "" {
				t.Fatalf("scenario exemplar without a step: %+v", fr.Exemplars[0])
			}
		})
	}
}

func TestNoTraceByDefault(t *testing.T) {
	srv := newTraceServer(t)
	fr := runEngine(t, models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5})
	if srv.missing == 0 || len(srv.ids) != 0 || fr.Exemplars != nil {
		t.Fatalf("a run without trace sent %d ids and kept %d exemplars", len(srv.ids), len(fr.Exemplars))
	}
}

func TestMergeExemplars(t *testing.T) {
	a := []models.Exemplar{{TraceID: "a1", Kind: "slowest", LatencyMs: 50}, {TraceID: "a2", Kind: "failed", LatencyMs: 1, Status: 500}}
	b := []models.Exemplar{{TraceID: "b1", Kind: "slowest", LatencyMs: 70, Status: 503}}
	got := MergeExemplars(a, b)
	if len(got) != 3 || got[0].TraceID != "b1" || got[1].TraceID != "a1" || got[2].TraceID != "a2" || got[2].Kind != "failed" {
		t.Fatalf("merge %+v", got)
	}
	if MergeExemplars(nil, nil) != nil {
		t.Fatal("nothing to merge should give nil")
	}
	var many []models.Exemplar
	for i := range 30 {
		many = append(many, models.Exemplar{TraceID: string(rune('A' + i)), Kind: "slowest", LatencyMs: float64(i), Status: 200})
	}
	if got := MergeExemplars(many); len(got) != maxExemplars || got[0].LatencyMs != 29 {
		t.Fatalf("cap: %d, first %v", len(got), got[0].LatencyMs)
	}
}

// Partial carries exemplars to a controller, which merges them.
func TestTracePartialRoundTrip(t *testing.T) {
	srv := newTraceServer(t)
	e := NewEngine("p", models.TestConfig{URL: srv.URL, DurationSeconds: 1, Workers: 2, TimeoutSeconds: 5, Trace: true}, testLimits())
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.Wait()
	p := e.Partial()
	if len(p.Exemplars) == 0 {
		t.Fatal("partial without exemplars")
	}
	fr, err := MergePartials(models.Test{ID: "m", Config: e.Config()}, []*Partial{p, p})
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Exemplars) == 0 || fr.Exemplars[0].TraceID != e.FinalResult().Exemplars[0].TraceID {
		t.Fatalf("merged exemplars %+v", fr.Exemplars)
	}
}

// BenchmarkTraceOverhead runs the whole engine on loopback with and without
// --trace; compare req/s and p50 (docs/guide/tracing.md quotes it).
func BenchmarkTraceOverhead(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	for _, trace := range []bool{false, true} {
		name := "off"
		if trace {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			var reqs int64
			var secs, p50 float64
			for b.Loop() {
				e := NewEngine("bench", models.TestConfig{URL: srv.URL, DurationSeconds: 2, Workers: 8, TimeoutSeconds: 5, Trace: trace}, testLimits())
				if err := e.Start(context.Background()); err != nil {
					b.Fatal(err)
				}
				e.Wait()
				fr := e.FinalResult()
				reqs += fr.Metrics.TotalRequests
				secs += fr.DurationSec
				p50 = fr.Latency.P50
			}
			b.ReportMetric(float64(reqs)/secs, "req/s")
			b.ReportMetric(p50*1000, "p50-µs")
		})
	}
}

// BenchmarkStaticRequestTrace is the per-request cost of preparing a
// traced request on the net/http path (one string for the header value).
func BenchmarkStaticRequestTrace(b *testing.B) {
	for _, trace := range []bool{false, true} {
		p, err := newPlan(models.TestConfig{URL: "http://127.0.0.1:18800/items", Trace: trace})
		if err != nil {
			b.Fatal(err)
		}
		e := &Engine{plan: p, config: models.TestConfig{Trace: trace}}
		s := &sender{e: e, ctx: context.Background(), trace: trace}
		st := &p.steps[0]
		b.Run(map[bool]string{false: "off", true: "on"}[trace], func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if s.trace {
					s.tp.fresh()
					s.tp.write(s.tpBuf[:])
				}
				if _, err := s.newRequest(0, st); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
