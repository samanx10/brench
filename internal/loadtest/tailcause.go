package loadtest

import (
	"math/bits"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Tail attribution ("where did the p99 go"): every request that got a
// connection adds its phases to the bucket of its latency. At the end the
// buckets of the slowest ~1% and those around the median are summed, so
// the report can say which phase the tail paid for. Exact means over each
// group, no sampling; per request it costs one bit length and a few adds
// under the shard lock the recorder already holds.

// tailSubBits sub-buckets per power of two: 8 sub-buckets make each bucket
// at most 12.5% wide (about 9% on average).
const tailSubBits = 3

// tailBuckets covers every positive time.Duration.
const tailBuckets = (64-tailSubBits-1)*(1<<tailSubBits) + (1 << tailSubBits)

// Parts of a request's latency a tail bucket sums, in nanoseconds.
const (
	tailLatency = iota
	tailQueue
	tailDNS
	tailConnect
	tailTLS
	tailTTFB
	tailTransfer
	tailParts
)

// tailMinRequests: fewer requests than this make the slowest 1% under 10
// requests, too few to say where their time went.
const tailMinRequests = 1000

type tailBucket struct {
	n, failed, newConns int64
	sum                 [tailParts]int64
}

// tailAcc is allocated on the first request it records (HTTP runs only).
type tailAcc struct {
	b []tailBucket
}

// tailIndex is the bucket of a latency: exact below 8 ns, then 8 buckets
// per power of two.
func tailIndex(d time.Duration) int {
	if d < 1<<tailSubBits {
		return max(int(d), 0)
	}
	e := bits.Len64(uint64(d)) // >= tailSubBits+1
	sub := int(uint64(d)>>(e-tailSubBits-1)) & (1<<tailSubBits - 1)
	return (e-tailSubBits)*(1<<tailSubBits) + sub
}

// tailLow is the smallest latency of bucket i.
func tailLow(i int) time.Duration {
	if i < 1<<tailSubBits {
		return time.Duration(i)
	}
	e := i>>tailSubBits + tailSubBits
	sub := i & (1<<tailSubBits - 1)
	return time.Duration(uint64(1<<tailSubBits+sub) << (e - tailSubBits - 1))
}

// record adds one request: its corrected latency, its wait between the
// intended and the actual send, and its phases.
func (a *tailAcc) record(latency, queue time.Duration, p *phaseTimes, ok bool) {
	if a.b == nil {
		a.b = make([]tailBucket, tailBuckets)
	}
	b := &a.b[tailIndex(latency)]
	b.n++
	if !ok {
		b.failed++
	}
	if p.conn == connNew {
		b.newConns++
	}
	b.sum[tailLatency] += int64(latency)
	if queue > 0 {
		b.sum[tailQueue] += int64(queue)
	}
	for i, part := range [...]int{tailDNS, tailConnect, tailTLS, tailTTFB, tailTransfer} {
		if d := p.d[i]; d > 0 {
			b.sum[part] += int64(d)
		}
	}
}

func (a *tailAcc) merge(o *tailAcc) {
	if o.b == nil {
		return
	}
	if a.b == nil {
		a.b = make([]tailBucket, tailBuckets)
	}
	for i := range o.b {
		x, y := &a.b[i], &o.b[i]
		x.n += y.n
		x.failed += y.failed
		x.newConns += y.newConns
		for k := range x.sum {
			x.sum[k] += y.sum[k]
		}
	}
}

// cause compares the slowest ~1% with the requests around the median; nil
// with too few requests or when the two groups share a bucket (a latency
// spread too narrow to tell them apart).
func (a *tailAcc) cause() *models.TailCause {
	var total int64
	for i := range a.b {
		total += a.b[i].n
	}
	if total < tailMinRequests {
		return nil
	}
	// The tail: whole buckets from the top until they hold 1%.
	want := (total + 99) / 100
	var tail tailBucket
	tailFrom := -1
	for i := len(a.b) - 1; i >= 0 && tail.n < want; i-- {
		if a.b[i].n > 0 {
			addBucket(&tail, &a.b[i])
			tailFrom = i
		}
	}
	// Typical: every bucket holding a rank between 40% and 60%.
	lo, hi := float64(total)*0.4, float64(total)*0.6
	var typ tailBucket
	typTo := -1
	var cum int64
	for i := range a.b {
		n := a.b[i].n
		if n == 0 {
			continue
		}
		if float64(cum) < hi && float64(cum+n) > lo {
			addBucket(&typ, &a.b[i])
			typTo = i
		}
		cum += n
	}
	if tailFrom <= typTo || typ.n == 0 || tail.n == 0 {
		return nil
	}
	return &models.TailCause{
		FromMs:  roundTo(float64(tailLow(tailFrom))/1e6, 3),
		Tail:    shareOf(&tail),
		Typical: shareOf(&typ),
	}
}

func addBucket(dst, src *tailBucket) {
	dst.n += src.n
	dst.failed += src.failed
	dst.newConns += src.newConns
	for k := range dst.sum {
		dst.sum[k] += src.sum[k]
	}
}

func shareOf(b *tailBucket) models.PhaseShare {
	mean := func(k int) float64 { return float64(b.sum[k]) / float64(b.n) / 1e6 }
	s := models.PhaseShare{
		Requests: b.n, Failed: b.failed, NewConns: b.newConns,
		LatencyMs:  roundTo(mean(tailLatency), 3),
		QueueMs:    roundTo(mean(tailQueue), 3),
		DNSMs:      roundTo(mean(tailDNS), 3),
		ConnectMs:  roundTo(mean(tailConnect), 3),
		TLSMs:      roundTo(mean(tailTLS), 3),
		TTFBMs:     roundTo(mean(tailTTFB), 3),
		TransferMs: roundTo(mean(tailTransfer), 3),
	}
	rest := mean(tailLatency)
	for _, k := range []int{tailQueue, tailDNS, tailConnect, tailTLS, tailTTFB, tailTransfer} {
		rest -= mean(k)
	}
	s.OtherMs = roundTo(max(rest, 0), 3)
	return s
}

// TailWire is one non-empty tail bucket as an agent sends it (Partial.Tail).
type TailWire struct {
	I        int     `json:"i"`
	N        int64   `json:"n"`
	Failed   int64   `json:"f,omitempty"`
	NewConns int64   `json:"c,omitempty"`
	Sum      []int64 `json:"s"` // latency, queue, dns, connect, tls, ttfb, transfer (ns)
}

func (a *tailAcc) encode() []TailWire {
	var out []TailWire
	for i := range a.b {
		b := &a.b[i]
		if b.n == 0 {
			continue
		}
		out = append(out, TailWire{I: i, N: b.n, Failed: b.failed, NewConns: b.newConns, Sum: append([]int64(nil), b.sum[:]...)})
	}
	return out
}

// mergeWire adds an agent's buckets; malformed entries are skipped (the
// tail reading is optional, a bad one must not fail the run's merge).
func (a *tailAcc) mergeWire(ws []TailWire) {
	for _, w := range ws {
		if w.I < 0 || w.I >= tailBuckets || w.N <= 0 || len(w.Sum) != tailParts {
			continue
		}
		if a.b == nil {
			a.b = make([]tailBucket, tailBuckets)
		}
		addBucket(&a.b[w.I], &tailBucket{n: w.N, failed: w.Failed, newConns: w.NewConns, sum: [tailParts]int64(w.Sum)})
	}
}
