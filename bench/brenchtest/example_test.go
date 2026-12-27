package brenchtest_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/samanx10/brench/bench/brenchtest"
)

func itemsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[]}`))
	})
	return mux
}

// In a _test.go file: serve the handler, send 300 req/s for 2 seconds and
// check the latency objective. -short runs 1 second.
func ExampleRun() {
	_ = func(t *testing.T) { // func TestItemsLatency(t *testing.T)
		res := brenchtest.Run(t, itemsHandler(),
			brenchtest.Path("/items"),
			brenchtest.Rate(300),
			brenchtest.Duration(2*time.Second),
			brenchtest.Check("status=200", "json=items"),
		)
		limit := 25 * time.Millisecond
		if brenchtest.RaceEnabled {
			limit *= 4 // -race slows Go code several times over
		}
		brenchtest.AssertP99Below(t, res, limit)
		brenchtest.AssertNoErrors(t, res)
		brenchtest.AssertChecksPass(t, res)
	}
}

// One spec for several objectives, in the brench run --slo syntax.
func ExampleRequireSLO() {
	_ = func(t *testing.T) {
		res := brenchtest.Run(t, "http://127.0.0.1:8080/health", brenchtest.Rate(200))
		brenchtest.RequireSLO(t, res, "p99<50ms,errors<0.1%,rps>=190")
	}
}

// Compare the old and the new implementation of a handler in interleaved
// rounds and fail when the new one is significantly slower.
func ExampleCompare() {
	_ = func(t *testing.T) {
		oldH, newH := itemsHandler(), itemsHandler()
		c := brenchtest.Compare(t, oldH, newH, brenchtest.Path("/items"), brenchtest.Rate(200), brenchtest.Labels("old", "new"))
		t.Log(c.Verdict)
		brenchtest.AssertNoRegression(t, c, "p50", "p99")
	}
}
