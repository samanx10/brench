package loadtest

// Exported API for distributed runs (internal/dist). An agent runs a normal
// engine, then ships a Partial: its totals with every histogram serialised
// exactly. The controller decodes the partials and merges them into one
// FinalResult. Histograms merge bucket by bucket, so the merged percentiles
// are the percentiles of every request from every agent, never an average of
// per-agent percentiles.

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// EncodedHistogram is a sparse, lossless serialisation of a Histogram.
type EncodedHistogram struct {
	// Buckets holds [counter index, count] pairs for every non-empty counter.
	Buckets [][2]int64 `json:"b,omitempty"`
	Count   int64      `json:"n"`
	MinNs   int64      `json:"min,omitempty"`
	MaxNs   int64      `json:"max,omitempty"`
	SumNs   float64    `json:"sum,omitempty"`
	SumSq   float64    `json:"sumSq,omitempty"`
}

// Encode returns a lossless copy of h.
func (h *Histogram) Encode() EncodedHistogram {
	e := EncodedHistogram{Count: h.count, MinNs: h.minNs, MaxNs: h.maxNs, SumNs: h.sumNs, SumSq: h.sumSq}
	for s, seg := range h.segs {
		if seg == nil {
			continue
		}
		for i, c := range seg {
			if c != 0 {
				e.Buckets = append(e.Buckets, [2]int64{int64(s<<histSubBucketHalfMag + i), c})
			}
		}
	}
	return e
}

// DecodeHistogram rebuilds a Histogram, rejecting anything that could not have
// come from Encode (bad index, negative count, counts that do not add up).
func DecodeHistogram(e EncodedHistogram) (*Histogram, error) {
	h := &Histogram{}
	var sum int64
	for _, b := range e.Buckets {
		idx, c := b[0], b[1]
		if idx < 0 || idx >= int64(histSegments*histSubBucketHalf) || c < 0 {
			return nil, fmt.Errorf("histogram: bad bucket [%d,%d]", idx, c)
		}
		seg := h.segs[idx>>histSubBucketHalfMag]
		if seg == nil {
			seg = new([histSubBucketHalf]int64)
			h.segs[idx>>histSubBucketHalfMag] = seg
		}
		if sum > math.MaxInt64-c {
			return nil, fmt.Errorf("histogram: bucket counts overflow")
		}
		seg[idx&(histSubBucketHalf-1)] += c
		sum += c
	}
	if sum != e.Count || e.Count < 0 {
		return nil, fmt.Errorf("histogram: buckets hold %d values but count is %d", sum, e.Count)
	}
	if e.Count > 0 && (e.MinNs < 0 || e.MinNs > e.MaxNs) {
		return nil, fmt.Errorf("histogram: min %d ns and max %d ns are inconsistent", e.MinNs, e.MaxNs)
	}
	if e.Count > 0 {
		h.count, h.minNs, h.maxNs, h.sumNs, h.sumSq = e.Count, e.MinNs, e.MaxNs, e.SumNs, e.SumSq
	}
	return h, nil
}

// PartialStep is one scenario step's totals inside a Partial.
type PartialStep struct {
	Name        string           `json:"name"`
	OK          int64            `json:"ok"`
	Failed      int64            `json:"failed"`
	Latency     EncodedHistogram `json:"latency"`
	StatusCodes map[int]int64    `json:"statusCodes,omitempty"`
	Errors      map[string]int64 `json:"errors,omitempty"`
	Skipped     int64            `json:"skipped,omitempty"`
}

// Partial is everything one engine measured, in a form that merges exactly.
type Partial struct {
	Status          string                `json:"status"`
	Error           string                `json:"error,omitempty"`
	DurationSec     float64               `json:"durationSec"`
	WarmupSec       float64               `json:"warmupSec,omitempty"`
	OK              int64                 `json:"ok"`
	Failed          int64                 `json:"failed"`
	StatusCodes     map[int]int64         `json:"statusCodes,omitempty"`
	Errors          map[string]int64      `json:"errors,omitempty"`
	Latency         EncodedHistogram      `json:"latency"`
	Service         EncodedHistogram      `json:"service"`
	Phases          []EncodedHistogram    `json:"phases,omitempty"`
	NewConns        int64                 `json:"newConns,omitempty"`
	ReusedConns     int64                 `json:"reusedConns,omitempty"`
	LateStarts      int64                 `json:"lateStarts,omitempty"`
	Backlogged      int64                 `json:"backlogged,omitempty"`
	MaxQueueDelayNs int64                 `json:"maxQueueDelayNs,omitempty"`
	Dropped         int64                 `json:"dropped,omitempty"`
	Steps           []PartialStep         `json:"steps,omitempty"`
	Samples         []models.Sample       `json:"samples,omitempty"`
	Intervals       []models.IntervalStat `json:"intervals,omitempty"`
	// WindowLatency holds each window's latency histogram, aligned with
	// Intervals (engines with KeepWindowHistograms only); WindowOffset is the
	// common window index of Intervals[0] (see AgentWindows).
	WindowLatency []EncodedHistogram  `json:"windowLatency,omitempty"`
	WindowOffset  int                 `json:"windowOffset,omitempty"`
	Environment   *models.Environment `json:"environment,omitempty"`
	// Stream holds gRPC streaming totals (optional field: older agents
	// leave it out and a non-streaming run has none).
	Stream *PartialStream `json:"stream,omitempty"`
	// Executor, Rate and MaxInFlight are what the engine really ran when it
	// differs from the config it was sent (a bidi --stream-rate becomes a
	// constant-rate schedule once the method kind is known).
	Executor    string `json:"executor,omitempty"`
	Rate        int    `json:"rate,omitempty"`
	MaxInFlight int    `json:"maxInFlight,omitempty"`
}

// Partial returns the engine's mergeable totals. Call it after Wait.
func (e *Engine) Partial() *Partial {
	fr := e.FinalResult()
	p := &Partial{
		Status: fr.Test.Status, Error: fr.Test.Error,
		DurationSec: fr.DurationSec, WarmupSec: fr.WarmupSec,
		Dropped: fr.Metrics.DroppedIterations, Samples: fr.Samples,
		Intervals: fr.Intervals, Environment: fr.Environment,
	}
	if e.keepWinHist {
		p.WindowLatency = e.WindowHistograms(0)
	}
	if st := e.streamTotals(); st != nil {
		p.Stream = st.partial()
	}
	if c := e.Config(); c.Executor == models.ExecutorConstantRate {
		p.Executor, p.Rate, p.MaxInFlight = c.Executor, c.RequestsPerSecond, c.MaxInFlight
	}
	if e.rec == nil {
		return p
	}
	t := e.rec.totals()
	p.OK, p.Failed = t.ok, t.failed
	p.StatusCodes, p.Errors = t.status, t.errors
	p.Latency, p.Service = t.latency.Encode(), t.service.Encode()
	for i := range t.phases.h {
		p.Phases = append(p.Phases, t.phases.h[i].Encode())
	}
	p.NewConns, p.ReusedConns = t.phases.newConns, t.phases.reusedConns
	p.LateStarts, p.Backlogged = t.lateStarts, t.backlogged
	p.MaxQueueDelayNs = int64(t.maxQueueDelay)
	for i := range t.steps {
		s := &t.steps[i]
		p.Steps = append(p.Steps, PartialStep{
			Name: e.rec.stepNames[i], OK: s.ok, Failed: s.failed,
			Latency: s.latency.Encode(), StatusCodes: s.status, Errors: s.errors, Skipped: s.skipped,
		})
	}
	return p
}

// MergePartials merges the partials of one distributed run into a report.
// test carries the controller's id, total config, status and timestamps.
//
// Exact: every count, the latency and service-time histograms (so every
// percentile, min, max, mean), phases, steps and status codes. The measured
// duration is the longest agent window (agents run at the same time).
// Per-second intervals add counts and merge the agents' per-window
// histograms for the same common second, so their percentiles are exact too
// (an agent that sent no window histograms makes that second fall back to
// the worst agent's value, an upper bound). Samples keep each agent's share of a 5000 cap.
func MergePartials(test models.Test, parts []*Partial) (models.FinalResult, error) {
	if len(parts) == 0 {
		return models.FinalResult{}, errors.New("merge: no agent results")
	}
	if test.Config.Executor == "" { // same default as the engine
		test.Config.Executor = models.ExecutorClosed
		if test.Config.RequestsPerSecond > 0 {
			test.Config.Executor = models.ExecutorConstantRate
		}
	}
	if test.Config.Executor != models.ExecutorConstantRate {
		// Every agent turned the run into a fixed schedule (bidi
		// --stream-rate): the merged run is the sum of their schedules.
		rate, mif, all := 0, 0, true
		for _, p := range parts {
			all = all && p.Executor == models.ExecutorConstantRate
			rate += p.Rate
			mif += p.MaxInFlight
		}
		if all {
			test.Config.Executor, test.Config.RequestsPerSecond, test.Config.MaxInFlight = models.ExecutorConstantRate, rate, mif
		}
	}
	t := &totals{counts: counts{status: map[int]int64{}, errors: map[string]int64{}}}
	var durSec, warmSec float64
	var dropped int64
	stepIdx := map[string]int{}
	var stepNames []string
	for _, p := range parts {
		for _, add := range []struct {
			dst *Histogram
			src EncodedHistogram
		}{{&t.latency, p.Latency}, {&t.service, p.Service}} {
			h, err := DecodeHistogram(add.src)
			if err != nil {
				return models.FinalResult{}, err
			}
			add.dst.Merge(h)
		}
		for i, ph := range p.Phases {
			if i >= numPhases {
				break
			}
			h, err := DecodeHistogram(ph)
			if err != nil {
				return models.FinalResult{}, err
			}
			t.phases.h[i].Merge(h)
		}
		t.ok += p.OK
		t.failed += p.Failed
		for k, v := range p.StatusCodes {
			t.status[k] += v
		}
		for k, v := range p.Errors {
			t.errors[k] += v
		}
		t.phases.newConns += p.NewConns
		t.phases.reusedConns += p.ReusedConns
		t.lateStarts += p.LateStarts
		t.backlogged += p.Backlogged
		t.maxQueueDelay = max(t.maxQueueDelay, time.Duration(p.MaxQueueDelayNs))
		dropped += p.Dropped
		durSec = max(durSec, p.DurationSec)
		warmSec = max(warmSec, p.WarmupSec)
		for _, s := range p.Steps {
			i, ok := stepIdx[s.Name]
			if !ok {
				i = len(stepNames)
				stepIdx[s.Name] = i
				stepNames = append(stepNames, s.Name)
				t.steps = append(t.steps, stepAcc{status: map[int]int64{}, errors: map[string]int64{}})
			}
			h, err := DecodeHistogram(s.Latency)
			if err != nil {
				return models.FinalResult{}, err
			}
			acc := &t.steps[i]
			acc.latency.Merge(h)
			acc.ok += s.OK
			acc.failed += s.Failed
			acc.skipped += s.Skipped
			for k, v := range s.StatusCodes {
				acc.status[k] += v
			}
			for k, v := range s.Errors {
				acc.errors[k] += v
			}
		}
	}

	fr := models.FinalResult{
		SchemaVersion: models.SchemaVersion,
		Environment:   environment(),
		Test:          test,
		DurationSec:   roundTo(durSec, 3),
		WarmupSec:     roundTo(warmSec, 3),
		StatusCodes:   t.status,
		Errors:        t.errors,
	}
	lat := t.latency.Stats()
	total := t.total()
	m := &fr.Metrics
	*m = models.MetricsSnapshot{
		TestID: test.ID, Status: test.Status, Phase: "measure", ElapsedSeconds: fr.DurationSec,
		TotalRequests: total, SuccessfulRequests: t.ok, FailedRequests: t.failed,
		AvgLatencyMs: lat.Avg, P50LatencyMs: lat.P50, P90LatencyMs: lat.P90, P95LatencyMs: lat.P95,
		P99LatencyMs: lat.P99, P999LatencyMs: lat.P999, MinLatencyMs: lat.Min, MaxLatencyMs: lat.Max,
		DroppedIterations: dropped, StatusCodes: t.status, Errors: t.errors, Timestamp: time.Now(),
	}
	if total > 0 {
		fr.SuccessRate = roundTo(float64(t.ok)/float64(total)*100, 3)
		if durSec > 0 {
			fr.Throughput = roundTo(float64(total)/durSec, 2)
			m.RequestsPerSecond = fr.Throughput
		}
	}
	fr.Latency = lat
	fr.Histogram = t.latency.Buckets(histogramBars)
	if test.Config.Executor == models.ExecutorConstantRate {
		svc := t.service.Stats()
		fr.ServiceTime = &svc
		fr.TargetRPS = float64(test.Config.RequestsPerSecond)
		// The target is what the agents that reported were asked to run:
		// in a partial result the lost agents' shares are not in the
		// totals, so the full rate would read as falling behind.
		if sum, all := 0, true; len(parts) > 0 {
			for _, p := range parts {
				all = all && p.Rate > 0
				sum += p.Rate
			}
			if all {
				fr.TargetRPS = float64(sum)
			}
		}
	}
	fr.Omission = buildOmission(test.Config.Executor, t, dropped)
	fr.Phases = t.phases.stats()
	fr.Steps = t.stepStats(stepNames)
	fr.Intervals = mergeIntervals(parts)
	if n := len(fr.Intervals); n > 0 {
		last := fr.Intervals[n-1]
		m.Interval = &last
	}
	fr.Samples = mergePartialSamples(parts, total)
	for _, p := range parts {
		if p.Environment != nil && p.Environment.Protocol != "" {
			env := *fr.Environment
			env.Protocol = p.Environment.Protocol
			fr.Environment = &env
			break
		}
	}
	st, err := mergeStreams(parts)
	if err != nil {
		return models.FinalResult{}, err
	}
	if st != nil {
		fr.Stream = st.stats(durSec)
	}
	fr.Assertions = EvaluateAssertions(test.Config.Assertions, fr.Metrics, fr.Latency, fr.SuccessRate)
	return fr, nil
}

func mergeIntervals(parts []*Partial) []models.IntervalStat {
	agents := make([]AgentWindows, len(parts))
	for i, p := range parts {
		agents[i] = AgentWindows{Offset: p.WindowOffset, Intervals: p.Intervals, Latency: p.WindowLatency}
	}
	return MergeWindows(agents, -1)
}

// mergePartialSamples keeps each agent's samples in proportion to the
// requests it measured, so the merged sample stays uniform over all requests.
func mergePartialSamples(parts []*Partial, total int64) []models.Sample {
	var out []models.Sample
	for _, p := range parts {
		n := len(p.Samples)
		if total > 0 {
			n = min(n, int(int64(maxSamples)*(p.OK+p.Failed)/total))
		}
		if n <= 0 {
			continue
		}
		stride := float64(len(p.Samples)) / float64(n)
		for i := 0; i < n; i++ {
			out = append(out, p.Samples[int(float64(i)*stride)])
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}
