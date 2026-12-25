package stats

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Reference values in this file were derived by hand from the definitions in
// Hollander, Wolfe & Chicken, "Nonparametric Statistical Methods" (3rd ed.,
// ch. 4, the Wilcoxon rank-sum / Mann–Whitney test): U_A = R_A - n1(n1+1)/2,
// exact null distribution = all C(n1+n2, n1) rank arrangements equally likely,
// large-sample approximation with mid-ranks for ties and the tie-corrected
// variance n1 n2 / 12 * ((n+1) - sum(t^3-t) / (n(n-1))), continuity 0.5.
// They match scipy.stats.mannwhitneyu(a, b, alternative="two-sided") with
// method="exact" and method="asymptotic", use_continuity=True respectively.

func near(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.6f, want %.6f (±%g)", name, got, want, tol)
	}
}

func TestMannWhitneyExactTextbook(t *testing.T) {
	cases := []struct {
		name string
		a, b []float64
		u, p float64
	}{
		// Complete separation, n1=n2=3: only 2 of C(6,3)=20 arrangements are
		// this extreme, p = 2/20.
		{"separated 3v3", []float64{1, 2, 3}, []float64{4, 5, 6}, 0, 0.1},
		// n1=n2=4: p = 2/C(8,4) = 2/70.
		{"separated 4v4", []float64{1, 2, 3, 4}, []float64{5, 6, 7, 8}, 0, 2.0 / 70},
		// Reversed: U_A = n1*n2, same p.
		{"reversed 4v4", []float64{5, 6, 7, 8}, []float64{1, 2, 3, 4}, 16, 2.0 / 70},
		// Interleaved 3v3: R_A = 1+3+5 = 9, U = 3. Null counts for U = 0..9 are
		// 1,1,2,3,3,3,3,2,1,1; |U-4.5| >= 1.5 covers 14 of 20 arrangements.
		{"interleaved 3v3", []float64{1, 3, 5}, []float64{2, 4, 6}, 3, 0.7},
		// Unequal sizes 3v5 separated: p = 2/C(8,3) = 2/56.
		{"separated 3v5", []float64{1, 2, 3}, []float64{4, 5, 6, 7, 8}, 0, 2.0 / 56},
	}
	for _, c := range cases {
		r := MannWhitney(c.a, c.b)
		if !r.Exact {
			t.Errorf("%s: expected the exact distribution", c.name)
		}
		near(t, c.name+" U", r.U, c.u, 1e-12)
		near(t, c.name+" p", r.P, c.p, 1e-12)
	}
}

func TestMannWhitneyTiesNormalApprox(t *testing.T) {
	// A = {1,2,2,3}, B = {2,3,4,5}. Mid-ranks: 1->1, 2->3 (x3), 3->5.5 (x2),
	// 4->7, 5->8. R_A = 12.5, U_A = 2.5, mean 8. Tie term (27-3)+(8-2) = 30.
	// sigma = sqrt(16/12 * (9 - 30/56)) = 3.359422; z = (2.5-8+0.5)/sigma = -1.488353;
	// p = 2*(1-Phi(1.488353)) = 0.136662 is the approximation; at 4 vs 4 the
	// p-value is the exact permutation one over the midranks: 14/70.
	r := MannWhitney([]float64{1, 2, 2, 3}, []float64{2, 3, 4, 5})
	if !r.Exact {
		t.Fatal("small samples with ties must use the exact permutation distribution")
	}
	near(t, "U", r.U, 2.5, 1e-12)
	near(t, "z", r.Z, -1.488353, 1e-5)
	near(t, "p", r.P, permP([]float64{1, 2, 2, 3}, []float64{2, 3, 4, 5}), 1e-12)
	// Past 10 per side ties use the tie-corrected normal approximation.
	big := MannWhitney([]float64{1, 2, 2, 3, 1, 2, 2, 3, 1, 2, 2}, []float64{2, 3, 4, 5, 2, 3, 4, 5, 2, 3, 4})
	if big.Exact {
		t.Fatal("11 vs 11 with ties must use the normal approximation")
	}
	// Effect P(B>A)+0.5P(B=A) = 13.5/16 = U_B/(n1 n2).
	near(t, "effect", r.Effect, 13.5/16, 1e-12)
}

func TestMannWhitneyAllEqual(t *testing.T) {
	// Every value tied: variance is zero, there is no evidence of a difference.
	r := MannWhitney([]float64{5, 5, 5, 5}, []float64{5, 5, 5})
	if r.P != 1 || r.Z != 0 || r.Effect != 0.5 {
		t.Fatalf("all-equal samples: %+v", r)
	}
}

func TestMannWhitneyTooFew(t *testing.T) {
	r := MannWhitney([]float64{1, 2}, []float64{3, 4, 5})
	if r.P != 1 || r.Effect != 1 {
		t.Fatalf("n<3: %+v", r)
	}
	if e := MannWhitney(nil, nil).Effect; e != 0.5 {
		t.Fatalf("empty effect %v", e)
	}
}

func TestMannWhitneySymmetry(t *testing.T) {
	// Swapping the samples gives U_B = n1 n2 - U_A, the same p, and effect 1-e.
	rng := rand.New(rand.NewPCG(7, 11))
	for i := 0; i < 50; i++ {
		n1, n2 := 3+rng.IntN(20), 3+rng.IntN(20)
		a, b := make([]float64, n1), make([]float64, n2)
		for k := range a {
			a[k] = math.Round(rng.NormFloat64()*10) / 2 // some ties
		}
		for k := range b {
			b[k] = math.Round(rng.NormFloat64()*10+3) / 2
		}
		ab, ba := MannWhitney(a, b), MannWhitney(b, a)
		near(t, "U sum", ab.U+ba.U, float64(n1*n2), 1e-9)
		near(t, "p symmetric", ab.P, ba.P, 1e-12)
		near(t, "effect symmetric", ab.Effect+ba.Effect, 1, 1e-12)
		if ab.P < 0 || ab.P > 1 {
			t.Fatalf("p out of range: %v", ab.P)
		}
	}
}

func TestExactPMatchesCombinatorics(t *testing.T) {
	// The most extreme U has probability 1/C(n1+n2, n1) per tail.
	binom := func(n, k int) float64 {
		r := 1.0
		for i := 1; i <= k; i++ {
			r = r * float64(n-k+i) / float64(i)
		}
		return r
	}
	for n1 := 1; n1 <= 10; n1++ {
		for n2 := 1; n2 <= 10; n2++ {
			want := math.Min(1, 2/binom(n1+n2, n1))
			near(t, "exactP extreme", exactP(n1, n2, 0), want, 1e-12)
			// The centre of the distribution has p = 1.
			if p := exactP(n1, n2, float64(n1*n2)/2); p != 1 {
				t.Fatalf("exactP(%d,%d, centre) = %v", n1, n2, p)
			}
		}
	}
}

func TestExactAndNormalAgreeAtN10(t *testing.T) {
	// Near the exact/approximate switch the two methods must tell the same story.
	a := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	b := []float64{4.5, 5.5, 6.5, 7.5, 8.5, 9.5, 10.5, 11.5, 12.5, 13.5}
	exact := MannWhitney(a, b)
	approx := 2 * (1 - normCDF(math.Abs(exact.Z)))
	if !exact.Exact || math.Abs(exact.P-approx) > 0.01 {
		t.Fatalf("exact p %.4f vs normal %.4f", exact.P, approx)
	}
}

func TestMannWhitneyTypeIErrorRate(t *testing.T) {
	// Under the null (same distribution) the test must reject at alpha=0.05
	// no more than about 5% of the time. The exact test at 8v8 is slightly
	// conservative, the normal one at 30v30 close to nominal.
	rng := rand.New(rand.NewPCG(2026, 12))
	for _, n := range []int{8, 30} {
		const trials = 2000
		rejects := 0
		for i := 0; i < trials; i++ {
			a, b := make([]float64, n), make([]float64, n)
			for k := range a {
				a[k] = rng.ExpFloat64()
				b[k] = rng.ExpFloat64()
			}
			if MannWhitney(a, b).P < 0.05 {
				rejects++
			}
		}
		rate := float64(rejects) / trials
		t.Logf("n=%d: type I error rate %.3f", n, rate)
		if rate < 0.025 || rate > 0.07 {
			t.Errorf("n=%d: type I error rate %.3f, want about 0.05", n, rate)
		}
	}
}

func TestMannWhitneyPowerOnRealShift(t *testing.T) {
	// A 50% slowdown at n=20 per side must be detected nearly always.
	rng := rand.New(rand.NewPCG(3, 5))
	hits := 0
	for i := 0; i < 500; i++ {
		a, b := make([]float64, 20), make([]float64, 20)
		for k := range a {
			a[k] = 10 * math.Exp(0.2*rng.NormFloat64())
			b[k] = 15 * math.Exp(0.2*rng.NormFloat64())
		}
		if MannWhitney(a, b).P < 0.05 {
			hits++
		}
	}
	if hits < 490 {
		t.Fatalf("detected the 1.5x shift in %d/500 trials", hits)
	}
}

func TestBootstrapCICoverage(t *testing.T) {
	// Lognormal samples, B is A scaled by 1.5, so the true ratio of medians is
	// exactly 1.5. A 95% percentile-bootstrap interval should contain it in
	// roughly 95% of independent experiments (percentile intervals for the
	// median at n=30 run slightly narrow, so accept 88-99%).
	rng := rand.New(rand.NewPCG(42, 4242))
	const trials, n, trueRatio = 300, 30, 1.5
	covered := 0
	for i := 0; i < trials; i++ {
		a, b := make([]float64, n), make([]float64, n)
		for k := range a {
			a[k] = math.Exp(0.5 * rng.NormFloat64())
			b[k] = trueRatio * math.Exp(0.5*rng.NormFloat64())
		}
		ci := BootstrapMedianRatio(a, b, 0.95, 500, uint64(i))
		if ci.Low > ci.Ratio || ci.Ratio > ci.High {
			t.Fatalf("point estimate %v outside its CI [%v, %v]", ci.Ratio, ci.Low, ci.High)
		}
		if ci.Low <= trueRatio && trueRatio <= ci.High {
			covered++
		}
	}
	rate := float64(covered) / trials
	t.Logf("95%% CI covered the true ratio in %.1f%% of %d experiments", rate*100, trials)
	if rate < 0.88 || rate > 0.99 {
		t.Fatalf("coverage %.3f, want about 0.95", rate)
	}
}

func TestBootstrapIdenticalContainsOne(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	for i := 0; i < 20; i++ {
		a := make([]float64, 15)
		for k := range a {
			a[k] = 1 + rng.Float64()
		}
		ci := BootstrapMedianRatio(a, a, 0.95, 1000, uint64(i))
		if ci.Ratio != 1 || ci.Low > 1 || ci.High < 1 {
			t.Fatalf("identical samples: %+v", ci)
		}
	}
}

func TestBootstrapEdgeCases(t *testing.T) {
	if (BootstrapMedianRatio(nil, []float64{1}, 0.95, 10, 1) != RatioCI{}) {
		t.Fatal("empty A must give a zero CI")
	}
	if (BootstrapMedianRatio([]float64{0, 0, 0}, []float64{1}, 0.95, 10, 1) != RatioCI{}) {
		t.Fatal("zero median A must give a zero CI")
	}
	// Defaults: iters <= 0 -> 2000, level out of (0,1) -> 0.95.
	a, b := []float64{1, 2, 3, 4, 5}, []float64{2, 4, 6, 8, 10}
	ci := BootstrapMedianRatio(a, b, 7, 0, 1)
	if ci.Level != 0.95 || ci.Ratio != 2 {
		t.Fatalf("defaults: %+v", ci)
	}
	// Same seed, same interval.
	if BootstrapMedianRatio(a, b, 0.9, 300, 5) != BootstrapMedianRatio(a, b, 0.9, 300, 5) {
		t.Fatal("bootstrap is not reproducible for a fixed seed")
	}
	// Even-length median and NaN for empty.
	if Median([]float64{4, 1, 3, 2}) != 2.5 || !math.IsNaN(Median(nil)) {
		t.Fatal("median")
	}
	// Resamples of A whose median is zero are skipped, not divided by.
	ci = BootstrapMedianRatio([]float64{0, 0, 1}, []float64{1, 1, 1}, 0.95, 200, 3)
	if math.IsInf(ci.High, 0) || math.IsNaN(ci.High) {
		t.Fatalf("zero-median resamples leaked: %+v", ci)
	}
}

func TestCompareVerdicts(t *testing.T) {
	a := []float64{10, 11, 10.5, 9.8, 10.2, 10.1, 9.9, 10.3}
	slower := make([]float64, len(a))
	faster := make([]float64, len(a))
	tiny := make([]float64, len(a))
	for i, v := range a {
		slower[i], faster[i], tiny[i] = v*1.3, v*0.7, v*1.02+0.0001*float64(i)
	}
	if v, _, _ := Compare(a, slower, 0.05, 0.05); v != VerdictBSlower {
		t.Errorf("1.3x slower: %s", v)
	}
	if v, _, _ := Compare(a, faster, 0.05, 0.05); v != VerdictBFaster {
		t.Errorf("0.7x: %s", v)
	}
	// A consistent 2% shift is "significant" but below minChange: not reported.
	if v, mw, _ := Compare(a, tiny, 0.05, 0.05); v != VerdictSame {
		t.Errorf("2%% shift with min-change 5%%: %s (p=%.4f)", v, mw.P)
	}
	if v, _, _ := Compare(a[:2], slower, 0.05, 0.05); v != VerdictTooFewNs {
		t.Errorf("n=2: %s", v)
	}
}

func TestCompareMinChangeBoundary(t *testing.T) {
	// Exactly +10% with min-change 10% is not "more than" 10%.
	a := []float64{9.7, 9.8, 9.9, 10.1, 10.2, 10.3}
	b := []float64{10.7, 10.8, 10.9, 11.1, 11.2, 11.3}
	if v, mw, ci := Compare(a, b, 0.05, 0.10); v != VerdictSame || mw.P >= 0.05 || ci.Ratio != 11.0/10 {
		t.Fatalf("exactly +10%%: %s p=%v ratio=%v", v, mw.P, ci.Ratio)
	}
	if v, _, _ := Compare(a, b, 0.05, 0.09); v != VerdictBSlower {
		t.Fatalf("+10%% with min-change 9%%: %s", v)
	}
}
