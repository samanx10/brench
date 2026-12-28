package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// run_benchmark takes slo, abortOnFail and abortAfterSeconds with brench
// run's rules, and its result says met or missed with one line per check.
func TestRunBenchmarkSLO(t *testing.T) {
	lim := models.DefaultLimits()
	lim.AllowPrivate = true
	c := startInProcess(t, Options{Limits: lim})
	url := target(t)

	bad := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"slo": "p99<<1s"}, "slo:"},
		{map[string]any{"abortOnFail": true}, "abortOnFail stops a run on a failed slo check"},
		{map[string]any{"abortAfterSeconds": 2}, "abortOnFail stops a run on a failed slo check"},
		{map[string]any{"slo": "p99<1s", "abortAfterSeconds": -1}, "abortAfterSeconds must be 0 or more"},
	}
	for _, tc := range bad {
		args := map[string]any{"url": url, "durationSeconds": 1, "allowPrivate": true, "save": false}
		for k, v := range tc.args {
			args[k] = v
		}
		r := c.tool("run_benchmark", args)
		if !r.IsError || !strings.Contains(r.Content[0].Text, tc.want) {
			t.Errorf("%v: isError %v %q, want an error with %q", tc.args, r.IsError, r.Content[0].Text, tc.want)
		}
	}

	// Met: a fast local target well under 1 s.
	r := c.tool("run_benchmark", map[string]any{"url": url, "durationSeconds": 1, "requestsPerSecond": 50, "allowPrivate": true, "save": false,
		"slo": "p99 < 1s, error-rate<1%"})
	var sum Summary
	if err := json.Unmarshal(r.Structured, &sum); err != nil || r.IsError {
		t.Fatalf("met: %v %s", err, r.Content[0].Text)
	}
	if sum.SLO == nil || !sum.SLO.Pass || sum.SLO.Spec != "p99<1000ms,error-rate<1%" || len(sum.SLO.Checks) != 2 || !strings.HasPrefix(sum.SLO.Checks[0], "ok: p99") {
		t.Fatalf("slo = %+v", sum.SLO)
	}
	if !strings.Contains(r.Content[0].Text, "slo met: p99<1000ms,error-rate<1%") {
		t.Errorf("text:\n%s", r.Content[0].Text)
	}

	// Missed and stopped early: every request to /fail is a 503, so
	// failed<1 breaks at once (a count that can only grow) with
	// abortAfterSeconds 0.
	r = c.tool("run_benchmark", map[string]any{"url": url + "/fail", "durationSeconds": 20, "requestsPerSecond": 50, "allowPrivate": true, "save": false,
		"slo": "failed<1", "abortAfterSeconds": 0})
	sum = Summary{}
	if err := json.Unmarshal(r.Structured, &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Aborted == nil || sum.DurationSec >= 10 || sum.SLO == nil || sum.SLO.Pass || !strings.HasPrefix(sum.SLO.Checks[0], "miss: failed") {
		t.Fatalf("aborted %+v duration %v slo %+v", sum.Aborted, sum.DurationSec, sum.SLO)
	}
	if !strings.Contains(r.Content[0].Text, "measured): stopped early by abortOnFail\n") || !strings.Contains(r.Content[0].Text, "Stopped early") || !strings.Contains(r.Content[0].Text, "slo missed: failed<1") {
		t.Errorf("text:\n%s", r.Content[0].Text)
	}
	// the tool caller set abortOnFail: the reason names that, not the flag
	if strings.Contains(sum.Aborted.Reason+r.Content[0].Text, "--abort-on-fail") || !strings.Contains(sum.Aborted.Reason, "by abortOnFail") {
		t.Errorf("reason %q names the CLI flag:\n%s", sum.Aborted.Reason, r.Content[0].Text)
	}
}
