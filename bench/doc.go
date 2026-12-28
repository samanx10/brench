// Package bench runs brench load tests from Go code.
//
// It is the same engine as the brench binary: an HDR histogram over every
// request, open-loop runs measured from the intended send time (corrected
// for coordinated omission), warmup left out of every number. The package is
// a small facade over that engine with its own types, so the engine can keep
// changing underneath it.
//
// A run against a service you own:
//
//	res, err := bench.Run(ctx, bench.Options{
//		URL:      "https://api.example.com/items",
//		Rate:     200,             // open loop: 200 requests per second
//		Duration: 10 * time.Second,
//		SLO:      "p99<50ms,errors<1%",
//	})
//	if err != nil {
//		return err
//	}
//	fmt.Println(res) // 2000 requests in 10s, 200.0 req/s, p50 4.1ms, p99 12.3ms, 0 errors (0.00%)
//	if !res.SLO.Pass {
//		...
//	}
//
// For go test, see the brenchtest sub-package: it starts an httptest server
// for an http.Handler, runs the load and fails the test with the numbers
// and a hint when an assertion does not hold.
//
// # Safety
//
// As with the binary, private, loopback and link-local addresses are refused
// unless Options.AllowPrivate is set: brench is for systems you own or are
// allowed to test. The binary's safety limits apply (at most 1000 workers,
// 10000 req/s and one hour per run).
//
// # Stability
//
// The exported API of bench and bench/brenchtest follows semantic
// versioning with the brench module: within a major version, exported
// names are not removed or renamed and their meaning does not change; new
// fields, functions and options may be added. Result.JSON is the report
// documented in docs/report-schema.md and follows that schema's own rule
// (additive within a schemaVersion). Packages under internal/ are not part
// of the promise. TestAPI checks the exported API against
// testdata/api.txt, so a removed or changed name fails go test.
package bench
