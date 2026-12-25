// Package stats holds the small, dependency-free statistics brench uses to decide
// whether two sets of measurements really differ: Mann–Whitney U (rank-sum) for
// "is B slower than A beyond noise", and a bootstrap confidence interval for the
// ratio of medians ("B is 1.8x slower, 95% CI 1.6x–2.0x").
//
// Inputs are independent observations, typically per-run or per-window p99s or
// medians. Never feed raw per-request latencies from one run as independent
// samples of "the system": they are autocorrelated. Use per-window or per-run
// summaries.
package stats

import (
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
)

// Summary describes one sample.
type Summary struct {
	N      int     `json:"n"`
	Mean   float64 `json:"mean"`
	Median float64 `json:"median"`
	StdDev float64 `json:"stdDev"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

// Summarize returns basic descriptive statistics. An empty sample gives a zero Summary.
func Summarize(xs []float64) Summary {
	if len(xs) == 0 {
		return Summary{}
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	var sum float64
	for _, x := range s {
		sum += x
	}
	mean := sum / float64(len(s))
	var ss float64
	for _, x := range s {
		ss += (x - mean) * (x - mean)
	}
	sd := 0.0
	if len(s) > 1 {
		sd = math.Sqrt(ss / float64(len(s)-1))
	}
	return Summary{N: len(s), Mean: mean, Median: medianSorted(s), StdDev: sd, Min: s[0], Max: s[len(s)-1]}
}

// Median of xs (copies; does not modify xs). Returns NaN for an empty sample.
func Median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	return medianSorted(s)
}

func medianSorted(s []float64) float64 {
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// MannWhitneyResult is a two-sided Mann–Whitney U test of A vs B.
type MannWhitneyResult struct {
	U      float64 `json:"u"`      // U statistic for sample A
	Z      float64 `json:"z"`      // normal approximation with tie correction and continuity correction
	P      float64 `json:"p"`      // two-sided p-value
	Effect float64 `json:"effect"` // common-language effect size: P(B > A) + 0.5 P(B == A), in [0,1]
	Exact  bool    `json:"exact"`  // true when P came from exact enumeration (at most 10 per side, ties included)
}

// MannWhitney compares two independent samples. It uses the exact (permutation) distribution
// when both samples have at most 10 observations (midranks when values tie), and the
// tie-corrected normal approximation otherwise. With fewer than 3 observations
// on either side it returns P = 1 (not enough evidence).
func MannWhitney(a, b []float64) MannWhitneyResult {
	n1, n2 := len(a), len(b)
	if n1 < 3 || n2 < 3 {
		return MannWhitneyResult{P: 1, Effect: effect(a, b)}
	}
	type obs struct {
		v     float64
		fromA bool
	}
	all := make([]obs, 0, n1+n2)
	for _, v := range a {
		all = append(all, obs{v, true})
	}
	for _, v := range b {
		all = append(all, obs{v, false})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v < all[j].v })
	ranks := make([]float64, len(all))
	var tieTerm float64
	ties := false
	for i := 0; i < len(all); {
		j := i
		for j+1 < len(all) && all[j+1].v == all[i].v {
			j++
		}
		r := float64(i+j)/2 + 1
		for k := i; k <= j; k++ {
			ranks[k] = r
		}
		if t := float64(j - i + 1); t > 1 {
			ties = true
			tieTerm += t*t*t - t
		}
		i = j + 1
	}
	var r1 float64
	for i, o := range all {
		if o.fromA {
			r1 += ranks[i]
		}
	}
	fn1, fn2 := float64(n1), float64(n2)
	u1 := r1 - fn1*(fn1+1)/2
	res := MannWhitneyResult{U: u1, Effect: effect(a, b)}
	mu := fn1 * fn2 / 2
	n := fn1 + fn2
	sigma := math.Sqrt(fn1 * fn2 / 12 * ((n + 1) - tieTerm/(n*(n-1))))
	if sigma > 0 {
		d := u1 - mu
		// continuity correction toward zero
		switch {
		case d > 0.5:
			d -= 0.5
		case d < -0.5:
			d += 0.5
		default:
			d = 0
		}
		res.Z = d / sigma
	}
	if n1 <= 10 && n2 <= 10 && !ties {
		res.P = exactP(n1, n2, u1)
		res.Exact = true
	} else if n1 <= 10 && n2 <= 10 {
		// Ties at small n: the normal approximation is anti-conservative
		// (4 vs 4 rounds {1,1,2,2} vs {2,3,3,3}: 0.047 against an exact
		// 0.086), so count the permutation distribution of the midranks.
		doubled := make([]int, len(ranks))
		for i, r := range ranks {
			doubled[i] = int(math.Round(2 * r))
		}
		res.P = exactPTies(doubled, n1, int(math.Round(2*r1)))
		res.Exact = true
	} else if sigma > 0 {
		res.P = math.Min(1, 2*(1-normCDF(math.Abs(res.Z))))
	} else {
		res.P = 1
	}
	return res
}

// effect is P(B > A) + 0.5 P(B == A) over all pairs.
func effect(a, b []float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0.5
	}
	var gt, eq float64
	for _, x := range a {
		for _, y := range b {
			switch {
			case y > x:
				gt++
			case y == x:
				eq++
			}
		}
	}
	return (gt + eq/2) / float64(len(a)*len(b))
}

// exactP is the two-sided exact p-value of U for sample sizes n1, n2 (no ties),
// by counting rank arrangements with dynamic programming.
func exactP(n1, n2 int, u float64) float64 {
	maxU := n1 * n2
	// counts[i][j][k]: arrangements of i A's and j B's with U (for A) = k
	prev := make([][]float64, n2+1)
	for j := range prev {
		prev[j] = make([]float64, maxU+1)
		prev[j][0] = 1 // zero A's: U = 0
	}
	for i := 1; i <= n1; i++ {
		cur := make([][]float64, n2+1)
		for j := 0; j <= n2; j++ {
			cur[j] = make([]float64, maxU+1)
			for k := 0; k <= maxU; k++ {
				// last element is an A: it beats the j B's before it
				var c float64
				if k-j >= 0 {
					c += prev[j][k-j]
				}
				// last element is a B
				if j > 0 {
					c += cur[j-1][k]
				}
				cur[j][k] = c
			}
		}
		prev = cur
	}
	dist := prev[n2]
	var total float64
	for _, c := range dist {
		total += c
	}
	mu := float64(maxU) / 2
	dev := math.Abs(u - mu)
	var tail float64
	for k, c := range dist {
		if math.Abs(float64(k)-mu) >= dev-1e-9 {
			tail += c
		}
	}
	return math.Min(1, tail/total)
}

// exactPTies is the two-sided permutation p-value of A's rank sum when ranks
// (doubled midranks, so integers) may tie: the share of all ways to pick n1
// of the observations as A whose rank sum is at least as far from its mean
// as the observed sum2 (also doubled).
func exactPTies(ranks []int, n1 int, sum2 int) float64 {
	maxS := 0
	for _, r := range ranks {
		maxS += r
	}
	// ways[j][s]: subsets of the items seen so far with j items and sum s
	ways := make([][]float64, n1+1)
	for j := range ways {
		ways[j] = make([]float64, maxS+1)
	}
	ways[0][0] = 1
	for _, r := range ranks {
		for j := n1; j >= 1; j-- {
			for s := maxS; s >= r; s-- {
				ways[j][s] += ways[j-1][s-r]
			}
		}
	}
	n := len(ranks)
	mean := float64(n1) * float64(maxS) / float64(n)
	dev := math.Abs(float64(sum2) - mean)
	var tail, total float64
	for s, c := range ways[n1] {
		total += c
		if math.Abs(float64(s)-mean) >= dev-1e-9 {
			tail += c
		}
	}
	if total == 0 {
		return 1
	}
	return math.Min(1, tail/total)
}

func normCDF(z float64) float64 { return 0.5 * math.Erfc(-z/math.Sqrt2) }

// RatioCI is a bootstrap confidence interval for median(B) / median(A).
type RatioCI struct {
	Ratio float64 `json:"ratio"` // point estimate median(B)/median(A)
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	Level float64 `json:"level"` // e.g. 0.95
}

// BootstrapMedianRatio resamples both samples with replacement `iters` times
// (default 2000) and returns the percentile interval of median(B)/median(A).
// seed makes results reproducible. Returns a zero RatioCI if either sample is
// empty or median(A) is zero.
func BootstrapMedianRatio(a, b []float64, level float64, iters int, seed uint64) RatioCI {
	if len(a) == 0 || len(b) == 0 {
		return RatioCI{}
	}
	ma := Median(a)
	if ma == 0 {
		return RatioCI{}
	}
	if iters <= 0 {
		iters = 2000
	}
	if level <= 0 || level >= 1 {
		level = 0.95
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	ratios := make([]float64, 0, iters)
	ra := make([]float64, len(a))
	rb := make([]float64, len(b))
	for i := 0; i < iters; i++ {
		for k := range ra {
			ra[k] = a[rng.IntN(len(a))]
		}
		for k := range rb {
			rb[k] = b[rng.IntN(len(b))]
		}
		m := Median(ra)
		if m == 0 {
			continue
		}
		ratios = append(ratios, Median(rb)/m)
	}
	if len(ratios) == 0 {
		return RatioCI{}
	}
	sort.Float64s(ratios)
	lo := ratios[int(math.Floor((1-level)/2*float64(len(ratios))))]
	hiIdx := int(math.Ceil((1+level)/2*float64(len(ratios)))) - 1
	if hiIdx >= len(ratios) {
		hiIdx = len(ratios) - 1
	}
	return RatioCI{Ratio: Median(b) / ma, Low: lo, High: ratios[hiIdx], Level: level}
}

// Verdict classifies a comparison where lower values are better (latency).
type Verdict string

const (
	VerdictSame     Verdict = "no-significant-difference"
	VerdictBFaster  Verdict = "b-faster"
	VerdictBSlower  Verdict = "b-slower"
	VerdictTooFewNs Verdict = "not-enough-data"
)

// Compare decides whether B differs from A for a lower-is-better metric.
// A difference counts only if the Mann–Whitney p-value is below alpha AND the
// median ratio moves by more than minChange (e.g. 0.05 = 5%), so tiny but
// "significant" differences on huge samples are not reported as regressions.
func Compare(a, b []float64, alpha, minChange float64) (Verdict, MannWhitneyResult, RatioCI) {
	if len(a) < 3 || len(b) < 3 {
		return VerdictTooFewNs, MannWhitney(a, b), BootstrapMedianRatio(a, b, 0.95, 2000, 1)
	}
	mw := MannWhitney(a, b)
	ci := BootstrapMedianRatio(a, b, 0.95, 2000, 1)
	// The 1e-9 absorbs float rounding: a change of exactly minChange (11/10-1
	// is 0.10000000000000009) is not "more than" minChange.
	if mw.P >= alpha || math.Abs(ci.Ratio-1) <= minChange+1e-9 {
		return VerdictSame, mw, ci
	}
	if ci.Ratio > 1 {
		return VerdictBSlower, mw, ci
	}
	return VerdictBFaster, mw, ci
}

// WilcoxonResult is a two-sided Wilcoxon signed-rank test of paired differences.
type WilcoxonResult struct {
	W float64 `json:"w"` // sum of ranks of the positive differences
	N int     `json:"n"` // pairs used (zero differences are dropped)
	P float64 `json:"p"` // exact two-sided p-value
}

// WilcoxonSignedRank tests whether paired differences d (for example
// log(current/baseline) per round) are centred on zero. Pairing is what lets
// an interleaved benchmark cancel drift: a slow round slows both sides, and
// only the within-round difference is tested. Zero differences are dropped
// (Wilcoxon's convention). The p-value is exact, by enumerating the sign
// patterns over the observed ranks (tied absolute values get mid-ranks), so
// it is valid for small samples with ties. With fewer than 2 non-zero
// differences it returns P = 1.
//
// The smallest possible two-sided p with n pairs is 2/2^n: n = 5 gives
// 0.0625, so at least 6 pairs are needed for p < 0.05.
func WilcoxonSignedRank(d []float64) WilcoxonResult {
	type obs struct {
		abs float64
		pos bool
	}
	var xs []obs
	for _, v := range d {
		if v == 0 || math.IsNaN(v) {
			continue
		}
		xs = append(xs, obs{math.Abs(v), v > 0})
	}
	n := len(xs)
	if n < 2 {
		return WilcoxonResult{N: n, P: 1}
	}
	sort.Slice(xs, func(i, j int) bool { return xs[i].abs < xs[j].abs })
	// Doubled ranks are integers even with mid-ranks.
	r2 := make([]int, n)
	for i := 0; i < n; {
		j := i
		for j+1 < n && xs[j+1].abs == xs[i].abs {
			j++
		}
		for k := i; k <= j; k++ {
			r2[k] = i + j + 2 // 2 * ((i+1 + j+1) / 2)
		}
		i = j + 1
	}
	total := 0
	w2 := 0
	for i, o := range xs {
		total += r2[i]
		if o.pos {
			w2 += r2[i]
		}
	}
	// dist[s] = number of sign patterns whose positive doubled-rank sum is s.
	dist := make([]float64, total+1)
	dist[0] = 1
	maxS := 0
	for _, r := range r2 {
		for s := maxS; s >= 0; s-- {
			if dist[s] != 0 {
				dist[s+r] += dist[s]
			}
		}
		maxS += r
	}
	mu := float64(total) / 2
	dev := math.Abs(float64(w2) - mu)
	var tail, all float64
	for s, c := range dist {
		all += c
		if math.Abs(float64(s)-mu) >= dev-1e-9 {
			tail += c
		}
	}
	return WilcoxonResult{W: float64(w2) / 2, N: n, P: math.Min(1, tail/all)}
}

// FormatP formats a p-value for people: two significant digits ("0.053",
// "0.0022"), "< 0.001" below 0.001. Rounding never carries a value across the
// 0.05 significance line, so 0.0499 prints as "0.049", not "0.050".
func FormatP(p float64) string {
	switch {
	case math.IsNaN(p) || p < 0:
		return "n/a"
	case p < 0.001:
		return "< 0.001"
	case p >= 0.995:
		return "1.0"
	}
	digits := 1 - int(math.Floor(math.Log10(p))) // decimals for 2 significant digits
	scale := math.Pow(10, float64(digits))
	r := math.Round(p*scale) / scale
	if p < 0.05 && r >= 0.05 {
		r = math.Floor(p*scale) / scale
	}
	return strconv.FormatFloat(r, 'f', digits, 64)
}
