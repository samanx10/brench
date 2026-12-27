package stats

import (
	"math"
	"sort"
)

// USL is Gunther's Universal Scalability Law fitted to measured load
// levels: X(N) = λN / (1 + σ(N-1) + κN(N-1)), where N is concurrency
// (requests in flight) and X throughput. σ is contention (work that
// queues on something shared), κ coherency (work every extra request
// makes for all the others: when it is above 0, throughput peaks and
// then falls).
type USL struct {
	Lambda float64 `json:"lambda"` // throughput of one request in flight, req/s
	Sigma  float64 `json:"sigma"`  // contention, 0..1
	Kappa  float64 `json:"kappa"`  // coherency, >= 0
	R2     float64 `json:"r2"`     // fit quality on throughput, 1 = perfect
	Points int     `json:"points"` // load levels fitted
	// PeakN and PeakX: the concurrency where throughput peaks and the peak
	// throughput; 0 when κ is 0 (no peak: throughput approaches λ/σ).
	PeakN float64 `json:"peakN,omitempty"`
	PeakX float64 `json:"peakX,omitempty"`
	// MaxN is the highest concurrency measured; a peak far beyond it is an
	// extrapolation.
	MaxN float64 `json:"maxN"`
}

// USLPoint is one measured load level.
type USLPoint struct{ N, X float64 }

// USLMinPoints is the fewest distinct load levels FitUSL accepts: three
// parameters need several more points than that to be told apart from noise.
const USLMinPoints = 6

// Throughput is the fitted X(N).
func (u USL) Throughput(n float64) float64 {
	return u.Lambda * n / (1 + u.Sigma*(n-1) + u.Kappa*n*(n-1))
}

// FitUSL fits the law by least squares on throughput. ok is false with
// fewer than USLMinPoints distinct concurrency levels (rounded to 0.1),
// concurrency spanning less than 2x, or non-finite input. Points at the
// same level are averaged first, so a long level does not outweigh a short
// one.
//
// For fixed σ and κ the best λ has a closed form, so the search is over σ
// in [0, 1] and κ in [0, 1]: a coarse grid (κ log-spaced) and then a
// shrinking pattern search around the best cell.
func FitUSL(pts []USLPoint) (USL, bool) {
	levels := map[float64][]float64{}
	for _, p := range pts {
		if math.IsNaN(p.N) || math.IsInf(p.N, 0) || math.IsNaN(p.X) || math.IsInf(p.X, 0) || p.N <= 0 || p.X < 0 {
			continue
		}
		k := math.Round(p.N*10) / 10
		levels[k] = append(levels[k], p.X)
	}
	if len(levels) < USLMinPoints {
		return USL{}, false
	}
	ns := make([]float64, 0, len(levels))
	for n := range levels {
		ns = append(ns, n)
	}
	sort.Float64s(ns)
	if ns[len(ns)-1] < 2*ns[0] {
		return USL{}, false
	}
	xs := make([]float64, len(ns))
	for i, n := range ns {
		xs[i] = mean(levels[n])
	}

	// sse returns the error and best λ for σ, κ.
	sse := func(s, k float64) (float64, float64) {
		var gx, gg float64
		g := make([]float64, len(ns))
		for i, n := range ns {
			g[i] = n / (1 + s*(n-1) + k*n*(n-1))
			gx += g[i] * xs[i]
			gg += g[i] * g[i]
		}
		if gg == 0 {
			return math.Inf(1), 0
		}
		l := gx / gg
		var e float64
		for i := range ns {
			d := xs[i] - l*g[i]
			e += d * d
		}
		return e, l
	}
	best := math.Inf(1)
	var bs, bk float64
	kappas := []float64{0}
	for e := -8.0; e <= 0; e += 0.25 {
		kappas = append(kappas, math.Pow(10, e))
	}
	for si := 0; si <= 100; si++ {
		s := float64(si) / 100
		for _, k := range kappas {
			if e, _ := sse(s, k); e < best {
				best, bs, bk = e, s, k
			}
		}
	}
	ds, dk := 0.01, math.Max(bk, 1e-8)
	for range 200 {
		moved := false
		for _, c := range [][2]float64{{bs + ds, bk}, {bs - ds, bk}, {bs, bk + dk}, {bs, bk - dk}} {
			s, k := math.Min(math.Max(c[0], 0), 1), math.Min(math.Max(c[1], 0), 1)
			if e, _ := sse(s, k); e < best {
				best, bs, bk, moved = e, s, k, true
			}
		}
		if !moved {
			ds /= 2
			dk /= 2
			if ds < 1e-7 && dk < 1e-12 {
				break
			}
		}
	}
	_, lambda := sse(bs, bk)
	avg := mean(xs)
	var sst float64
	for _, x := range xs {
		sst += (x - avg) * (x - avg)
	}
	r2 := 0.0
	if sst > 0 {
		r2 = 1 - best/sst
	}
	u := USL{Lambda: lambda, Sigma: bs, Kappa: bk, R2: r2, Points: len(ns), MaxN: ns[len(ns)-1]}
	if bk > 0 && bs < 1 {
		u.PeakN = math.Sqrt((1 - bs) / bk)
		u.PeakX = u.Throughput(u.PeakN)
	}
	return u, true
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}
