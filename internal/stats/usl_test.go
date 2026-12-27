package stats

import (
	"math"
	"testing"
)

func TestFitUSLRecoversParameters(t *testing.T) {
	cases := []struct {
		name               string
		lambda, sigma, kap float64
		ns                 []float64
		wantPeak           bool
	}{
		{"retrograde", 1000, 0.05, 0.001, []float64{1, 2, 4, 8, 16, 32, 48, 64}, true},
		{"amdahl only", 500, 0.1, 0, []float64{1, 2, 4, 8, 16, 32}, false},
		{"linear", 200, 0, 0, []float64{1, 2, 3, 4, 5, 6, 8}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			truth := USL{Lambda: tc.lambda, Sigma: tc.sigma, Kappa: tc.kap}
			var pts []USLPoint
			for _, n := range tc.ns {
				pts = append(pts, USLPoint{n, truth.Throughput(n)})
			}
			u, ok := FitUSL(pts)
			if !ok {
				t.Fatal("no fit")
			}
			if u.R2 < 0.999 {
				t.Fatalf("R2 = %v on exact data", u.R2)
			}
			if math.Abs(u.Lambda-tc.lambda)/tc.lambda > 0.02 || math.Abs(u.Sigma-tc.sigma) > 0.01 || math.Abs(u.Kappa-tc.kap) > 0.0002 {
				t.Fatalf("fit %+v, want λ %v σ %v κ %v", u, tc.lambda, tc.sigma, tc.kap)
			}
			if tc.wantPeak != (u.PeakN > 0) {
				t.Fatalf("peak %v, want peak %v", u.PeakN, tc.wantPeak)
			}
			if tc.wantPeak {
				want := math.Sqrt((1 - tc.sigma) / tc.kap)
				if math.Abs(u.PeakN-want)/want > 0.05 {
					t.Fatalf("peak N %v, want %v", u.PeakN, want)
				}
			}
			if u.MaxN != tc.ns[len(tc.ns)-1] || u.Points != len(tc.ns) {
				t.Fatalf("MaxN %v Points %d", u.MaxN, u.Points)
			}
		})
	}
}

func TestFitUSLRefuses(t *testing.T) {
	five := []USLPoint{{1, 10}, {2, 20}, {3, 30}, {4, 40}, {5, 50}}
	if _, ok := FitUSL(five); ok {
		t.Fatal("fit from 5 levels")
	}
	same := []USLPoint{{1, 10}, {1.01, 10}, {1.02, 10}, {1, 11}, {1.04, 10}, {1.05, 10}, {1.06, 10}}
	if _, ok := FitUSL(same); ok {
		t.Fatal("fit from levels that round together")
	}
	narrow := []USLPoint{{10, 100}, {11, 110}, {12, 120}, {13, 130}, {14, 140}, {15, 150}, {16, 160}}
	if _, ok := FitUSL(narrow); ok {
		t.Fatal("fit from a concurrency span under 2x")
	}
	bad := []USLPoint{{math.NaN(), 1}, {1, math.Inf(1)}, {-1, 2}, {0, 3}, {2, -1}, {3, 1}}
	if _, ok := FitUSL(bad); ok {
		t.Fatal("fit from invalid points")
	}
}

func TestFitUSLNoiseLowersR2(t *testing.T) {
	// Throughput that jumps around carries no scaling story: a poor fit.
	pts := []USLPoint{{1, 100}, {2, 30}, {4, 400}, {8, 50}, {16, 500}, {32, 20}, {64, 300}}
	u, ok := FitUSL(pts)
	if !ok {
		t.Fatal("no fit")
	}
	if u.R2 > 0.5 {
		t.Fatalf("R2 = %v on noise", u.R2)
	}
}

func TestFitUSLAveragesRepeatedLevels(t *testing.T) {
	truth := USL{Lambda: 100, Sigma: 0.02, Kappa: 0.0005}
	var pts []USLPoint
	for _, n := range []float64{1, 2, 4, 8, 16, 32, 64} {
		x := truth.Throughput(n)
		pts = append(pts, USLPoint{n, x * 0.9}, USLPoint{n, x * 1.1})
	}
	u, ok := FitUSL(pts)
	if !ok || u.Points != 7 || u.R2 < 0.999 {
		t.Fatalf("fit %+v ok %v", u, ok)
	}
}
