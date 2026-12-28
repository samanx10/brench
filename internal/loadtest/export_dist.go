package loadtest

import (
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Live histograms for distributed runs. An agent streams what its corrected
// latency and service-time histograms gained since the previous progress
// message; the controller adds the increments per agent and merges agents
// bucket by bucket, so the live dashboard of a distributed run shows exact
// percentiles over every request recorded so far, never an average.

// LiveHistograms returns merged copies of the corrected-latency and
// service-time histograms recorded so far. Both are nil before Start. Like
// Live, it locks each recorder shard once; call it about once a second.
func (e *Engine) LiveHistograms() (latency, service *Histogram) {
	if !e.started() {
		return nil, nil
	}
	latency, service = &Histogram{}, &Histogram{}
	for _, sh := range e.rec.shards {
		sh.mu.Lock()
		latency.Merge(&sh.latency)
		service.Merge(&sh.service)
		sh.mu.Unlock()
	}
	return latency, service
}

// EncodeSince encodes what h holds beyond prev: the bucket, count and sum
// increments, with h's own (cumulative) min and max. Adding the decoded
// increment to a histogram equal to prev gives h exactly. ok is false when h
// is not a superset of prev (a counter went down, for example after a reset);
// send Encode() in full then. A nil prev encodes all of h.
func (h *Histogram) EncodeSince(prev *Histogram) (e EncodedHistogram, ok bool) {
	if prev == nil || prev.count == 0 {
		return h.Encode(), true
	}
	if h.count < prev.count {
		return EncodedHistogram{}, false
	}
	e = EncodedHistogram{Count: h.count - prev.count, SumNs: h.sumNs - prev.sumNs, SumSq: h.sumSq - prev.sumSq}
	for s, seg := range h.segs {
		old := prev.segs[s]
		if seg == nil {
			if old != nil {
				for _, c := range old {
					if c != 0 {
						return EncodedHistogram{}, false
					}
				}
			}
			continue
		}
		for i, c := range seg {
			var o int64
			if old != nil {
				o = old[i]
			}
			switch {
			case c < o:
				return EncodedHistogram{}, false
			case c > o:
				e.Buckets = append(e.Buckets, [2]int64{int64(s<<histSubBucketHalfMag + i), c - o})
			}
		}
	}
	if e.Count > 0 {
		e.MinNs, e.MaxNs = h.minNs, h.maxNs
	}
	return e, true
}

// Per-window histograms. Each published 1 s window keeps its corrected
// latency histogram, so a controller can merge the same second from every
// agent bucket by bucket: per-second percentiles of a distributed run are
// then exact, like the totals, instead of the worst agent's value.

// KeepWindowHistograms makes the engine keep every published window's
// latency histogram (WindowHistograms, Partial.WindowLatency). Agents call
// it; a single run does not need it. Call it before Start.
func (e *Engine) KeepWindowHistograms() { e.keepWinHist = true }

// WindowHistograms returns the latency histograms of the published windows
// from index from on, aligned with LiveView.Intervals. Nil unless
// KeepWindowHistograms was called.
func (e *Engine) WindowHistograms(from int) []EncodedHistogram {
	e.mu.Lock()
	defer e.mu.Unlock()
	if from >= len(e.winHists) {
		return nil
	}
	return append([]EncodedHistogram(nil), e.winHists[max(from, 0):]...)
}

// AgentWindows is one agent's per-second windows, for MergeWindows.
type AgentWindows struct {
	// Offset is the common window index of this agent's first window: 0 when
	// the agent started on the synchronized start, k when it started k
	// seconds late.
	Offset    int
	Intervals []models.IntervalStat
	// Latency holds the windows' histograms, aligned with Intervals. It may
	// be shorter or nil (an agent that did not send them); such windows fall
	// back to the worst agent's percentiles.
	Latency []EncodedHistogram
}

// MergeWindows merges agents' windows by common second. Counts add up. When
// every agent that has a window for a second also sent its histogram, the
// histograms are merged and p50/p95/p99/max come from the merged histogram,
// exactly as if one engine had recorded every request. Otherwise that
// second's percentiles are the worst agent's (an upper bound). limit caps
// the number of common windows (< 0: no cap).
func MergeWindows(agents []AgentWindows, limit int) []models.IntervalStat {
	n := 0
	for _, a := range agents {
		n = max(n, a.Offset+len(a.Intervals))
	}
	if limit >= 0 {
		n = min(n, limit)
	}
	if n <= 0 {
		return nil
	}
	out := make([]models.IntervalStat, n)
	hists := make([]*Histogram, n)
	exact := make([]bool, n)
	for i := range exact {
		exact[i] = true
	}
	for _, a := range agents {
		for j, iv := range a.Intervals {
			g := a.Offset + j
			if g < 0 || g >= n {
				continue
			}
			o := &out[g]
			o.Requests += iv.Requests
			o.RPS = roundTo(o.RPS+iv.RPS, 2)
			o.OK += iv.OK
			o.Failed += iv.Failed
			o.InFlight += iv.InFlight
			o.Dropped += iv.Dropped
			o.Workers = roundTo(o.Workers+iv.Workers, 2)
			o.P50Ms = max(o.P50Ms, iv.P50Ms)
			o.P95Ms = max(o.P95Ms, iv.P95Ms)
			o.P99Ms = max(o.P99Ms, iv.P99Ms)
			o.MaxMs = max(o.MaxMs, iv.MaxMs)
			o.T = max(o.T, iv.T+float64(a.Offset))
			if !exact[g] {
				continue
			}
			if j >= len(a.Latency) {
				exact[g] = false
				continue
			}
			h, err := DecodeHistogram(a.Latency[j])
			if err != nil || h.count != iv.Requests {
				exact[g] = false
				continue
			}
			if hists[g] == nil {
				hists[g] = &Histogram{}
			}
			hists[g].Merge(h)
		}
	}
	for g := range out {
		if !exact[g] || hists[g] == nil {
			continue
		}
		o := &out[g]
		var q [3]time.Duration
		hists[g].quantiles([]float64{0.50, 0.95, 0.99}, q[:])
		o.P50Ms, o.P95Ms, o.P99Ms = durMs(q[0]), durMs(q[1]), durMs(q[2])
		o.MaxMs = durMs(hists[g].Max())
		o.HeatBand0, o.Heat = hists[g].HeatBands()
	}
	return out
}
