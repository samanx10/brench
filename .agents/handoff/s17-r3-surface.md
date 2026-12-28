# s17 round 3: surface (r3-surface)

Branch `s17/r3-surface`, cut from `sprint17` `adfd6f9`, with `sprint17` merged back at the end (`ae5dd48`; conflicts were in `internal/server/handlers.go`, where my `countDuration` sits next to `defaultMaxInFlight`, and in the `POST /api/tests` row of `docs/guide/web-ui.md`; `site/` was regenerated). Windows 11, Go 1.27.5. Binaries are in `brench-research\s17-r3-surface-bin\` and run with a scratch APPDATA/HOME, so the real history was never touched. Target: `scripts/target` on 127.0.0.1:20920. Servers: 20921 (the old binary), 20922 (this branch) and 20923 (no flags, for the local-targets switch). All of them were stopped by PID. Screenshots at 1440 and 375 px are in `brench-research\s17-shots\r3-surface\` (`before-*`, `after-*`, `hunt-*`). They were taken with headless Edge through playwright-core, because the Playwright MCP browser is shared.

## Fixed (one commit each, tests kept)

| Commit | Bug, as it showed | Now |
|---|---|---|
| 58a5c60 fix(web) | Copy CLI for a stored `-n` run wrote `brench run URL -c 2 -d 3600s` (seen in a real run). Run again filled the form without the count, so a closed `-n 200` run would run for up to an hour. | The form has a new optional **Stop after** field. The terminal line writes `-n N`, and writes `-d` only as a cap that was set (closed loop, under 3600). A form or API run with `requests` at a fixed rate gets the length its schedule needs on the server (`countDuration`, like `brench run -n --rate`). "Run for 60 seconds" clears the count. |
| 9f62550 fix(report) | HTML and web reports: `Measured 0.205 s of 3600 s planned` for a completed `-n 200` run. A cancelled one said `ran 3.577 s of the planned 3600 s`. A sequence scenario showed `Rate 50 req/s`, and the closed-loop suggestion was in req/s from the request throughput (3x for 3 steps). | Setup shows `Stop after 200 requests (-n)` (iterations in a sequence) and `Measured 0.205 s`. The cancelled banner reads `ran 3.577 s, before the planned 100,000 requests were done`. Rate and Throttle are in `iterations/s`. The fixed-rate suggestions (HTML Om.Suggest, web What next fixed/push/ease) start from `insights.RateThroughput` in iterations/s. |
| 6168ad1 fix(cli) | `note: -n 50 at --rate 100: the schedule sends 50 requests in 1.414213562s`. A 3-step sequence said `sends 60 requests` and `60 requests (at most 2 s)` while it sent 60 iterations (180 requests). | `... in 1.414s`. `sends 60 iterations in 1.2s` and `60 iterations (at most 2 s)`. The dry run says the same. WebSocket and gRPC use their own nouns (`countText`). |
| bc7b5e6 fix(report) | `--rate 100 --ramp 2s -d 3s` printed `fixed rate 66 req/s (open model)` in the header, Markdown and poster: the schedule's average, not the rate asked for. Stages printed `fixed rate 75 req/s`. | `fixed rate 100 req/s after a 2s ramp, 66 req/s on average (open model)` and `stages 2s:100,2s:100 (open model), 75 req/s on average`. The poster says `constant rate 100 req/s after a 2s ramp` or `stages up to ...`. |
| a6003f1 fix(engine) | `abort.go` built the check as `rps>10rps`, and `fmtAbortValue` wrote `5rps`. | `slo.CheckText` and `slo.ShowUnit`, so `rps>10 missed (5 req/s ...)`. This was latent: an `rps` check is judged only at the end, so it never aborts. Tested through `AbortReason`. |
| f708d38 feat(report) | `checks[].cut`, `checks[].templateErrors`, `steps[].extractMisses` and `resent` were only in the findings, which do not say which check, step or variable. | One shared sentence per item (`internal/render/notes.go`, mirrored in `web/js/results.js`, and a Go test checks that the JS and Go give the same text). It appears under the steps table, the checks table and the errors section in the terminal (yellow `!`), Markdown (`- ⚠️`, with `<no value>` escaped), JUnit (the check's failure text), HTML (`.cnote`) and the web report (`.cnotes`). |
| 368c351 fix(web) | Find showed iterations/s as `req/s` everywhere: list, header, live banner, readouts, chart axis and tooltip, steps hint. Copy CLI used its own private-host regex (`--allow-private` for 127.0.0.1, none for 0.0.0.0 or 100.64/10) and wrote a URL for a scenario search. | Find reads `result.rateUnit` everywhere. Copy CLI uses `privateFlag` (`--allow-loopback` for this machine) and writes `brench find -f brench.json` for a scenario. The refusal hint names the right flag. |
| b8b2350 fix(insights) | Two extract variables missing in the same 60 responses read `An extract found nothing in 120 responses`. | With several variables it reads `120 times (2 variables)`. One variable still says `in N responses`. The existing test that expected "23 responses" from 20 was asserting the bug and was corrected. |
| 9e43061 fix(web) | A closed `-n` run from the page showed `2 s of 1h`, a progress bar stuck near 0 and charts an hour wide. | `2 s · 196 of 400 requests` (`about N of M iterations` in a sequence), the bar follows the count, and the charts auto-scale (`countOf` in live.js). |
| b8f251e fix(web) | A refused `10.x` target was told to restart with `--allow-loopback (this machine) or --allow-private`, and its lead said "is on this machine or a private network". | A loopback target gets only `--allow-loopback`, a private one only `--allow-private`, and the lead says which it is. |
| 167f8c3 fix(web) | An until-confident comparison (demo target, max 10 rounds) said "Neither side won: no metric differed by more than run-to-run noise" above a table marking p50 significant (1.63x, p < 0.001). | `noWinnerHint`: "No winner on p99, the one metric --until-confident decides on. p50 differed significantly". A fixed-rounds comparison where each side won a metric says so. |
| d1918f9 fix(report) | Load changes: a paused segment, which sent 0 requests, showed `0%` errors in the web, HTML, terminal and Markdown reports. | Shows `n/a` (or `-`). |
| c9a1676 fix(web) | Find on a server whose page can allow local targets only said "restart brench serve"; the Run tab offers **Allow this machine**. | Find shows the same switch and starts the search again. Checked live on 20923. |
| f1a0592 chore | `golangci-lint` reported `slotWord` as unused at the base. sprint17 dropped it too, and the merge is clean. | |

## Behaviour changes (additive)
- Web form: new optional **Stop after** field. The API already took `requests`. At a fixed rate without stages, the server now sets `durationSeconds` from `requests`, and the duration the caller sent is replaced. In a closed loop, `durationSeconds` stays the cap.
- Report text: a ramped or staged header, the `-n` setup row and the cancelled banner, the extract-missed title with several variables, and the new note lines. The JSON contract is unchanged.

## Real output (this branch's binary)
```
$ brench run URL -n 50 --rate 100 --ramp 2s -q
note: -n 50 at --rate 100: the schedule sends 50 requests in 1.414s
$ brench run -f seq.yaml -n 60          # 3-step sequence, MAX_RESPONSE_BODY_BYTES=8
note: -n 60 at --rate 50: the schedule sends 60 iterations in 1.2s
  fixed rate 50 iterations/s (open model) · max 1,000 in flight
  60 iterations (at most 2 s) · Ctrl-C to stop
  Steps ...
      ! login: extract nope found nothing in 60 of 60 responses; requests
        using it sent "<no value>"
  Checks ...
      ! login: json id exists: of 60 failures, 60 read a body cut at
        MAX_RESPONSE_BODY_BYTES
      ! login: tmpl: of 60 failures, 60 failed because the check's template
        failed
$ brench run URL --rate 100 --ramp 2s -d 3s
          fixed rate 100 req/s after a 2s ramp, 66 req/s on average (open model)
$ brench report resent.json             # resent: 12 added to a real result
      ! 12 requests were sent twice: a kept-alive connection failed under
        them, so brench sent them again on a new one; only the second answer
        is counted
web copy CLI, stored runs: before `brench run URL -c 2 -d 3600s` / after `brench run URL -c 2 -n 200`
HTML setup: before `Measured 0.205 s of 3600 s planned` / after `Stop after 200 requests (-n) · Measured 0.205 s`
HTML cancelled -n: before `ran 3.577 s of the planned 3600 s` / after `ran 3.577 s, before the planned 100,000 requests were done`
HTML sequence: `Rate 50 iterations/s · Stop after 60 iterations (-n)`
Find (sequence via API): `start 20, max 40 iterations/s · Sustains 40 iterations/s · rate, iterations/s`
POST /api/tests {"requestsPerSecond":100,"durationSeconds":10,"requests":150} -> durationSeconds 2, 150 requests, completed
```

## Browser bug hunt (rounds 1-2 web features, 1440 and 375)
- Undo and trash: delete, then a toast with Undo that takes focus; a reload inside the window offers it again; Undo puts the row back. No console errors. Minor and not fixed: the reload toast names the run without its method ("http://..." against "GET http://...").
- Loopback switch: works on a run, and now on Find too (c9a1676). Advice wording fixed (b8f251e).
- Heatmap: exact bands, and paused seconds are empty columns. Correct at 375.
- Compare until-confident: progress shows "Round 2 of up to 10 · look 1 of up to 2", and the result shows "stopped at look 2 of 2" and "Run again with up to 20 rounds". Hint fixed (167f8c3).
- Live controls: up, then pause, then a rate set while paused, then resume, all recorded. Load changes table correct except the paused errors (d1918f9). A `-n` run shows no control row: the API returns 409 for a fixed load.
- Find: start, follow, stop and "stopped by you" all work.

## Checks
At the tip after the merge, these all pass:
- `gofmt -l .` is empty.
- `go vet ./...`.
- `golangci-lint run`, with 0 issues.
- `sitegen -check`, `mangen -check` and `schemagen -check`.
- `go test ./... -count=1`: 38 packages ok, `internal/cli` included (252 s).
- `internal/server`, rerun alone after the stub fix below.

`TestWebStepsSkippedColumn` failed once. It extracts `stepsMarkup` on its own, so the test's stub list gained `extractNotes` and `notesMarkup`.

Earlier, before the merge, one full run hung in `TestGateInterleavedRealRuns` for 73 min. That was during the session's API stall, with the machine starved or suspended. It passed in the post-merge run.

## Found, not fixed
- Find caveats (internal/find, CLI owner): a scenario search's "Confirm ... with `brench run URL --rate 40 -d 5m`" gives a URL command for a scenario.
- History web diff does not warn when A and B have different `-n` counts. The CLI trend and gate do.
- The run form's summary "2 workers · 400 then stop" is cut off with an ellipsis at 375 px. It is readable when the section is opened.

## Integrator notes
- Touched outside web and report, minimally: `internal/server/handlers.go` (`countDuration`), `internal/cli/runflags.go` (`fmtNeed`, `countText`), `progress.go`, `plan.go`, `report.go`, `markdown.go`, `outputs.go`, `internal/render/run.go` and the new `notes.go`, `internal/loadtest/abort.go`, `internal/insights/checks.go`, and docs (`web-ui.md`, `config.md`).
- In `internal/cli`, import `internal/render` as `share`: a test file declares `func render`.
