package loadtest

import (
	"slices"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// maxSamples is the size of the request sample kept for scatter plots.
const maxSamples = 5000

// sampleItem is one request offered to a reservoir.
type sampleItem struct {
	key     uint64        // random priority; the k smallest keys are kept
	offset  time.Duration // intended start, relative to the measured window
	latency time.Duration // corrected latency
	status  int32
	step    int32 // scenario step index, -1 for single-URL runs
	// WebSocket and gRPC samples have no HTTP status, so they carry their
	// outcome: proto marks one, failed and errCat say how it ended.
	proto, failed bool
	errCat        string
}

// sampleReservoir keeps a uniform random sample of at most k requests using
// bottom-k sampling: every request gets an independent random 64-bit key and
// the k smallest keys win, which is a uniform sample without replacement.
//
// Unlike Algorithm R, bottom-k reservoirs merge exactly: the k smallest keys of
// the union of several reservoirs are a uniform sample of all their requests
// together. That lets every shard sample on its own without coordination.
//
// The reservoir is a max-heap on key, so heap[0] is the key to beat.
type sampleReservoir struct {
	k    int
	heap []sampleItem
}

func newSampleReservoir(k int) sampleReservoir {
	return sampleReservoir{k: k, heap: make([]sampleItem, 0, min(k, 256))}
}

// wants reports whether an item with this key would be kept. Callers use it to
// skip building the item for the vast majority of requests that lose.
func (r *sampleReservoir) wants(key uint64) bool {
	return len(r.heap) < r.k || key < r.heap[0].key
}

// offer adds it if its key is among the k smallest seen so far.
func (r *sampleReservoir) offer(it sampleItem) {
	if len(r.heap) < r.k {
		r.heap = append(r.heap, it)
		r.siftUp(len(r.heap) - 1)
		return
	}
	if r.k == 0 || it.key >= r.heap[0].key {
		return
	}
	r.heap[0] = it
	r.siftDown(0)
}

func (r *sampleReservoir) siftUp(i int) {
	h := r.heap
	for i > 0 {
		p := (i - 1) / 2
		if h[p].key >= h[i].key {
			return
		}
		h[p], h[i] = h[i], h[p]
		i = p
	}
}

func (r *sampleReservoir) siftDown(i int) {
	h := r.heap
	n := len(h)
	for {
		l := 2*i + 1
		if l >= n {
			return
		}
		big := l
		if rc := l + 1; rc < n && h[rc].key > h[l].key {
			big = rc
		}
		if h[i].key >= h[big].key {
			return
		}
		h[i], h[big] = h[big], h[i]
		i = big
	}
}

// sampleOK and sampleFailed are what Sample.OK points at; never written.
var sampleOK, sampleFailed = true, false

// mergeSamples combines shard reservoirs into one uniform sample of at most k
// requests, ordered by intended start time.
func mergeSamples(rs []*sampleReservoir, k int, stepNames []string) []models.Sample {
	var all []sampleItem
	for _, r := range rs {
		all = append(all, r.heap...)
	}
	if len(all) == 0 {
		return nil
	}
	if len(all) > k {
		slices.SortFunc(all, func(a, b sampleItem) int {
			switch {
			case a.key < b.key:
				return -1
			case a.key > b.key:
				return 1
			}
			return 0
		})
		all = all[:k]
	}
	slices.SortFunc(all, func(a, b sampleItem) int {
		switch {
		case a.offset < b.offset:
			return -1
		case a.offset > b.offset:
			return 1
		}
		return 0
	})
	out := make([]models.Sample, len(all))
	for i, it := range all {
		s := models.Sample{
			T:         roundTo(it.offset.Seconds(), 6),
			LatencyMs: durMs(it.latency),
			Status:    int(it.status),
		}
		if it.step >= 0 && int(it.step) < len(stepNames) {
			s.Step = stepNames[it.step]
		}
		if it.proto {
			if it.failed {
				s.OK, s.Error = &sampleFailed, it.errCat
			} else {
				s.OK = &sampleOK
			}
		}
		out[i] = s
	}
	return out
}
