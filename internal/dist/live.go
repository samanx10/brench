package dist

import (
	"time"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Live is the controller's merged picture of a running distributed run, for
// the terminal dashboard. Counters are sums over agents. Latency, Service and
// Histogram come from the agents' histograms added bucket by bucket, so they
// are exact over every request recorded so far. Per-second Intervals add up
// counts; their percentiles are the worst agent's value (an upper bound),
// like the final report.
type Live struct {
	// StartAt is the common start time in the controller's clock; zero until
	// every agent has been handshaken and the start is scheduled.
	StartAt time.Time
	Phase   string // "connecting", "starting", "warmup", "measure", "done"

	Requests, Failed, InFlight, Backlog int64
	RPS, TargetRPS                      float64
	Errors                              map[string]int64
	StatusCodes                         map[int]int64

	Latency, Service models.LatencyStats
	Histogram        []models.HistogramBucket
	Intervals        []models.IntervalStat

	Agents []AgentLive
}

// AgentLive is one agent's row on the dashboard. Name may be a host name: it
// is for the terminal only.
type AgentLive struct {
	Label, Name string
	// Status is connecting, ready, warmup, measure, done or failed.
	Status   string
	Error    string
	OffsetMs float64 // clock offset, agent minus controller
	RTTMs    float64
	RPS      float64
	Target   float64 // this agent's share of the rate (constant-rate)
	Requests int64
	Failed   int64
	InFlight int64
	Backlog  int64
	P99Ms    float64 // this agent's corrected p99 so far
}

// Agent dashboard states that do not come from the engine's phase.
const (
	AgentConnecting = "connecting"
	AgentReady      = "ready"
	AgentDone       = "done"
	AgentFailed     = "failed"
)

// liveState is what the controller keeps per agent for Live. Guarded by the
// controller's mutex.
type liveState struct {
	status    string
	err       string
	offsetMs  float64
	rttMs     float64
	prog      Progress
	lat, svc  *loadtest.Histogram
	intervals []models.IntervalStat
}

// apply folds one progress message into the agent's live state. A bad
// histogram is dropped (the dashboard is a view; the report comes from the
// final result).
func (s *liveState) apply(p *Progress) {
	s.prog = *p
	s.prog.Latency, s.prog.Service, s.prog.Intervals = nil, nil, nil
	if p.Phase != "" && s.status != AgentFailed && s.status != AgentDone {
		s.status = p.Phase
	}
	add := func(dst **loadtest.Histogram, e *loadtest.EncodedHistogram) {
		if p.Reset {
			*dst = nil
		}
		if e == nil {
			return
		}
		h, err := loadtest.DecodeHistogram(*e)
		if err != nil {
			return
		}
		if *dst == nil {
			*dst = h
			return
		}
		(*dst).Merge(h)
	}
	add(&s.lat, p.Latency)
	add(&s.svc, p.Service)
	s.intervals = append(s.intervals, p.Intervals...)
}

// mergeLive sums the agents' live states into one Live.
func mergeLive(states []*liveState, labels, names []string) Live {
	l := Live{Errors: map[string]int64{}, StatusCodes: map[int]int64{}}
	var lat, svc loadtest.Histogram
	// Windows: only those every still-running agent has published, so the
	// newest second is never a partial sum.
	nWin := -1
	for _, s := range states {
		if s.status == AgentFailed || len(s.intervals) == 0 && s.status != AgentDone && s.prog.Phase != "measure" {
			continue
		}
		if nWin < 0 || len(s.intervals) < nWin {
			nWin = len(s.intervals)
		}
	}
	for i, s := range states {
		p := s.prog
		l.Requests += p.Requests
		l.Failed += p.Failed
		l.InFlight += p.InFlight
		l.Backlog += p.Backlog
		l.RPS += p.RPS
		l.TargetRPS += p.TargetRPS
		for k, n := range p.Errors {
			l.Errors[k] += n
		}
		for k, n := range p.StatusCodes {
			l.StatusCodes[k] += n
		}
		var p99 float64
		if s.lat != nil {
			lat.Merge(s.lat)
			p99 = s.lat.Stats().P99
		}
		if s.svc != nil {
			svc.Merge(s.svc)
		}
		for j, iv := range s.intervals {
			if j >= nWin {
				break
			}
			if j >= len(l.Intervals) {
				l.Intervals = append(l.Intervals, models.IntervalStat{T: iv.T})
			}
			o := &l.Intervals[j]
			o.Requests += iv.Requests
			o.RPS += iv.RPS
			o.OK += iv.OK
			o.Failed += iv.Failed
			o.InFlight += iv.InFlight
			o.Dropped += iv.Dropped
			o.P50Ms = max(o.P50Ms, iv.P50Ms)
			o.P95Ms = max(o.P95Ms, iv.P95Ms)
			o.P99Ms = max(o.P99Ms, iv.P99Ms)
			o.MaxMs = max(o.MaxMs, iv.MaxMs)
			o.T = max(o.T, iv.T)
		}
		l.Agents = append(l.Agents, AgentLive{
			Label: labels[i], Name: names[i], Status: s.status, Error: s.err,
			OffsetMs: s.offsetMs, RTTMs: s.rttMs,
			RPS: p.RPS, Target: p.TargetRPS, Requests: p.Requests, Failed: p.Failed, InFlight: p.InFlight, Backlog: p.Backlog,
			P99Ms: p99,
		})
	}
	l.Latency, l.Service = lat.Stats(), svc.Stats()
	l.Histogram = lat.Buckets(loadtest.LiveHistogramBars)
	return l
}
