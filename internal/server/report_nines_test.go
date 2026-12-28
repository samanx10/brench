package server

import (
	"math"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func TestRptNines(t *testing.T) {
	tests := []struct {
		name string
		f    float64
		n    int64
		want float64
	}{
		{"zero", 0, 100, 0},
		{"median", 0.5, 100, 0.30103},
		{"p90", 0.9, 100, 1},
		{"p99", 0.99, 100, 2},
		{"p99.9", 0.999, 1000, 3},
		{"all of 1000", 1, 1000, 3},
		{"all of 1", 1, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rptNines(tt.f, tt.n); math.Abs(got-tt.want) > 1e-4 {
				t.Errorf("rptNines(%v, %d) = %v, want %v", tt.f, tt.n, got, tt.want)
			}
		})
	}
}

func TestRptNinesXMax(t *testing.T) {
	tests := []struct{ in, want float64 }{
		{0, 2}, {0.3, 2}, {2, 2}, {2.4, 3}, {3, 3}, {5.1, 6}, {9, 6},
	}
	for _, tt := range tests {
		if got := rptNinesXMax(tt.in); got != tt.want {
			t.Errorf("rptNinesXMax(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestRptNinesLogY(t *testing.T) {
	tests := []struct {
		lo, hi float64
		want   bool
	}{
		{1, 50, false}, {1, 100, false}, {1, 101, true}, {0.2, 2000, true}, {0, 10, false},
	}
	for _, tt := range tests {
		if got := rptNinesLogY(tt.lo, tt.hi); got != tt.want {
			t.Errorf("rptNinesLogY(%v, %v) = %v, want %v", tt.lo, tt.hi, got, tt.want)
		}
	}
}

func TestRptNinesSteps(t *testing.T) {
	b := []models.HistogramBucket{{LeMs: 1, Count: 0}, {LeMs: 2, Count: 900}, {LeMs: 5, Count: 90}, {LeMs: 8, Count: 0}, {LeMs: 40, Count: 10}}
	pts, xMax, lo, hi := rptNinesSteps(b)
	if len(pts) != 3 {
		t.Fatalf("points = %d, want 3 (empty buckets skipped)", len(pts))
	}
	if lo != 2 || hi != 40 {
		t.Errorf("lo, hi = %v, %v; want 2, 40", lo, hi)
	}
	// 900/1000 -> 1 nine, 990/1000 -> 2, 1000/1000 -> log10(1000) = 3
	for i, want := range []float64{1, 2, 3} {
		if math.Abs(pts[i].X-want) > 1e-9 {
			t.Errorf("point %d x = %v, want %v", i, pts[i].X, want)
		}
	}
	if xMax != 3 {
		t.Errorf("xMax = %v, want 3", xMax)
	}
	if p, _, _, _ := rptNinesSteps(nil); p != nil {
		t.Error("no buckets should give no points")
	}
}

func TestRptNinesSVG(t *testing.T) {
	lat := models.LatencyStats{P50: 2, P90: 2, P99: 5, P999: 40, Max: 40}
	tests := []struct {
		name    string
		buckets []models.HistogramBucket
		empty   bool
	}{
		{"empty", nil, true},
		{"all zero", []models.HistogramBucket{{LeMs: 1}, {LeMs: 2}}, true},
		{"one bucket", []models.HistogramBucket{{LeMs: 3, Count: 7}}, false},
		{"linear", []models.HistogramBucket{{LeMs: 2, Count: 900}, {LeMs: 5, Count: 90}, {LeMs: 40, Count: 10}}, false},
		{"log", []models.HistogramBucket{{LeMs: 0.5, Count: 9000}, {LeMs: 5, Count: 990}, {LeMs: 2000, Count: 10}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := string(rptNinesSVG(tt.buckets, lat))
			if tt.empty {
				if s != "" {
					t.Fatalf("want no chart, got %d bytes", len(s))
				}
				return
			}
			checkSVG(t, s)
			if strings.Count(s, "<svg") != 2 {
				t.Errorf("want a wide and a narrow variant")
			}
			if !strings.Contains(s, "99%") {
				t.Errorf("x axis should name 99%%")
			}
		})
	}
}

func checkSVG(t *testing.T, s string) {
	t.Helper()
	for _, bad := range []string{"NaN", "Inf", "<script", "http://", "https://"} {
		if strings.Contains(s, bad) {
			t.Errorf("svg contains %q", bad)
		}
	}
	if !strings.Contains(s, `role="img"`) || !strings.Contains(s, "aria-label=") {
		t.Error("svg needs role=img and an aria-label")
	}
}

func heatSamples(n int, dur float64) []models.Sample {
	out := make([]models.Sample, n)
	for i := range out {
		out[i] = models.Sample{T: dur * float64(i) / float64(n), LatencyMs: 1 + float64(i%97), Status: 200}
	}
	return out
}

func TestRptHeatGrid(t *testing.T) {
	tests := []struct {
		name     string
		samples  []models.Sample
		xMax     float64
		wantNil  bool
		wantCols int
		wantBin  float64
	}{
		{"none", nil, 30, true, 0, 0},
		{"too few", heatSamples(49, 30), 30, true, 0, 0},
		{"zero latency ignored", append(heatSamples(49, 30), models.Sample{T: 1, LatencyMs: 0}), 30, true, 0, 0},
		{"30 s", heatSamples(500, 30), 30, false, 30, 1},
		{"600 s merges seconds", heatSamples(2000, 600), 600, false, 120, 5},
		{"one latency", func() []models.Sample {
			s := heatSamples(60, 10)
			for i := range s {
				s[i].LatencyMs = 10
			}
			return s
		}(), 10, false, 10, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := rptHeatGrid(tt.samples, tt.xMax)
			if tt.wantNil {
				if g != nil {
					t.Fatal("want no grid")
				}
				if s, n, _ := rptHeatSVG(nil, tt.samples, tt.xMax); s != "" || n != 0 {
					t.Fatal("want no svg")
				}
				return
			}
			if g == nil {
				t.Fatal("want a grid")
			}
			if g.Cols != tt.wantCols || g.BinSec != tt.wantBin {
				t.Errorf("cols, bin = %d, %v; want %d, %v", g.Cols, g.BinSec, tt.wantCols, tt.wantBin)
			}
			if g.Rows != int((g.L1-g.L0)*rptHeatRowsPerDecade) || g.Rows < rptHeatRowsPerDecade {
				t.Errorf("rows = %d for %v..%v", g.Rows, g.L0, g.L1)
			}
			sum := 0
			for _, col := range g.Counts {
				for _, k := range col {
					sum += k
				}
			}
			if sum != g.N || g.N != len(tt.samples) {
				t.Errorf("cells hold %d, plotted %d, samples %d", sum, g.N, len(tt.samples))
			}
			s, n, _ := rptHeatSVG(nil, tt.samples, tt.xMax)
			if n != g.N {
				t.Errorf("rptHeatSVG n = %d, want %d", n, g.N)
			}
			checkSVG(t, string(s))
		})
	}
}
