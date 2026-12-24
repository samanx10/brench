package loadtest

// Live histograms for distributed runs. An agent streams what its corrected
// latency and service-time histograms gained since the previous progress
// message; the controller adds the increments per agent and merges agents
// bucket by bucket, so the live dashboard of a distributed run shows exact
// percentiles over every request recorded so far, never an average.

// LiveHistograms returns merged copies of the corrected-latency and
// service-time histograms recorded so far. Both are nil before Start. Like
// Live, it locks each recorder shard once; call it about once a second.
func (e *Engine) LiveHistograms() (latency, service *Histogram) {
	if e.rec == nil {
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
