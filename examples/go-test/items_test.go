package gotest

import (
	"testing"
	"time"

	"github.com/samanx10/brench/bench/brenchtest"
)

// go test ./examples/go-test -run Load -v
// go test -short skips nothing here: each run is cut to 1s.

func TestLoadListItems(t *testing.T) {
	s := &Store{items: []string{"a", "b", "c"}}
	res := brenchtest.Run(t, s.Handler(),
		brenchtest.Path("/items?limit=2"),
		brenchtest.Rate(200), // open loop: queueing in the handler counts
		brenchtest.Duration(2*time.Second),
		brenchtest.Check("status=200", "json=items"),
	)
	t.Log(res) // 400 requests in 2s, 200.0 req/s, p50 ..., p99 ..., 0 errors (0.00%)

	// Illustrative, not a budget: this test runs inside `go test ./...` on
	// shared CI runners, where a busy machine alone can push p99 past 100ms.
	// The bound catches a broken handler (a lock held, a sleep left in);
	// real latency budgets belong in a dedicated perf job on a quiet machine
	// (docs/guide/go-library.md#where-to-run-latency-budgets).
	brenchtest.AssertP99Below(t, res, time.Second)
	brenchtest.AssertNoErrors(t, res)
	brenchtest.AssertChecksPass(t, res)
}

func TestLoadCreateItem(t *testing.T) {
	s := &Store{}
	res := brenchtest.Run(t, s.Handler(),
		brenchtest.Path("/items"),
		brenchtest.Method("POST"),
		brenchtest.Header("Content-Type", "application/json"),
		brenchtest.Body(`{"name":"widget"}`),
		brenchtest.Concurrency(8), // closed loop: how fast can 8 clients go
		brenchtest.Requests(500),
		brenchtest.Check("status=201"),
	)
	brenchtest.RequireSLO(t, res, "errors<1%,checks>99%")
	// -short cuts the run to 1s, which may end it before 500 requests.
	if got := int64(len(s.items)); got != res.Succeeded {
		t.Fatalf("store has %d items after %d created", got, res.Succeeded)
	}
}
