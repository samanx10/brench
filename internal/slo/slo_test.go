package slo

import (
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"p99<200ms", "p99<200ms"},
		{"p99 < 0.2s, error-rate<=1%", "p99<200ms,error-rate<=1%"},
		{"rps>1000;median<5", "rps>1000rps,p50<5ms"},
		{"p99.9 <= 500us", "p999<=0.5ms"},
		{"throughput >= 20/s", "rps>=20rps"},
		{"errors<0.5", "error-rate<0.5%"},
		{"success-rate>=99.9%", "success-rate>=99.9%"},
		{"requests>=100,failed<1,dropped<=0", "requests>=100,failed<1,dropped<=0"},
		{"max=<1m", "max<=60000ms"},
		{"  ", ""},
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.in, err)
			continue
		}
		if s := Spec(got); s != c.want {
			t.Errorf("Parse(%q) = %q, want %q", c.in, s, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"p9<200ms":       `did you mean "p90"`,
		"p99":            "want METRIC<VALUE",
		"p99<":           "missing value",
		"p99<fast":       "not a number",
		"p99<200kg":      "latency takes",
		"error-rate<2ms": "percentages",
		"error-rate<150": "between 0 and 100",
		"p99==200":       "operator",
		"p99<<200":       "operator",
		"p99<-1":         "negative",
		"requests>10ms":  "plain number",
		"<200":           "want METRIC<VALUE",
	}
	for in, want := range cases {
		_, err := Parse(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) error = %v, want it to mention %q", in, err, want)
		}
	}
}

func result() models.FinalResult {
	return models.FinalResult{
		Metrics:    models.MetricsSnapshot{TotalRequests: 1000, SuccessfulRequests: 990, FailedRequests: 10, DroppedIterations: 2},
		Latency:    models.LatencyStats{Min: 1, Avg: 20, P50: 15, P90: 40, P95: 60, P99: 180, P999: 300, Max: 400},
		Throughput: 1500,
	}
}

func TestEvaluate(t *testing.T) {
	checks, err := Parse("p99<200ms,error-rate<1%,rps>1000,p50<=15,max<300ms,dropped<=2")
	if err != nil {
		t.Fatal(err)
	}
	r := Evaluate(checks, result())
	if r.Pass {
		t.Fatal("max 400ms < 300ms should fail the SLO")
	}
	want := []bool{true, false, true, true, false, true} // error-rate is exactly 1%: < fails
	for i, c := range r.Checks {
		if c.Pass != want[i] || !c.Measured {
			t.Errorf("check %d %s: pass=%v measured=%v actual=%v, want pass=%v", i, c.Metric, c.Pass, c.Measured, c.Actual, want[i])
		}
	}
	if r.Checks[1].Actual != 1 || r.Checks[1].Unit != "%" {
		t.Errorf("error-rate actual = %v%s, want 1%%", r.Checks[1].Actual, r.Checks[1].Unit)
	}
	if r.Spec != "p99<200ms,error-rate<1%,rps>1000rps,p50<=15ms,max<300ms,dropped<=2" {
		t.Errorf("spec = %q", r.Spec)
	}
	if Evaluate(nil, result()) != nil {
		t.Error("no checks must give no result")
	}
}

func TestEvaluateNoRequestsFails(t *testing.T) {
	checks, _ := Parse("p99<200ms,error-rate<1%,requests<=0")
	r := Evaluate(checks, models.FinalResult{})
	if r.Pass {
		t.Fatal("a run with no requests must not pass a latency SLO")
	}
	if r.Checks[0].Measured || r.Checks[1].Measured || !r.Checks[2].Measured || !r.Checks[2].Pass {
		t.Fatalf("measured flags wrong: %+v", r.Checks)
	}
	if !strings.Contains(Describe(r.Checks[0]), "not measured") {
		t.Errorf("describe = %q", Describe(r.Checks[0]))
	}
}

func TestDescribe(t *testing.T) {
	checks, _ := Parse("p99<200ms")
	r := Evaluate(checks, result())
	if got := Describe(r.Checks[0]); got != "p99 180ms (want < 200ms)" {
		t.Errorf("describe = %q", got)
	}
}

// "failed<1" passed a run that measured no requests (0 failed of 0), so a
// dead target met its SLO; only a requests count may judge an empty run.
func TestEmptyRunFailsCountChecks(t *testing.T) {
	checks, err := Parse("failed<1,dropped<=0,requests<5")
	if err != nil {
		t.Fatal(err)
	}
	res := Evaluate(checks, models.FinalResult{})
	if res.Pass {
		t.Fatalf("empty run passed: %+v", res)
	}
	for _, c := range res.Checks {
		want := c.Metric == "requests"
		if c.Pass != want || c.Measured != want {
			t.Errorf("%s: pass %v measured %v, want %v", c.Metric, c.Pass, c.Measured, want)
		}
	}
}
