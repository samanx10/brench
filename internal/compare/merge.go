package compare

import (
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// histogramBars matches the single-run report histogram.
const histogramBars = 80

// sideAcc accumulates one side's finished rounds.
type sideAcc struct {
	label, target string
	warmedUp      bool
	rounds        []models.RoundResult
	latency       loadtest.Histogram
	service       loadtest.Histogram
	hasService    bool
	total, ok     int64
	failed        int64
	dropped       int64
	measuredSec   float64
	warmupSec     float64
	targetRPS     float64
	status        map[int]int64
	errors        map[string]int64
	first, last   *time.Time
	test          models.TestConfig
}

func newSideAcc(label, target string) *sideAcc {
	return &sideAcc{label: label, target: target, status: map[int]int64{}, errors: map[string]int64{}}
}

// add records one completed round. lat and svc are the round's exact histograms.
func (s *sideAcc) add(round int, started time.Time, fr models.FinalResult, lat, svc *loadtest.Histogram) {
	s.rounds = append(s.rounds, models.RoundResult{
		Index:      round,
		StartedAt:  started,
		Throughput: fr.Throughput,
		ErrorRate:  errorRate(fr.SuccessRate, fr.Metrics.TotalRequests),
		Latency:    fr.Latency,
	})
	if lat != nil {
		s.latency.Merge(lat)
	}
	if svc != nil && fr.ServiceTime != nil {
		s.service.Merge(svc)
		s.hasService = true
	}
	s.total += fr.Metrics.TotalRequests
	s.ok += fr.Metrics.SuccessfulRequests
	s.failed += fr.Metrics.FailedRequests
	s.dropped += fr.Metrics.DroppedIterations
	s.measuredSec += fr.DurationSec
	s.warmupSec += fr.WarmupSec
	s.targetRPS = fr.TargetRPS
	for k, v := range fr.StatusCodes {
		s.status[k] += v
	}
	for k, v := range fr.Errors {
		s.errors[k] += v
	}
	if s.first == nil {
		s.first = fr.Test.StartedAt
		s.test = fr.Test.Config
	}
	s.last = fr.Test.EndedAt
}

// errorRate turns a success rate (percent) into a failure rate (percent).
// A round with no requests has no failure rate; it counts as 100% failed
// because nothing got through.
func errorRate(successRate float64, total int64) float64 {
	if total == 0 {
		return 100
	}
	return round3(100 - successRate)
}

// side builds the VsSide: every round merged into one FinalResult. Latency,
// service time and the histogram come from the merged HDR histograms; counts
// add up; throughput is total requests over total measured time. Sections
// that cannot be merged exactly (samples, per-second intervals, phases, the
// omission verdict) are left out rather than approximated.
func (s *sideAcc) side(id string, cfg models.VsConfig, status string, env *models.Environment) models.VsSide {
	v := models.VsSide{Label: s.label, Target: s.target, Rounds: append([]models.RoundResult{}, s.rounds...)}
	tc := s.test
	if tc.URL == "" {
		tc = sideConfig(cfg, s.target, s.label, true)
	}
	tc.DurationSeconds = cfg.Rounds * cfg.RoundSeconds
	tc.WarmupSeconds = cfg.Base.WarmupSeconds
	fr := models.FinalResult{
		SchemaVersion: models.SchemaVersion,
		Test: models.Test{
			ID: id, Config: tc, Status: status, CreatedAt: deref(s.first),
			StartedAt: s.first, EndedAt: s.last,
		},
		DurationSec: round3(s.measuredSec),
		WarmupSec:   round3(s.warmupSec),
		TargetRPS:   s.targetRPS,
		StatusCodes: copyMap(s.status),
		Errors:      copyMap(s.errors),
		Environment: env,
	}
	fr.Latency = s.latency.Stats()
	fr.Histogram = s.latency.Buckets(histogramBars)
	if s.hasService {
		st := s.service.Stats()
		fr.ServiceTime = &st
	}
	if s.total > 0 {
		fr.SuccessRate = round3(float64(s.ok) / float64(s.total) * 100)
	}
	if s.measuredSec > 0 {
		fr.Throughput = round2(float64(s.total) / s.measuredSec)
	}
	fr.Metrics = models.MetricsSnapshot{
		TestID: id, Status: status, Phase: "measure",
		ElapsedSeconds:     fr.DurationSec,
		TotalRequests:      s.total,
		SuccessfulRequests: s.ok,
		FailedRequests:     s.failed,
		RequestsPerSecond:  fr.Throughput,
		AvgLatencyMs:       fr.Latency.Avg,
		P50LatencyMs:       fr.Latency.P50,
		P90LatencyMs:       fr.Latency.P90,
		P95LatencyMs:       fr.Latency.P95,
		P99LatencyMs:       fr.Latency.P99,
		P999LatencyMs:      fr.Latency.P999,
		MinLatencyMs:       fr.Latency.Min,
		MaxLatencyMs:       fr.Latency.Max,
		DroppedIterations:  s.dropped,
		StatusCodes:        fr.StatusCodes,
		Errors:             fr.Errors,
		Timestamp:          deref(s.last),
	}
	v.Result = fr
	return v
}

func copyMap[K comparable](m map[K]int64) map[K]int64 {
	out := make(map[K]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func deref(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
