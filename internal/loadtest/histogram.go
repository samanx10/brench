package loadtest

import (
	"math"
	"math/bits"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Histogram layout. This is the HdrHistogram bucketing scheme with a unit of
// one microsecond: every power-of-two range of values is split into
// histSubBucketHalf linear sub-buckets, so a recorded value is resolved to
// within 1/1024 of itself (better than 3 significant digits, < 0.1% error).
//
// Counters live in segments of histSubBucketHalf entries. Segment s holds the
// upper half of bucket s-1 (segment 0 holds values 0..1023 µs, segment 1 holds
// 1024..2047 µs, segment 2 holds 2048..4095 µs at 2 µs resolution, and so on).
// Segments are allocated on first use, so a run whose latencies span a few
// powers of two costs a few tens of KB instead of a dense ~190 KB array.
const (
	histSubBucketHalfMag = 10
	histSubBucketHalf    = 1 << histSubBucketHalfMag // 1024
	histSubBucketCount   = 2 * histSubBucketHalf     // 2048
	histSubBucketMask    = histSubBucketCount - 1
	histSegments         = 24
	// histMaxUs is the largest value with its own bucket: 2^33-1 µs, about 2.4 h.
	// Larger values are clamped into the top bucket (Max stays exact).
	histMaxUs = int64(histSubBucketCount)<<(histSegments-2) - 1
)

// Histogram is a log-linear latency histogram in the style of HdrHistogram.
//
// Count, min, max, mean and standard deviation are tracked exactly (in
// nanoseconds) next to the buckets, so Max is the true slowest request rather
// than a bucket edge. Percentiles are read from the buckets and are accurate to
// the bucket resolution (< 0.1%), never from a sample.
//
// A Histogram is not safe for concurrent use. The recorder keeps one per shard
// and merges them on snapshot. Merging is exact (counts add up), which is the
// only correct way to combine percentiles across threads, windows or machines.
type Histogram struct {
	segs  [histSegments]*[histSubBucketHalf]int64
	count int64
	minNs int64
	maxNs int64
	sumNs float64
	sumSq float64 // sum of squared nanoseconds, for the standard deviation
}

// histIndex maps a value in microseconds to its counter index.
func histIndex(us int64) int {
	// Position of the highest set bit, at least the sub-bucket magnitude, tells
	// which power-of-two bucket the value is in.
	pow2Ceil := 64 - bits.LeadingZeros64(uint64(us)|histSubBucketMask)
	bucket := pow2Ceil - (histSubBucketHalfMag + 1)
	sub := int(us >> uint(bucket))
	return (bucket+1)<<histSubBucketHalfMag + sub - histSubBucketHalf
}

// histBounds returns the lowest and highest value in microseconds that map to
// counter index idx.
func histBounds(idx int) (lo, hi int64) {
	bucket := idx>>histSubBucketHalfMag - 1
	sub := int64(idx&(histSubBucketHalf-1)) + histSubBucketHalf
	if bucket < 0 {
		bucket = 0
		sub -= histSubBucketHalf
	}
	lo = sub << uint(bucket)
	return lo, lo + (int64(1) << uint(bucket)) - 1
}

// Record adds one observation. Negative durations count as zero.
func (h *Histogram) Record(d time.Duration) {
	ns := int64(d)
	if ns < 0 {
		ns = 0
	}
	us := ns / 1000
	if us > histMaxUs {
		us = histMaxUs
	}
	idx := histIndex(us)
	seg := h.segs[idx>>histSubBucketHalfMag]
	if seg == nil {
		seg = new([histSubBucketHalf]int64)
		h.segs[idx>>histSubBucketHalfMag] = seg
	}
	seg[idx&(histSubBucketHalf-1)]++

	if h.count == 0 || ns < h.minNs {
		h.minNs = ns
	}
	if ns > h.maxNs {
		h.maxNs = ns
	}
	h.count++
	f := float64(ns)
	h.sumNs += f
	h.sumSq += f * f
}

// Merge adds every observation of o into h.
func (h *Histogram) Merge(o *Histogram) {
	if o.count == 0 {
		return
	}
	for s, src := range o.segs {
		if src == nil {
			continue
		}
		dst := h.segs[s]
		if dst == nil {
			dst = new([histSubBucketHalf]int64)
			h.segs[s] = dst
		}
		for i, c := range src {
			dst[i] += c
		}
	}
	if h.count == 0 || o.minNs < h.minNs {
		h.minNs = o.minNs
	}
	if o.maxNs > h.maxNs {
		h.maxNs = o.maxNs
	}
	h.count += o.count
	h.sumNs += o.sumNs
	h.sumSq += o.sumSq
}

// Reset empties the histogram but keeps its allocated segments for reuse.
func (h *Histogram) Reset() {
	for _, seg := range h.segs {
		if seg != nil {
			clear(seg[:])
		}
	}
	h.count, h.minNs, h.maxNs, h.sumNs, h.sumSq = 0, 0, 0, 0, 0
}

// Count is the number of recorded observations.
func (h *Histogram) Count() int64 { return h.count }

// Max is the exact largest observation.
func (h *Histogram) Max() time.Duration { return time.Duration(h.maxNs) }

// Min is the exact smallest observation.
func (h *Histogram) Min() time.Duration { return time.Duration(h.minNs) }

// Mean is the exact arithmetic mean.
func (h *Histogram) Mean() time.Duration {
	if h.count == 0 {
		return 0
	}
	return time.Duration(h.sumNs / float64(h.count))
}

// StdDev is the population standard deviation.
func (h *Histogram) StdDev() time.Duration {
	if h.count == 0 {
		return 0
	}
	n := float64(h.count)
	mean := h.sumNs / n
	v := h.sumSq/n - mean*mean
	if v < 0 { // rounding noise when every value is equal
		v = 0
	}
	return time.Duration(math.Sqrt(v))
}

// Quantile returns the value at quantile q (0..1): the smallest recorded value
// v such that at least ceil(q*count) observations are <= v, reported as the
// top of v's bucket and clamped to the exact min and max. Quantile(1) is Max.
func (h *Histogram) Quantile(q float64) time.Duration {
	var out [1]time.Duration
	h.quantiles([]float64{q}, out[:])
	return out[0]
}

// quantiles fills out[i] with the value at qs[i]. qs must be ascending.
// One pass over the counters serves every quantile.
func (h *Histogram) quantiles(qs []float64, out []time.Duration) {
	if h.count == 0 {
		clear(out)
		return
	}
	targets := make([]int64, len(qs))
	for i, q := range qs {
		t := int64(math.Ceil(q * float64(h.count)))
		if t < 1 {
			t = 1
		}
		if t > h.count {
			t = h.count
		}
		targets[i] = t
	}
	qi := 0
	var cum int64
	for s, seg := range h.segs {
		if seg == nil {
			continue
		}
		for j, c := range seg {
			if c == 0 {
				continue
			}
			cum += c
			for qi < len(qs) && cum >= targets[qi] {
				if cum == h.count {
					// The last occupied bucket holds the max; report it exactly
					// (this also covers values clamped into the top bucket).
					out[qi] = time.Duration(h.maxNs)
				} else {
					_, hi := histBounds(s<<histSubBucketHalfMag | j)
					out[qi] = h.clamp(hi * 1000)
				}
				qi++
			}
			if qi == len(qs) {
				return
			}
		}
	}
	for ; qi < len(qs); qi++ {
		out[qi] = time.Duration(h.maxNs)
	}
}

func (h *Histogram) clamp(ns int64) time.Duration {
	if ns < h.minNs {
		ns = h.minNs
	}
	if ns > h.maxNs {
		ns = h.maxNs
	}
	return time.Duration(ns)
}

var statQuantiles = []float64{0.50, 0.90, 0.95, 0.99, 0.999}

// Stats summarises the histogram in milliseconds (rounded to 1 µs).
func (h *Histogram) Stats() models.LatencyStats {
	if h.count == 0 {
		return models.LatencyStats{}
	}
	var q [5]time.Duration
	h.quantiles(statQuantiles, q[:])
	return models.LatencyStats{
		Count:  h.count,
		Min:    durMs(h.Min()),
		Avg:    durMs(h.Mean()),
		StdDev: durMs(h.StdDev()),
		P50:    durMs(q[0]),
		P90:    durMs(q[1]),
		P95:    durMs(q[2]),
		P99:    durMs(q[3]),
		P999:   durMs(q[4]),
		Max:    durMs(h.Max()),
	}
}

// Buckets returns the distribution as up to n log-spaced bars from the exact
// min to the exact max, for plotting. Bars are never narrower than the
// histogram's own resolution, empty bars inside the range are kept (gaps are
// information) and empty bars at either end are trimmed.
func (h *Histogram) Buckets(n int) []models.HistogramBucket {
	if h.count == 0 || n <= 0 {
		return nil
	}
	lo := math.Max(float64(h.minNs), 1000) // ns; 1 µs floor keeps the log defined
	hi := float64(h.maxNs)
	if hi <= lo {
		return []models.HistogramBucket{{LeMs: durMs(h.Max()), Count: h.count}}
	}
	const minRatio = 1.001 // the histogram cannot resolve finer than ~0.1%
	ratio := math.Pow(hi/lo, 1/float64(n))
	if ratio < minRatio {
		ratio = minRatio
		n = int(math.Ceil(math.Log(hi/lo) / math.Log(ratio)))
	}
	logRatio := math.Log(ratio)
	counts := make([]int64, n+1) // bar 0 holds values <= lo, bar j holds (lo*r^(j-1), lo*r^j]
	for s, seg := range h.segs {
		if seg == nil {
			continue
		}
		for j, c := range seg {
			if c == 0 {
				continue
			}
			bl, bh := histBounds(s<<histSubBucketHalfMag | j)
			v := float64(h.clamp((bl + bh) * 500)) // bucket midpoint in ns
			bar := 0
			if v > lo {
				bar = int(math.Ceil(math.Log(v/lo) / logRatio))
				if bar > n {
					bar = n
				}
			}
			counts[bar] += c
		}
	}
	first, last := 0, n
	for first < n && counts[first] == 0 {
		first++
	}
	for last > first && counts[last] == 0 {
		last--
	}
	out := make([]models.HistogramBucket, 0, last-first+1)
	for j := first; j <= last; j++ {
		le := lo * math.Pow(ratio, float64(j))
		if j == n {
			le = hi
		}
		out = append(out, models.HistogramBucket{LeMs: roundTo(le/1e6, 4), Count: counts[j]})
	}
	return out
}

// durMs converts to milliseconds rounded to the microsecond.
func durMs(d time.Duration) float64 { return roundTo(float64(d)/1e6, 3) }

func roundTo(v float64, decimals int) float64 {
	p := math.Pow10(decimals)
	return math.Round(v*p) / p
}

// HeatBandsPerDecade is how many latency bands the per-second heatmap has per
// factor of ten (IntervalStat.Heat; the web and HTML reports draw the same).
const HeatBandsPerDecade = 4

// heatBand is the band of a latency in milliseconds: band k holds
// [10^(k/4), 10^((k+1)/4)) ms. Latencies under 1 µs count as 1 µs.
func heatBand(ms float64) int {
	ms = math.Max(ms, 0.001)
	return int(math.Floor(math.Log10(ms) * HeatBandsPerDecade))
}

// HeatBands counts every recorded value by heat band: counts[i] is band
// band0+i, empty bands at either end are trimmed, and the counts add up to
// Count. A histogram bucket goes to the band of its midpoint (clamped to the
// exact min and max), so only a value within the histogram's resolution
// (< 0.1%) of a band edge can land in the neighbouring band.
func (h *Histogram) HeatBands() (band0 int, counts []int64) {
	if h.count == 0 {
		return 0, nil
	}
	lo, hi := heatBand(float64(h.minNs)/1e6), heatBand(float64(h.maxNs)/1e6)
	counts = make([]int64, hi-lo+1)
	for s, seg := range h.segs {
		if seg == nil {
			continue
		}
		for j, c := range seg {
			if c == 0 {
				continue
			}
			bl, bh := histBounds(s<<histSubBucketHalfMag | j)
			ms := float64(h.clamp((bl+bh)*500)) / 1e6
			b := min(max(heatBand(ms), lo), hi)
			counts[b-lo] += c
		}
	}
	first, last := 0, len(counts)-1
	for first < last && counts[first] == 0 {
		first++
	}
	for last > first && counts[last] == 0 {
		last--
	}
	return lo + first, counts[first : last+1]
}
