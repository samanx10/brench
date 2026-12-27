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
// counts and merge the agents' window histograms of the same second, so
// their percentiles are exact too, like the final report's.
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
	// Stream is the agents' gRPC streaming totals added up, like
	// loadtest.LiveView.Stream for one engine (messages/s over the longest
	// measured time so far); nil when no agent reports streams.
	Stream *models.StreamStats
	// LatencyHist and ServiceHist are the merged corrected-latency and
	// service-time histograms behind Latency and Service (copies the caller
	// owns), for metric exporters that publish buckets.
	LatencyHist, ServiceHist *loadtest.Histogram
	// Checks and Data are the agents' response check counts and test-data
	// use so far, merged like the final result's (nil without either).
	// ChecksPartial is set while an agent that runs checks or data does not
	// stream them (no CapLiveChecks: an older brench): its counts join at
	// the end, so the live numbers are a lower bound until then.
	Checks        []models.CheckStat
	Data          []models.DataReport
	ChecksPartial bool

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
	winLat    []loadtest.EncodedHistogram // aligned with intervals while complete
	winOffset int
	// winLatGap is set once a progress arrived without window histograms
	// (an agent that does not send them): from then on winLat is short and
	// those seconds use the worst agent's percentiles.
	winLatGap bool
	stream    *loadtest.PartialStream // latest cumulative stream totals
	// checks and data are the latest cumulative check counts and data use
	// (CapLiveChecks); liveChecks says the agent streams them.
	checks     []models.CheckStat
	data       []models.DataReport
	liveChecks bool
	// shape holds what the agent may report for its config (agenttext.go);
	// nil takes the counts as sent.
	shape *checkShape
}

// holdChecks and holdData apply s.shape.
func (s *liveState) holdChecks(c []models.CheckStat) []models.CheckStat {
	if s.shape == nil {
		return c
	}
	return s.shape.holdChecks(c)
}

func (s *liveState) holdData(d []models.DataReport) []models.DataReport {
	if s.shape == nil {
		return d
	}
	return s.shape.holdData(d)
}

// apply folds one progress message into the agent's live state. A bad
// histogram is dropped (the dashboard is a view; the report comes from the
// final result).
func (s *liveState) apply(p *Progress) {
	s.prog = *p
	s.prog.Latency, s.prog.Service, s.prog.Intervals, s.prog.WindowLatency = nil, nil, nil, nil
	// Stream is cumulative: the newest one replaces the last (a progress
	// without it keeps the last, so a row never vanishes mid-run).
	if p.Stream != nil {
		s.stream = p.Stream
	}
	s.prog.Stream = nil
	if p.Checks != nil {
		s.checks = s.holdChecks(p.Checks)
	}
	if p.Data != nil {
		s.data = s.holdData(p.Data)
	}
	s.prog.Checks, s.prog.Data = nil, nil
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
	if len(p.Intervals) > 0 {
		if len(s.intervals) == 0 {
			s.winOffset = p.WindowOffset
		}
		if !s.winLatGap && len(p.WindowLatency) == len(p.Intervals) && len(s.winLat) == len(s.intervals) {
			s.winLat = append(s.winLat, p.WindowLatency...)
		} else {
			s.winLatGap = true
		}
		s.intervals = append(s.intervals, p.Intervals...)
	}
}

// mergeLive sums the agents' live states into one Live. withChecks says
// the run has response checks or test data (an agent without CapLiveChecks
// then makes the live counts partial).
func mergeLive(states []*liveState, labels, names []string, withChecks bool) Live {
	l := Live{Errors: map[string]int64{}, StatusCodes: map[int]int64{}}
	var lat, svc loadtest.Histogram
	// Windows: only those every still-running agent has published, so the
	// newest second is never a partial sum.
	nWin := -1
	var wins []loadtest.AgentWindows
	for _, s := range states {
		if s.status == AgentFailed {
			continue
		}
		wins = append(wins, loadtest.AgentWindows{Offset: s.winOffset, Intervals: s.intervals, Latency: s.winLat})
		if len(s.intervals) == 0 && s.status != AgentDone && s.prog.Phase != "measure" {
			continue
		}
		if n := s.winOffset + len(s.intervals); nWin < 0 || n < nWin {
			nWin = n
		}
	}
	l.Intervals = loadtest.MergeWindows(wins, max(nWin, 0))
	var streams []*loadtest.PartialStream
	var measured float64
	var checks [][]models.CheckStat
	var data [][]models.DataReport
	for i, s := range states {
		if s.checks != nil {
			checks = append(checks, s.checks)
		}
		if s.data != nil {
			data = append(data, s.data)
		}
		if withChecks && !s.liveChecks && s.status != AgentConnecting && s.status != AgentFailed && s.status != AgentDone {
			l.ChecksPartial = true
		}
		if s.stream != nil {
			streams = append(streams, s.stream)
			measured = max(measured, s.prog.Elapsed)
		}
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
		l.Agents = append(l.Agents, AgentLive{
			Label: labels[i], Name: names[i], Status: s.status, Error: s.err,
			OffsetMs: s.offsetMs, RTTMs: s.rttMs,
			RPS: p.RPS, Target: p.TargetRPS, Requests: p.Requests, Failed: p.Failed, InFlight: p.InFlight, Backlog: p.Backlog,
			P99Ms: p99,
		})
	}
	l.Stream = loadtest.MergeStreamStats(streams, measured)
	if len(checks) > 0 {
		l.Checks = loadtest.MergeCheckStats(checks...)
	}
	if len(data) > 0 {
		l.Data = loadtest.MergeDataReports(data...)
	}
	l.Latency, l.Service = lat.Stats(), svc.Stats()
	l.LatencyHist, l.ServiceHist = &lat, &svc
	l.Histogram = lat.Buckets(loadtest.LiveHistogramBars)
	return l
}
