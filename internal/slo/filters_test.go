package slo

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestParseFilters(t *testing.T) {
	cases := []struct{ in, want string }{
		{"p99{step=login}<200ms", "p99{step=login}<200ms"},
		{"p99 { step = login } < 0.2s", "p99{step=login}<200ms"},
		{"errors{status=5xx}<0.1%", "error-rate{status=5xx}<0.1%"},
		{"error-rate{status=5XX}<1", "error-rate{status=5xx}<1%"},
		{"requests{status=429}<10", "requests{status=429}<10"},
		{`errors{step="GET /items",status=4xx}<1%`, `error-rate{step="GET /items",status=4xx}<1%`},
		{`p95{step='a,b{c}'}<1s, p99<200`, `p95{step="a,b{c}"}<1000ms,p99<200ms`},
		{`p95{status=503,step=x}<1s`, ""}, // latency by status is refused (below)
		{"failed{code=503}<=0,rps{name=home}>10", "failed{status=503}<=0,rps{step=home}>10"},
		{"p99<200ms,error-rate<1%", "p99<200ms,error-rate<1%"}, // old syntax unchanged
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if c.want == "" {
			if err == nil {
				t.Errorf("Parse(%q) = %v, want an error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if s := Spec(got); s != c.want {
			t.Errorf("Parse(%q) = %q, want %q", c.in, s, c.want)
		}
		// The canonical form reads back to itself.
		again, err := Parse(Spec(got))
		if err != nil || Spec(again) != Spec(got) {
			t.Errorf("Parse(Spec(%q)) = %q, %v", c.in, Spec(again), err)
		}
	}
}

func TestParseFilterErrors(t *testing.T) {
	cases := map[string]string{
		"p99{status=5xx}<200ms": "no latency per status",
		"dropped{step=a}<1":     "cannot be narrowed to a step",
		"checks{status=500}>99": "cannot be narrowed to a status",
		"p99{host=a}<1":         `unknown filter "host"`,
		"p99{step}<1":           "want KEY=VALUE",
		"p99{step=a,step=b}<1":  "step is given twice",
		"errors{status=600}<1":  "want a code such as 503",
		"errors{status=6xx}<1":  "want a code such as 503",
		"p99{step=a<1":          "not closed",
		"p99}<1":                "without its {",
		`p99{step="a}<1`:        "quote is not closed",
		"p99<1{step=a}":         "filters go right after the metric",
	}
	for in, want := range cases {
		_, err := Parse(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) error = %v, want it to mention %q", in, err, want)
		}
	}
}

func stepResult() models.FinalResult {
	return models.FinalResult{
		DurationSec: 10,
		Metrics:     models.MetricsSnapshot{TotalRequests: 2000, SuccessfulRequests: 1990, FailedRequests: 10},
		Latency:     models.LatencyStats{P50: 10, P99: 150},
		StatusCodes: map[int]int64{200: 1985, 404: 5, 503: 8, 500: 2},
		Steps: []models.StepStats{
			{Name: "login", Requests: 500, Failed: 9, Latency: models.LatencyStats{P50: 40, P99: 320}, StatusCodes: map[int]int64{200: 491, 503: 8, 500: 1}},
			{Name: "GET /items", Requests: 1500, Failed: 1, Latency: models.LatencyStats{P50: 5, P99: 60}, StatusCodes: map[int]int64{200: 1494, 404: 5, 500: 1}},
			{Name: "idle", Requests: 0},
		},
	}
}

func TestEvaluateFilters(t *testing.T) {
	cases := []struct {
		spec     string
		actual   float64
		measured bool
		pass     bool
		desc     string
	}{
		{"p99{step=login}<200ms", 320, true, false, "p99{step=login} 320ms (want < 200ms)"},
		{"p99{step=LOGIN}<400ms", 320, true, true, "p99{step=LOGIN} 320ms (want < 400ms)"},
		{`p99{step="GET /items"}<100ms`, 60, true, true, `p99{step="GET /items"} 60ms (want < 100ms)`},
		{"error-rate{status=5xx}<0.1%", 0.5, true, false, "error-rate{status=5xx} 0.50% (want < 0.1%)"},
		{"requests{status=404}<=5", 5, true, true, "requests{status=404} 5 (want <= 5)"},
		{"failed{step=login,status=503}<1", 8, true, false, "failed{step=login,status=503} 8 (want < 1)"},
		{"error-rate{step=login}<1%", float64(9) / 500 * 100, true, false, "error-rate{step=login} 1.80% (want < 1%)"},
		{"rps{step=login}>40", 50, true, true, "rps{step=login} 50 req/s (want > 40 req/s)"},
		{"p99{step=logout}<1s", 0, false, false, `p99{step=logout} < 1000ms: not measured (no step named "logout" (steps: login, GET /items, idle))`},
		{"p99{step=idle}<1s", 0, false, false, `p99{step=idle} < 1000ms: not measured (step "idle" sent no request)`},
	}
	for _, c := range cases {
		checks, err := Parse(c.spec)
		if err != nil {
			t.Fatalf("%s: %v", c.spec, err)
		}
		r := Evaluate(checks, stepResult())
		got := r.Checks[0]
		if got.Actual != c.actual || got.Measured != c.measured || got.Pass != c.pass {
			t.Errorf("%s: actual %v measured %v pass %v, want %v %v %v", c.spec, got.Actual, got.Measured, got.Pass, c.actual, c.measured, c.pass)
		}
		if d := Describe(got); d != c.desc {
			t.Errorf("%s: describe %q, want %q", c.spec, d, c.desc)
		}
	}
	// No scenario: step= is not measured, with a reason.
	checks, _ := Parse("p99{step=a}<1s")
	r := Evaluate(checks, result())
	if r.Pass || r.Checks[0].Measured || !strings.Contains(r.Checks[0].Reason, "needs a scenario") {
		t.Errorf("no scenario: %+v", r.Checks[0])
	}
}

func TestBroken(t *testing.T) {
	fr := func(n int64, p99 float64, failed int64) models.FinalResult {
		return models.FinalResult{
			DurationSec: 5,
			Metrics:     models.MetricsSnapshot{TotalRequests: n, FailedRequests: failed, SuccessfulRequests: n - failed},
			Latency:     models.LatencyStats{P50: p99 / 2, P99: p99, Max: p99 * 2},
			Throughput:  float64(n) / 5,
		}
	}
	cases := []struct {
		spec   string
		res    models.FinalResult
		broken string // the check judged broken, "" none
	}{
		{"p99<200ms", fr(999, 500, 0), ""},              // too few for p99
		{"p99<200ms", fr(1000, 500, 0), "p99"},          // enough
		{"p99<200ms", fr(5000, 150, 0), ""},             // passing
		{"p50<10ms", fr(100, 50, 0), "p50"},             // p50 needs 100
		{"p999<1s", fr(9999, 5000, 0), ""},              // p99.9 needs 10,000
		{"error-rate<1%", fr(99, 1, 50), ""},            // rates need 100
		{"error-rate<1%", fr(100, 1, 50), "error-rate"}, //
		{"failed<10", fr(20, 1, 10), "failed"},          // a count that only grows: at once
		{"requests>100000", fr(20, 1, 0), ""},           // can still be reached
		{"max<100ms", fr(5, 80, 0), "max"},              // max only grows
		{"rps>10000", fr(5000, 1, 0), ""},               // rps: at the end only
		{"p99<1s,error-rate<1%", fr(200, 10, 100), "error-rate"},
	}
	for _, c := range cases {
		checks, err := Parse(c.spec)
		if err != nil {
			t.Fatal(err)
		}
		got, _, ok := Broken(checks, c.res)
		if (c.broken != "") != ok || ok && got.Metric != c.broken {
			t.Errorf("%s: broken %v %q, want %q", c.spec, ok, got.Metric, c.broken)
		}
	}
	// A step scope counts the step's own requests.
	checks, _ := Parse("p99{step=login}<200ms")
	if _, n, ok := Broken(checks, stepResult()); ok {
		t.Errorf("login has 500 requests, p99 needs 1000: broken at n=%d", n)
	}
	checks, _ = Parse("p50{step=login}<20ms")
	if _, n, ok := Broken(checks, stepResult()); !ok || n != 500 {
		t.Errorf("p50 of login: ok %v n %d", ok, n)
	}
}
