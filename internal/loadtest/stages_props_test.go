package loadtest

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Staged schedules at boundaries (rate-0 stages, nearly equal rates over
// an hour, steep drops): due times never go backwards or past the end, and
// countBefore agrees with at and with the closed-form slot count.
func TestStagedScheduleIsConsistentAtBoundaries(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	cases := [][]models.Stage{
		{{DurationSeconds: 3600, Rate: 10000}, {DurationSeconds: 3600, Rate: 10001}},
		{{DurationSeconds: 1, Rate: 1}, {DurationSeconds: 1, Rate: 0}, {DurationSeconds: 1, Rate: 3}},
		{{DurationSeconds: 60, Rate: 50000}, {DurationSeconds: 60, Rate: 0}},
	}
	for range 30 {
		var st []models.Stage
		for range 1 + rng.IntN(5) {
			st = append(st, models.Stage{DurationSeconds: 1 + rng.IntN(20), Rate: rng.IntN(3) * rng.IntN(5000)})
		}
		cases = append(cases, st)
	}
	for _, st := range cases {
		s := newStagedSchedule(st)
		var total float64
		var end time.Duration
		for _, g := range s.segs {
			total += g.slots
			end = g.start + g.dur
		}
		n := s.countBefore(end + time.Second)
		if want := int64(math.Ceil(total - 1e-9)); n != want && n != want+1 && n != want-1 {
			t.Errorf("%v: %d slots, closed form %.3f", st, n, total)
		}
		prev := time.Duration(-1)
		step := max(n/20000, 1)
		for k := int64(0); k < n; k += step {
			a := s.at(k)
			if a < prev || a > end {
				t.Fatalf("%v: at(%d)=%v after at(prev)=%v (end %v)", st, k, a, prev, end)
			}
			prev = a
			if c := s.countBefore(a); c > k {
				t.Fatalf("%v: countBefore(at(%d))=%d", st, k, c)
			}
		}
	}
}
