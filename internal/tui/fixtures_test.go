package tui

import (
	"math"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/protowords"
)

// stallFrame is a constant-rate run against /stall?every=2&for=500 at
// 1,000 req/s, 6.2 s into a 10 s window after 2 s of warmup: the shape of
// the engine's honesty check (corrected p99 482 ms, service p99 0.909 ms).
func stallFrame() RunFrame {
	var iv []models.IntervalStat
	for i := 0; i < 6; i++ {
		p99 := 0.85
		if i%2 == 1 {
			p99 = 491
		} else if i > 0 {
			p99 = 322
		}
		iv = append(iv, models.IntervalStat{T: float64(i + 1), Requests: 1000, RPS: 1000, OK: 1000, P50Ms: 0.4, P95Ms: p99 / 2, P99Ms: p99, MaxMs: p99 + 8, InFlight: 10})
	}
	var hist []models.HistogramBucket
	lo, hi := 0.21, 501.0
	for i := 0; i < 80; i++ {
		le := lo * math.Pow(hi/lo, float64(i+1)/80)
		var c int64
		switch {
		case i < 6:
			c = int64([]int{120, 900, 2100, 1300, 300, 60}[i])
		case i >= 70:
			c = int64(10 + (i-70)*4)
		case i > 40 && i%7 == 0:
			c = 3
		}
		hist = append(hist, models.HistogramBucket{LeMs: math.Round(le*1e4) / 1e4, Count: c})
	}
	return RunFrame{
		Title:       "GET http://127.0.0.1:18220/stall?every=2&for=500",
		Load:        "fixed rate 1,000 req/s (open model) · max 10 in flight · 10 s measured · 2 s warmup",
		Elapsed:     8.2,
		Warmup:      2,
		Duration:    10,
		Phase:       "measure",
		OpenModel:   true,
		TargetRPS:   1000,
		CurrentRPS:  1000,
		Requests:    6184,
		Failed:      0,
		InFlight:    10,
		Backlog:     212,
		MaxInFlight: 10,
		Corrected:   Latency{P50: 0.412, P99: 482, P999: 499},
		Service:     Latency{P50: 0.38, P99: 0.909, P999: 1.2},
		Count:       6184,
		Errors:      map[string]int64{},
		StatusCodes: map[int]int64{200: 6184},
		Intervals:   iv,
		Histogram:   hist,
		MinMs:       0.21,
		MaxMs:       501,
	}
}

// closedFrame is a closed-loop run with errors, 3 s into 5 s, no warmup.
func closedFrame() RunFrame {
	var iv []models.IntervalStat
	for i, r := range []float64{136200, 141800, 98400} {
		iv = append(iv, models.IntervalStat{T: float64(i + 1), Requests: int64(r), RPS: r, P99Ms: []float64{1.2, 1.1, 4.8}[i]})
	}
	return RunFrame{
		Title:       "checkout API",
		Load:        "50 connections (closed loop) · 5 s measured",
		Elapsed:     3.4,
		Duration:    5,
		Phase:       "measure",
		CurrentRPS:  98400,
		Requests:    376400,
		Failed:      1290,
		InFlight:    50,
		Corrected:   Latency{P50: 0.269, P99: 1.26, P999: 3.9},
		Service:     Latency{P50: 0.269, P99: 1.26, P999: 3.9},
		Count:       376400,
		Errors:      map[string]int64{"timeout": 40, "connection reset": 250},
		StatusCodes: map[int]int64{200: 375110, 503: 1000},
		Intervals:   iv,
		Histogram:   []models.HistogramBucket{{LeMs: 0.1, Count: 2000}, {LeMs: 0.2, Count: 90000}, {LeMs: 0.4, Count: 200000}, {LeMs: 0.8, Count: 70000}, {LeMs: 1.6, Count: 12000}, {LeMs: 3.2, Count: 2000}, {LeMs: 6.4, Count: 400}},
		MinMs:       0.05,
		MaxMs:       6.4,
	}
}

// warmupFrame is the first second of a run with a 2 s warmup: nothing recorded yet.
func warmupFrame() RunFrame {
	f := stallFrame()
	f.Elapsed, f.Phase = 1.1, "warmup"
	f.Requests, f.InFlight, f.Backlog, f.CurrentRPS, f.Count = 0, 3, 0, 0, 0
	f.Corrected, f.Service = Latency{}, Latency{}
	f.Intervals, f.Histogram, f.MinMs, f.MaxMs = nil, nil, 0, 0
	f.StatusCodes = map[int]int64{}
	return f
}

// distFrame is a distributed constant-rate run over three agents: two
// measuring (one with a skewed clock), one that refused the config. The rest
// of the frame is the merged view.
func distFrame() RunFrame {
	f := stallFrame()
	f.Title = "GET http://127.0.0.1:18310/sleep?ms=2"
	f.Load = "fixed rate 1,000 req/s (open model) · max 10 in flight · 10 s measured · 2 s warmup · 3 agents"
	f.Agents = []AgentRow{
		{Label: "agent 1", Name: "127.0.0.1:18311", Status: "measure", RPS: 500, Target: 500, Requests: 3092, P99Ms: 482, OffsetMs: 0.4, RTTMs: 0.3},
		{Label: "agent 2", Name: "ssh://load2", Status: "measure", RPS: 498, Target: 500, Requests: 3092, Failed: 7, P99Ms: 471, OffsetMs: -312.6, RTTMs: 1.9},
		{Label: "agent 3", Name: "127.0.0.1:18313", Status: "failed", Error: "agent refused the config: private address (start the agent with --allow-private to allow it)"},
	}
	return f
}

// connectingFrame is the first frame of a distributed run, before the start.
func connectingFrame() RunFrame {
	f := warmupFrame()
	f.Phase, f.Elapsed, f.InFlight = "connecting", 0, 0
	f.Agents = []AgentRow{
		{Label: "agent 1", Name: "127.0.0.1:18311", Status: "ready", OffsetMs: 0.4},
		{Label: "agent 2", Name: "ssh://load2", Status: "connecting"},
	}
	return f
}

// streamFrame is a closed-loop server-streaming gRPC run: each call is one
// stream of 20 messages, so the stream rows show messages, msg/s, the first
// message and the gaps between messages.
func streamFrame() RunFrame {
	f := closedFrame()
	f.Title = "gRPC brench.target.Target/Stream 127.0.0.1:18830"
	f.Load = "8 connections (closed loop) · 5 s measured"
	f.CurrentRPS, f.Requests, f.Failed, f.InFlight, f.Count = 1210, 3620, 3, 8, 3620
	f.Corrected = Latency{P50: 6.1, P99: 9.8, P999: 14.2}
	f.Service = f.Corrected
	f.Errors = map[string]int64{"grpc Unavailable": 3}
	f.StatusCodes = map[int]int64{}
	f.Stream = &models.StreamStats{Kind: models.GRPCServerStream, Streams: 3620, Messages: 72400, MessagesPerSecond: 21290,
		FirstMessage: &models.LatencyStats{Count: 3620, P50: 0.42, P99: 1.9, P999: 3.1},
		Gap:          &models.LatencyStats{Count: 68780, P50: 0.28, P99: 0.81, P999: 2.4}}
	f.StreamRate = 24180
	f.Words = protowords.Of(models.TestConfig{Protocol: models.ProtocolGRPC}, nil, f.Stream)
	return f
}

// behindFrame is a constant-rate run that cannot reach its 2,000 req/s
// target (max in flight 10 at ~25 ms): the live hint says so.
func behindFrame() RunFrame {
	f := stallFrame()
	f.Title = "GET http://127.0.0.1:19080/sleep?ms=20"
	f.Load = "fixed rate 2,000 req/s (open model) · max 10 in flight · 10 s measured"
	f.Warmup, f.Elapsed, f.TargetRPS, f.CurrentRPS, f.Backlog = 0, 4.3, 2000, 398, 3204
	f.Intervals = nil
	for i, p50 := range []float64{180, 420, 690, 950} {
		f.Intervals = append(f.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 398, RPS: 398, OK: 398, P50Ms: p50, P99Ms: p50 * 1.6, MaxMs: p50 * 1.7, InFlight: 10, Dropped: 1600})
	}
	f.Corrected = Latency{P50: 560, P99: 1490, P999: 1520}
	f.Service = Latency{P50: 24.1, P99: 60.5, P999: 70.2}
	return f
}

// failingFrame is a closed-loop run whose error rate rose over the last
// seconds (503s from an overloaded target).
func failingFrame() RunFrame {
	f := closedFrame()
	f.Intervals = nil
	for i, failed := range []int64{0, 900, 12000, 31000} {
		f.Intervals = append(f.Intervals, models.IntervalStat{T: float64(i + 1), Requests: 100000, RPS: 100000, OK: 100000 - failed, Failed: failed, P50Ms: 0.3, P99Ms: 1.2})
	}
	f.Elapsed, f.Failed = 4.2, 43900
	f.Errors = map[string]int64{"connection reset": 900}
	f.StatusCodes = map[int]int64{200: 356100, 503: 43000}
	return f
}
