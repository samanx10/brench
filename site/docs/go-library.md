# Go library and go test

brench is also a Go library. `github.com/samanx10/brench/bench` runs a load test from Go code, and `github.com/samanx10/brench/bench/brenchtest` puts a latency objective inside `go test`: serve a handler, send load, fail the test when p99 is too high. It is the same engine as the binary, so the numbers are the same: an HDR histogram over every request, open-loop latency measured from the intended send time, warmup left out.

```bash
go get github.com/samanx10/brench@latest
```

## A load test in go test

```go
package items

import (
	"testing"
	"time"

	"github.com/samanx10/brench/bench/brenchtest"
)

func TestLoadListItems(t *testing.T) {
	res := brenchtest.Run(t, NewServer().Handler(),
		brenchtest.Path("/items?limit=20"),
		brenchtest.Rate(300),                // 300 requests per second, open loop
		brenchtest.Duration(3*time.Second),
		brenchtest.Check("status=200", "json=items"),
	)
	t.Log(res) // 900 requests in 3s, 300.0 req/s, p50 1.2ms, p99 4.8ms, 0 errors (0.00%)

	brenchtest.AssertP99Below(t, res, 25*time.Millisecond)
	brenchtest.AssertNoErrors(t, res)
	brenchtest.AssertChecksPass(t, res)
}
```

`Run` takes an `http.Handler` (it starts an `httptest` server for the test and closes it at the end), an `*httptest.Server`, or a URL string. It fails the test at once when the run cannot start; a slow or failing run is returned for the assertions to judge.

When an assertion fails, the message has the numbers and a hint:

```text
--- FAIL: TestLoadListItems (3.09s)
    items_test.go:19: brench: p99 is 87.2ms, want below 25ms
          run:     900 requests in 3s, 300.0 req/s, open loop at 300 req/s (queueing counted), 0 errors
          latency: p50 5.59ms  p90 33.1ms  p99 87.2ms  p99.9 105.7ms  max 105.7ms
          hint: only 900 requests: the tail rests on a handful of them; run longer (brenchtest.Duration) for a steadier p99
          hint: set BRENCH_REPORT_DIR=DIR to keep the full JSON report of a failing test
```

Run the example package in this repo to see it work: `go test ./examples/go-test -v`. Its p99 bound is a generous 1 s on purpose: it runs inside the repository's `go test ./...`.

### Where to run latency budgets

A latency assertion inside an ordinary `go test ./...` shares the machine with every other package being built and tested, and CI runners are shared machines too: on a busy runner a trivial handler can show a p99 of 100 ms or more. Keep the assertions in a regular test run generous (they catch a broken handler: a lock held too long, a sleep left in), and put real budgets (`AssertP99Below(t, res, 25*time.Millisecond)`) in a dedicated perf job: a separate `go test -run Load ./perf/...` step, or a build tag, on a quiet or dedicated runner, run on its own (`-p 1`), compared over time with `BRENCH_REPORT_DIR` reports or `brench gate` for a before/after.

### Options

| Option | Default | Meaning |
|---|---|---|
| `Rate(n)` | off | Open loop: n requests per second on a fixed schedule. Latency counts from each request's intended send time, so queueing in the handler shows. **Use this for latency objectives.** |
| `Concurrency(n)` | 10 | Closed loop: n workers, each sends the next request when the previous one finishes. With `Rate`: the cap on requests in flight (default 1000). |
| `Duration(d)` | 2s | The measured window. brench measures whole seconds, so 1500ms runs 2s. |
| `Requests(n)` | off | End after n measured requests. With `Rate` the schedule sends exactly n. |
| `Warmup(d)` | 0 | Load first, left out of every number. |
| `Timeout(d)` | 10s | Per request, 1s to 60s. |
| `Method(m)`, `Header(k, v)`, `Body(s)` | GET | The request. URLs may use [templates](https://samanx10.github.io/brench/docs/config.md) such as `{{.RandInt}}`. |
| `Path(p)` | | Appended to the target URL: `"/items?limit=20"`. |
| `Check(specs...)` | | Response checks in `--check` form: `status=200`, `contains=ok`, `json=data.id`, `header=Content-Type~json`, `max-ms=50`. |
| `SLO(spec)` | | Evaluated with the run into `res.SLO`. |
| `TLS()` | | Serve a handler over HTTPS and trust its certificate. |
| `AllowPrivate()` | | Let a URL target be a private address (see below). |
| `SkipInShort()`, `FullInShort()` | | What `-short` does (see below). |
| `Steps(steps...)`, `Sequence()` | | A scenario: see [Scenarios](#scenarios). A step URL that starts with `/` is a path on the target. |
| `With(func(*bench.Options))` | | Set any `bench.Options` field directly. |

### Scenarios

`Steps` turn a run into a [scenario](https://samanx10.github.io/brench/docs/config.md#scenarios): each iteration sends one step picked by weight, or with `Sequence()` every step in order, so a value one step extracts reaches the next as `{{.Vars.NAME}}`:

```go
res := brenchtest.Run(t, api.Handler(), brenchtest.Requests(200), brenchtest.Sequence(),
	brenchtest.Steps(
		bench.Step{Name: "login", Method: "POST", URL: "/login", Body: `{"user":"demo"}`,
			Extract: map[string]string{"token": "data.token"}, Once: true},
		bench.Step{Name: "items", URL: "/items", Headers: map[string]string{"Authorization": "Bearer {{.Vars.token}}"}},
	))
for _, st := range res.Steps {
	t.Logf("%s: %d requests, p99 %v", st.Name, st.Requests, st.Latency.P99)
}
```

`bench.Step` has `Name`, `Method`, `URL`, `Headers`, `Body`, `Weight`, `Extract` (a JSON path, `header:NAME`, `cookie:NAME` or `regex:PATTERN`), `ThinkTime`, `Once` (a set-up step, once per virtual user) and `Checks`. `res.Steps` has each step's requests, failures, latency, status codes and errors. A `{{.Vars.NAME}}` that no step extracts stops the run before it starts, as in `brench run`.

### Run a brench.yaml

`brenchtest.RunFile` runs a config file the way `brench run -f FILE` does: environments, `vars`, `baseUrl`, `${env:NAME}`, `--env-file` values, duration strings, data files and file paths relative to the config, scenarios, checks and the SLO. Options override the file as the matching flags would:

```go
func TestCheckoutBudget(t *testing.T) {
	res := brenchtest.RunFile(t, "../brench.yaml", bench.FileOptions{Benchmark: "checkout", Env: "local"},
		brenchtest.Duration(5*time.Second))
	brenchtest.RequireSLO(t, res, "p99<300ms,errors<1%")
}
```

`bench.FileOptions` has `Env` (`-e`), `EnvFile` (`--env-file`), `Benchmark` (one of a project file's [named benchmarks](https://samanx10.github.io/brench/docs/config.md#several-named-runs-in-one-file), required for such a file), `Getenv` (where `${env:NAME}` values come from, default the process environment) and `NoWarmup`. As with `brench run -f`, a loopback or private target needs `allowPrivate: true` in the file or `AllowPrivate()`. Under `-short` the run lasts at most 1s and the file's warmup is dropped.

### Assertions

Each `Assert…` reports with `t.Errorf` (the test goes on) and returns whether it held. `RequireSLO` stops the test with `t.Fatalf`.

| Assertion | Fails when |
|---|---|
| `AssertP99Below(t, res, d)` | p99 is d or more. |
| `AssertLatencyBelow(t, res, "p95", d)` | The named statistic (p50, p90, p95, p99, p999, max, mean) is d or more. |
| `AssertErrorRateBelow(t, res, 1)` | 1% or more of the requests failed. The argument is a percentage. |
| `AssertNoErrors(t, res)` | Any request failed (network error, timeout, 4xx or 5xx). |
| `AssertRPSAtLeast(t, res, 900)` | The measured throughput is under 900 req/s. |
| `AssertChecksPass(t, res)` | Any response check failed, or the run had none. |
| `AssertSLO(t, res, spec)`, `RequireSLO(t, res, spec)` | Any check of an SLO in the [`--slo` syntax](https://samanx10.github.io/brench/docs/cli.md#brench-run) fails: `"p99<50ms,errors<0.1%,rps>=190,checks>99%"`. |

A check on a run with no requests fails: nothing was shown to be within the objective.

### -short, -run, -race and timeouts

- `go test -short` cuts each run to at most 1s with no warmup (an open-loop `Requests` count is capped at one second of the rate) and logs that it did. `SkipInShort()` skips the test instead; `FullInShort()` keeps the full run.
- `-run` works as for any test: a load test is a normal test function.
- `-race` slows Go code several times over, so a limit that holds in a normal build can fail under it. `brenchtest.RaceEnabled` is true in a race build: loosen the limit then. A failure message says so when it applies.
- The run ends a little before the `go test -timeout` deadline, so a hung handler fails the test with its numbers instead of a goroutine dump.

### Honest numbers in a test

The load generator and the handler share one process and one machine. That is fine for catching a regression or a handler that blocks, but it is not a capacity test: the numbers measure the machine as well as the handler. When brench's process was more than 85% busy, a failure message says so. Keep rates modest, prefer `Rate` over `Concurrency` for latency, and run longer when the tail matters (a p99 over 400 requests rests on four of them).

### Keep the report of a failing test

Set `BRENCH_REPORT_DIR` to a directory and every failing test that used `brenchtest.Run` writes the full JSON report there (`TestName-*.json`, the `brench run -o json` document). Open it with `brench report FILE`, or `brench report FILE --html report.html`. In CI, upload the directory as an artifact.

```bash
BRENCH_REPORT_DIR=$PWD/brench-reports go test ./...
```

### Compare two implementations

`brenchtest.Compare` runs the same load against two targets in interleaved rounds, like [`brench vs`](https://samanx10.github.io/brench/docs/compare.md), and tests each metric for a significant difference. A is the baseline, B the candidate:

```go
func TestNewCacheIsNotSlower(t *testing.T) {
	c := brenchtest.Compare(t, oldHandler(), newHandler(),
		brenchtest.Path("/items"), brenchtest.Rate(200), brenchtest.Labels("old", "new"))
	t.Log(c.Verdict) // new is 1.8x faster at p99 (95% CI 1.6x–2.0x, p = 0.002)
	brenchtest.AssertNoRegression(t, c, "p50", "p99")
}
```

The default is 6 rounds of 1s per side (12s in all); `-short` runs 4. `Rounds(n)` and `Round(d)` change it. Four rounds are the fewest that can reach p < 0.05, so a comparison with fewer can never find a difference.

## The bench package

`bench.Run` is the library form of `brench run`:

```go
res, err := bench.Run(ctx, bench.Options{
	URL:      "https://staging.example.com/items",
	Rate:     200,
	Duration: 30 * time.Second,
	Headers:  map[string]string{"Authorization": "Bearer " + token},
	SLO:      "p99<200ms,errors<1%",
})
if err != nil {
	return err
}
fmt.Println(res)              // 6000 requests in 30s, 200.0 req/s, p50 41ms, p99 120ms, 0 errors (0.00%)
fmt.Println(res.SLO.Pass)     // true
report, _ := res.JSON()       // the brench run -o json report
```

- **Options** mirror `brench run`: `URL`, `Method`, `Headers`, `Body`, `Duration`, `Requests`, `Warmup`, `Rate`, `Concurrency`, `Timeout`, `Checks`, `SLO`, `AllowPrivate`, `TLSConfig`, `Seed`, `Logger`, `Name`, and `Steps`, `Sequence`, `Cookies` for a [scenario](#scenarios). Only `URL` (or `Steps` with URLs) is required.
- **Config files.** `bench.LoadFile(path, bench.FileOptions{...})` returns Options that run a brench.yaml as `brench run -f` would (see [Run a brench.yaml](#run-a-brenchyaml)). Every field of the returned Options is zero; one you set overrides the file like the matching flag (`Rate` as `--rate`, `Duration` as `-d`, `Headers` as `-H`; `Checks` are added to the file's, `Steps` replace its scenario, `TLSConfig` replaces its `tls`). The file is checked by `LoadFile` and read again by `Run`. The safety limits are the library's defaults: `ALLOW_PRIVATE` and `MAX_*` in the environment are not read. `Compare` does not take a loaded file.
- **Result** has `Requests`, `Succeeded`, `Failed`, `ErrorRate` (percent), `Dropped`, `RPS`, `TargetRPS`, `Latency` (`Min`, `Mean`, `P50`, `P90`, `P95`, `P99`, `P999`, `Max` as `time.Duration`), `ServiceTime` (open loop), `CorrectedForCO`, `StatusCodes`, `Errors`, `Checks`, `Steps` (per scenario step), `SLO` and `ClientCPU`. `res.EvaluateSLO(spec)` checks another SLO after the run; `res.JSON()` / `res.WriteJSON(w)` give the full [report](https://samanx10.github.io/brench/docs/reference/report-schema.md), with secret headers, URL credentials and bodies redacted as in the binary's output.
- **Context.** Cancelling `ctx` stops the run: in-flight requests are aborted and `Run` returns the result so far (status `cancelled`) with `ctx.Err()`.
- **Errors.** A config that is not valid, or a target that is blocked, returns an error and a nil result. A run that breaks its SLO is not an error: read `res.SLO.Pass`.
- **Logs.** The engine's log lines are dropped unless you set `Options.Logger`.
- `bench.Compare(ctx, bench.CompareOptions{A, B, Load, Rounds, Round, ...})` is the library form of `brench vs`. `bench.ParseSLO(spec)` checks an SLO without running anything.

The package documentation, with runnable examples, is on [pkg.go.dev](https://pkg.go.dev/github.com/samanx10/brench/bench).

## Safety

The library keeps the binary's rules. Private, loopback and link-local targets are refused unless `Options.AllowPrivate` is set; the error says so. `brenchtest` sets it for the servers it starts and for literal loopback URLs (`127.0.0.1`, `[::1]`, `localhost`); any other private address needs `brenchtest.AllowPrivate()`. The binary's limits apply: at most 1000 workers, 10000 req/s and one hour per run. Only test systems you own or are allowed to test.

## Stability

`bench` and `bench/brenchtest` follow semantic versioning with the brench module. Within a major version, exported names are not removed or renamed and their meaning does not change; new fields, functions and options may be added (so build `bench.Options` with field names). `Result.JSON` is the report in [report-schema.md](https://samanx10.github.io/brench/docs/reference/report-schema.md) and follows its rule: additive within a `schemaVersion`. Everything under `internal/` can change at any time and is not part of the promise. The promise is checked: `bench/testdata/api.txt` lists every exported name, field and method of both packages, and `go test ./bench` fails when one is removed or changed (an addition is recorded with `go test ./bench -run TestAPI -update`).
