package bench_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/samanx10/brench/bench"
)

// A fixed number of requests from 4 closed-loop workers.
func ExampleRun() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()

	res, err := bench.Run(context.Background(), bench.Options{
		URL:          srv.URL,
		Requests:     200,
		Concurrency:  4,
		Checks:       []string{"status=200", "contains=ok"},
		AllowPrivate: true, // httptest listens on 127.0.0.1
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Requests, "requests,", res.Failed, "failed")
	fmt.Println("status 200:", res.StatusCodes[200])
	pct, _ := res.ChecksPassRate()
	fmt.Printf("checks passed: %.0f%%\n", pct)
	// Output:
	// 200 requests, 0 failed
	// status 200: 200
	// checks passed: 100%
}

// An open-loop run with an SLO: 100 requests on a schedule of 200 per
// second. Latency counts from each request's intended send time, so a
// slow handler's queueing shows up in the p99.
func ExampleRun_slo() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	res, err := bench.Run(context.Background(), bench.Options{
		URL:          srv.URL,
		Rate:         200,
		Requests:     100,
		SLO:          "p99<5s,errors<1%",
		AllowPrivate: true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("open loop:", res.CorrectedForCO, "| requests:", res.Requests)
	for _, c := range res.SLO.Checks {
		fmt.Println(c.Metric, c.Op, c.Threshold, c.Unit, "pass:", c.Pass)
	}
	// Output:
	// open loop: true | requests: 100
	// p99 < 5000 ms pass: true
	// error-rate < 1 % pass: true
}

// Cancelling the context ends a run early with the numbers so far.
func ExampleRun_cancel() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	res, err := bench.Run(ctx, bench.Options{URL: srv.URL, Duration: time.Minute, AllowPrivate: true})
	fmt.Println(res.Status, err != nil, res.Requests > 0)
	// Output:
	// cancelled true true
}

// Result.JSON is the brench run -o json report: save it, open it with
// brench report, or compare it with brench run --baseline.
func ExampleResult_JSON() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	res, err := bench.Run(context.Background(), bench.Options{URL: srv.URL, Requests: 10, AllowPrivate: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	b, _ := res.JSON()
	fmt.Println(len(b) > 0, b[0] == '{')
	// Output:
	// true true
}

// Compare two handlers in interleaved rounds: the verdict is tested for
// significance, not read off one run. (No Output line: a comparison takes
// 8 seconds and its p-values depend on the machine.)
func ExampleCompare() {
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
	}))
	defer b.Close()

	c, err := bench.Compare(context.Background(), bench.CompareOptions{
		A: a.URL, B: b.URL, LabelA: "main", LabelB: "branch",
		Load:   bench.Options{Rate: 50, AllowPrivate: true},
		Rounds: 4, Round: time.Second,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Verdict)
	for _, m := range c.Regressions() {
		fmt.Printf("branch is slower at %s: %.1f -> %.1f %s (p=%.3f)\n", m.Name, m.A, m.B, m.Unit, m.P)
	}
}

// A login step whose token the next step sends, in order on every
// iteration.
func ExampleOptions_steps() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			fmt.Fprint(w, `{"token":"abc"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer abc" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	res, err := bench.Run(context.Background(), bench.Options{
		Requests: 40, Concurrency: 2, AllowPrivate: true,
		Sequence: true,
		Steps: []bench.Step{
			{Name: "login", Method: "POST", URL: srv.URL + "/login", Extract: map[string]string{"token": "token"}},
			{Name: "items", URL: srv.URL + "/items", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, st := range res.Steps {
		fmt.Println(st.Name, "failed:", st.Failed)
	}
	// Output:
	// login failed: 0
	// items failed: 0
}

// Run one benchmark of a brench.yaml with its staging environment, at a
// different rate than the file says.
func ExampleLoadFile() {
	o, err := bench.LoadFile("brench.yaml", bench.FileOptions{Benchmark: "checkout", Env: "staging"})
	if err != nil {
		fmt.Println(err)
		return
	}
	o.Rate = 50 // as brench run checkout -e staging --rate 50
	res, err := bench.Run(context.Background(), o)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res)
}
