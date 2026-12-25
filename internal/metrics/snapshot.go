// Package metrics publishes a brench run to the monitoring tools people
// already use: a Prometheus /metrics endpoint (pull), OTLP/HTTP JSON and
// InfluxDB line protocol (push), and a node_exporter textfile from a saved
// result.
//
// Everything is read from what the engine already keeps (the recorder
// shards' counters and HDR histograms, the published 1 s windows and a few
// atomics) about once per scrape or push, never per request. The encoders
// are written here by hand; there is no Prometheus or OpenTelemetry
// dependency.
//
// Naming: every family is brench_* and protocol-neutral, with a protocol
// label (http, ws, grpc). A "request" is the unit the run measures: an HTTP
// request, a WebSocket message round trip or a gRPC call (a round trip for
// bidi streams), the same words internal/protowords uses.
package metrics

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Snapshot is one protocol-neutral picture of a run, built from a single
// engine (FromEngine), a distributed controller (FromDist) or a saved result
// (FromResult).
type Snapshot struct {
	Time     time.Time
	Phase    string // warmup, measure, done (distributed also connecting, starting)
	Done     bool
	Elapsed  float64 // measured seconds so far
	Executor string

	OK, Failed  int64
	StatusCodes map[int]int64
	Errors      map[string]int64

	InFlight      int64
	ActiveWorkers int64
	HasWorkers    bool

	ConstantRate bool
	TargetRPS    float64
	Scheduled    int64
	HasScheduled bool
	Backlog      int64
	Dropped      int64

	// Latency and Service are the HDR histograms (nil from a saved result,
	// which keeps only the percentiles: then LatencyStats/ServiceStats).
	Latency, Service           *loadtest.Histogram
	LatencyStats, ServiceStats *models.LatencyStats

	Window *models.IntervalStat
	Stream *models.StreamStats
	Steps  []StepSnapshot
	Agents []AgentSnapshot

	// Checks are the response-check counters (nil without checks); Data
	// the test-data sources (rows used, ran out; never values).
	Checks []models.CheckStat
	Data   []models.DataReport
}

// StepSnapshot is one scenario step.
type StepSnapshot struct {
	Name                string
	OK, Failed, Skipped int64
	Latency             *loadtest.Histogram
	Stats               *models.LatencyStats
}

// AgentSnapshot is one distributed agent, by its label (never its host name).
type AgentSnapshot struct {
	Label    string
	Up       bool
	Requests int64
	Failed   int64
	InFlight int64
}

// FromEngine converts an engine's MetricsView.
func FromEngine(v loadtest.MetricsView, executor string) Snapshot {
	s := Snapshot{
		Time: time.Now(), Phase: v.Phase, Done: v.Done, Elapsed: v.Elapsed.Seconds(), Executor: executor,
		OK: v.OK, Failed: v.Failed, StatusCodes: v.StatusCodes, Errors: v.Errors,
		InFlight: v.InFlight, ActiveWorkers: v.ActiveWorkers, HasWorkers: true,
		ConstantRate: v.ConstantRate, TargetRPS: v.TargetRPS, Scheduled: v.Scheduled, HasScheduled: v.ConstantRate,
		Backlog: v.Backlog, Dropped: v.Dropped,
		Window: v.LastWindow, Stream: v.Stream,
		Checks: v.Checks, Data: v.Data,
	}
	lat, svc := v.Latency, v.Service
	s.Latency, s.Service = &lat, &svc
	for i := range v.Steps {
		st := v.Steps[i]
		h := st.Latency
		s.Steps = append(s.Steps, StepSnapshot{Name: st.Name, OK: st.OK, Failed: st.Failed, Skipped: st.Skipped, Latency: &h})
	}
	return s
}

// FromDist converts the controller's merged live view.
func FromDist(l dist.Live, executor string) Snapshot {
	s := Snapshot{
		Time: time.Now(), Phase: l.Phase, Done: l.Phase == "done", Executor: executor,
		OK: l.Requests - l.Failed, Failed: l.Failed, StatusCodes: l.StatusCodes, Errors: l.Errors,
		InFlight: l.InFlight, Backlog: l.Backlog, Stream: l.Stream,
		ConstantRate: executor == models.ExecutorConstantRate, TargetRPS: l.TargetRPS,
		Latency: l.LatencyHist, Service: l.ServiceHist,
		Checks: l.Checks, Data: l.Data,
	}
	if n := len(l.Intervals); n > 0 {
		w := l.Intervals[n-1]
		s.Window = &w
		s.Elapsed = w.T
	}
	for _, a := range l.Agents {
		s.Agents = append(s.Agents, AgentSnapshot{Label: a.Label, Up: a.Status != dist.AgentFailed, Requests: a.Requests, Failed: a.Failed, InFlight: a.InFlight})
	}
	return s
}

// FinalDist is the last snapshot of a distributed run: the merged result
// and its exact histograms, with the agents from the last live view.
func FinalDist(res *dist.Result, last Snapshot) Snapshot {
	s := FromResult(res.Final)
	if res.Latency != nil {
		s.Latency, s.Service = res.Latency, res.Service
		s.LatencyStats, s.ServiceStats = nil, nil
	}
	for _, a := range res.Agents {
		s.Agents = append(s.Agents, AgentSnapshot{Label: a.Label, Up: a.Error == "", Requests: a.Requests})
	}
	if len(s.Agents) == 0 {
		s.Agents = last.Agents
	}
	return s
}

// FromResult converts a saved (or just finished) result. It has no HDR
// histogram, so latency is published as quantile gauges only.
func FromResult(fr models.FinalResult) Snapshot {
	m := fr.Metrics
	s := Snapshot{
		Time: time.Now(), Phase: "done", Done: true, Elapsed: fr.DurationSec, Executor: fr.Test.Config.Executor,
		OK: m.SuccessfulRequests, Failed: m.FailedRequests, StatusCodes: fr.StatusCodes, Errors: fr.Errors,
		ConstantRate: fr.Test.Config.Executor == models.ExecutorConstantRate, TargetRPS: fr.TargetRPS,
		Dropped: m.DroppedIterations, Stream: fr.Stream,
		Checks: fr.Checks, Data: fr.Data,
	}
	if fr.Test.EndedAt != nil {
		s.Time = *fr.Test.EndedAt
	}
	lat := fr.Latency
	s.LatencyStats = &lat
	if fr.ServiceTime != nil {
		svc := *fr.ServiceTime
		s.ServiceStats = &svc
	} else {
		s.ServiceStats = &lat // closed loop: service time is the latency
	}
	if n := len(fr.Intervals); n > 0 {
		w := fr.Intervals[n-1]
		s.Window = &w
	}
	for _, st := range fr.Steps {
		l := st.Latency
		s.Steps = append(s.Steps, StepSnapshot{Name: st.Name, OK: st.Requests - st.Failed, Failed: st.Failed, Skipped: st.Skipped, Stats: &l})
	}
	return s
}

// quantiles published as gauges (and OTLP summary points).
var quantiles = []float64{0.5, 0.9, 0.99, 0.999}

// quantileValues returns the quantiles in seconds from h, or from st (ms)
// when h is nil; nil when neither has data.
func quantileValues(h *loadtest.Histogram, st *models.LatencyStats) []float64 {
	if h != nil {
		if h.Count() == 0 {
			return nil
		}
		out := make([]float64, len(quantiles))
		for i, q := range quantiles {
			out[i] = h.Quantile(q).Seconds()
		}
		return out
	}
	if st == nil || (st.Count == 0 && st.Max == 0) {
		return nil
	}
	return []float64{st.P50 / 1e3, st.P90 / 1e3, st.P99 / 1e3, st.P999 / 1e3}
}

// statusClass maps an HTTP status code to 1xx..5xx, or "other".
func statusClass(code int) string {
	if code >= 100 && code < 600 {
		return strconv.Itoa(code/100) + "xx"
	}
	return "other"
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// fmtFloat formats a sample value the way the Prometheus text format and
// line protocol accept.
func fmtFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
