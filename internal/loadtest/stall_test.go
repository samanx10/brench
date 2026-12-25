package loadtest

import (
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestServiceStalled(t *testing.T) {
	for _, tc := range []struct {
		st   *models.LatencyStats
		want bool
	}{
		{nil, false},
		{&models.LatencyStats{P50: 0, P99: 500}, false},
		{&models.LatencyStats{P50: 0.5, P99: 483}, true},  // a real stall
		{&models.LatencyStats{P50: 0.1, P99: 0.9}, false}, // 9x but under 1 ms above p50
		{&models.LatencyStats{P50: 10, P99: 49}, false},   // 4.9x
		{&models.LatencyStats{P50: 10, P99: 51}, true},
	} {
		if got := ServiceStalled(tc.st); got != tc.want {
			t.Errorf("%+v: got %v", tc.st, got)
		}
		if tc.st != nil {
			ms := func(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }
			if got := serviceStalledDur(ms(tc.st.P99), ms(tc.st.P50)); got != tc.want {
				t.Errorf("duration form %+v: got %v", tc.st, got)
			}
		}
	}
}
