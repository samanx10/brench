# s17 round 2: engine (r2-engine)

Branch `s17/r2-engine`, cut from `sprint17` `c6feee3`, merged `sprint17` three times (`e537c60`, `fe83900`, then the r2-import merge). Windows 11, Go 1.27.5, shared loaded machine. Own binaries in `~/dev/brench-research/s17-r2-engine-bin/` with a scratch `APPDATA` there (the user's run history untouched); target on 127.0.0.1:20820, agents on 20822-20823; all stopped by PID.

## Fixed (one commit each, test first and kept)

| Commit | Bug | Proof before | After |
|---|---|---|---|
| `62690cf` fix(engine) | `--check json=PATH=` (and `equals: ""`) became an exists check: passed on any value. | `TestCheckEqualsEmpty`: `json=name=` parsed with no equals | `models.Check.Equals` is `*Text`: nil = no condition, set "" wants the empty string. Name `json name is ""`. |
| `893a85d` fix(engine) | A body over `MAX_RESPONSE_BODY_BYTES` was cut silently, so a json check on it failed with no reason; a check template failing at run time (`{{index .Vars.ids 5}}`) fell back to raw text, so a `notContains` passed. | `TestCheckOnCutBody` (cut 0), `TestCheckTemplateRunTimeError` (3 of 3 passed) | failed template fails the check; `checks[].cut` / `checks[].templateErrors` counted (h1, net/http, merged across agents, live); findings `check-cut`, `check-template`; `--once` prints the reason under the check (text and JSON `why`). |
| `cc48d0a` fix(engine) | `-n` runs stored only `durationSeconds` 3600 (the cap): history trend said "3600s" and compared `-n 5` with `-n 100000`. | `brench history trend` on the old binary: `closed loop, 1 worker, 3600s` | `test.config.requests` recorded by the engine (and the dist controller); `trend.Shape` and the gate's same-load check say `... 500 requests` (`gate.LengthText`). A JSON config carrying `requests` (a stored run sent again) runs that many; not a YAML key. |
| `8cbd4f4` fix(engine) | `vars` not filled into `websocket.message`/`expect` or `grpc.data`: sent as `{{.Vars.x}}`. | `TestVarsInProtocolPayloads` failed (`Message:{"join":"{{.Vars.room}}"}`) | filled when the file is loaded (`internal/cli/configdoc.go` fillVars); any other template there is refused at plan time (exit 2): `websocket.message holds a template ({{randInt 1 9}}): ...`. |
| `63d0f6e` fix(dist) | Distributed ramp: each agent ramped its own part, merged windows 26/74/100 vs 25/75/100. | `TestDistRampMatchesOneMachine` failed `[26 74 100]` | agents run interleaved slots of one ramped schedule (new capability `rampshare1`; an older agent gets the old per-agent split, `TestDistRampOlderAgentSplitsTheRate`). |
| `224508e` fix(insights) | Capacity model on an open-loop find sweep: one queue hiccup made it say "throughput peaks near 29 in flight at about 14,537 req/s" (never measured). | reproduced in `TestCapacityNeedsAMeasuredFallOff` | a peak needs a measured fall-off (2 levels past the best, 5% under) or a measured plateau (3 levels within 5%, spanning 1.5x); the ceiling title quotes the measured throughput. |
| `ba2a808` fix(insights) | `stall` called a queue growing at the target "The target stalled". | `TestTargetQueueIsNotAStall` | new finding `target-queue` when per-second p50 and in-flight rose together (>= 4 windows): "The target queued requests: ... as its queue grew", suggests a lower rate / brench find. |
| `b7c5efe` feat(engine) | h1 (like net/http) silently resends a replayable request whose reused connection failed after it was written: a 4% resetting server showed 0.18% errors. | `TestResentCounted` | `result.resent` (additive) counts those on the direct HTTP/1.1 path, merged across agents; finding `resent` (info, warning at >= 1%); reading-results documents the rule and that net/http paths are not counted. Also fixed a cp1252 em dash I had written into report-schema.md. |
| `e128b9a` fix(engine) | `-n` in a closed loop counted set-ups (once steps) toward n (36 iterations + 4 logins for -n 40); at a fixed rate set-ups were extra. | `TestCountExcludesSetUps` failed for both closed modes | both run n iterations, set-ups on top; documented in reading-results ("-n with set-up steps"). |
| `9015024` fix(engine) | An extract rule that found nothing (path missing in that response) left the variable unset, the next step sent `<no value>`, and the summary said nothing (integrator item from r2-import). | real run `ex.yaml` (extract `nope: data.missing`, next step `?t={{.Vars.nope}}`), `-n 20`: no warning | `steps[].extractMisses` per variable (h1 and net/http, merged across agents); finding `extract-missed`: `! An extract found nothing in 20 responses: requests using it got "<no value>"`. Decision: the dependent request is still sent and counted (skipping would change the load shape; weighted scenarios already defer steps whose values were never set). `TestExtractMissesCounted` (also proves 5 of 10 `/use` requests carried `<no value>`). |
| `d461693` fix(insights) | "scheduled requests were dropped" for a sequence scenario, where a slot is an iteration (rate-missed and omission verdict). | | "scheduled iterations". |

## Contract changes (all additive; docs/report-schema.md updated)

- `Check.Equals`: `Text` -> `*Text` (Go type only; JSON/YAML unchanged except that `equals: ""` now means the empty string).
- `CheckStat.cut`, `CheckStat.templateErrors` (parts of `fails`).
- `TestConfig.requests` (JSON only, `yaml:"-"`): the `-n` count.
- `FinalResult.resent`.
- `StepStats.extractMisses` (map variable -> count).
- dist: capability `rampshare1`; `Partial.resent` (loadtest export).
- New finding ids: `check-cut`, `check-template`, `target-queue`, `resent`, `extract-missed` (reading-results table).

## Real output (binary at the tip, scratch APPDATA)

```
$ MAX_RESPONSE_BODY_BYTES=16 brench run http://127.0.0.1:20820/json --check json=id --check status=200 -n 20 -c 1 --allow-loopback
  ✗ json id exists          0       20     0.00%
  ✓ status is 200          20        0   100.00%
    ! 20 check results failed on a cut body: the response was longer than
      MAX_RESPONSE_BODY_BYTES
$ ... --once
  check    FAIL  json id exists
           the body was longer than MAX_RESPONSE_BODY_BYTES (16 bytes): the check read only its first part

$ brench run http://127.0.0.1:20820/ --rate 100 --ramp 2s -d 3s --agents 127.0.0.1:20822,127.0.0.1:20823 ...
  agent 1  ...  share slot 1 of every 2 of a 100/s schedule ramped over 2s  ...  100 requests  completed
  agent 2  ...  share slot 2 of every 2 of a 100/s schedule ramped over 2s  ...  100 requests  completed
  windows [25, 75, 100], targetRps 66.67   (one machine: 25/75/100)

$ brench history trend http://127.0.0.1:20820/json   (after -n 5, -n 5, -n 500)
closed loop, 2 workers, 500 requests · 4 runs, 1 comparable
    1  ...  14.3 ms   other load: closed loop, 1 worker, 3600s      <- stored by the binary before cc48d0a
    2  ...  7.13 ms   other load: closed loop, 2 workers, 5 requests
    3  ...  4.25 ms   other load: closed loop, 2 workers, 5 requests
    4  ...  6.42 ms

$ brench run -f ws.yaml -n 20 -c 1     (vars {room: r1}, message {"join":"{{.Vars.room}}"}, expect "join":"r1")
brench: WebSocket echo ... completed, 20 messages ..., 100.00% ok
$ brench run -f ws2.yaml -n 5          (message "{{randInt 1 9}}")   exit 2
brench: websocket.message holds a template ({{randInt 1 9}}): WebSocket and gRPC payloads are sent as written, ...

$ brench run http://127.0.0.1:20820/ -n 50 --rate 100 --ramp 2s   (checked, right)
windows [25, 25], 1.414 s, requests 50 recorded, durationSeconds 2
```

## Checks

At `260adc8`: `go test ./... -count=1` 37 packages ok; WSL `-race` on loadtest, insights, dist, trend, gate, bench: all ok, 0 data races. At `ae0bd97` (after the extract fix and the last merge): `go test ./... -count=1` 37 packages ok; WSL `-race` on the same six packages ok, 0 data races.
`gofmt -l .` empty, `go vet ./...` ok, `golangci-lint run` 0 issues, `sitegen -check`, `mangen -check`, `schemagen -check` ok.

## Checked and found right

- `-n` at a rate with a ramp: 50 requests in 1.414 s (N(t) = 25 t²), windows 25/25.
- Shared poisson/burst arrivals already draw one schedule for shared agents (`one := shared || ...`), so a shared ramp with `--arrival` is consistent.
- `heatBand0`/`heat` (s17/web) untouched by my interval paths.

## Found, not fixed (other owners)

- web (`web/js/config.js:393`) "copy as CLI" of a stored `-n` run writes `-d 3600s`: should write `-n N` when `config.requests` is set (and the history list may show 3600 s). Web should also show `checks[].cut`/`templateErrors`, the `resent` count and the new finding ids (findings already render generically).
- `internal/server/report.go:553`: a cancelled `-n` run says "ran X of the planned 1 h"; use `config.requests`.
- CLI note `-n 50 at --rate 100: the schedule sends 50 requests in 1.414213562s` (unrounded duration).
- net/http-path retries (HTTP/2, proxy, `--max-conns`) cannot be counted (documented).
- `internal/importer/mcp.go` stale SSE comment (import owner).

## Integrator notes

- Touched outside my area, minimally: `internal/cli/configdoc.go` (Equals pointer; vars into ws/grpc payloads), `internal/cli/once.go` (print `Why`), `internal/cli/help_topics.go` (one line), `internal/importer/scriptchecks.go` (Equals pointer), `internal/trend/trend.go`, `internal/gate/gate.go` (`LengthText`), docs (config.md, distributed.md, find.md, reading-results.md, report-schema.md), site and man page regenerated.
- Likely conflicts: `docs/guide/reading-results.md` finding table, `docs/report-schema.md`, `internal/cli/configdoc.go`; regenerate `site/`, `packaging/` (sitegen, mangen) rather than hand-merge.
- Anyone constructing `models.Check{Equals: "x"}` must now pass a pointer.
