# Sprint 15 — trends (branch `s15/trends`, from `sprint14` `f1ef324`)

"Is my service getting slower?": run history read as per-target series, in the CLI, the web UI, the serve API and insights.

## Landed

| Commit | What |
|---|---|
| `a36407c`, `35c631c`, `82ac8b0` | `internal/trend` (new, pure): `Target` (protocol + method + URL, login and secret query values redacted; scenario = first step), `Shape` (`gate.LoadText` + duration + stages, the `--baseline` comparability words), `Groups`, `Select` (target as listed, bare URL with or without login, or `--name`), `Of`/`Build`: points oldest first, only the latest run's shape compared (others listed, named, never in steps), per-step change (fraction; pp for errors), direction past a 1% / 0.01 pp floor, `baseline.Compare` per step (status + Holm-adjusted p; `untested` below 5 windows), streak + since + reading. Never says significant unless the test did. |
| `ba264ee`, `1482dcc` (store.All), `87cc3ba` | `brench history trend [TARGET\|--name N] [--metric] [--last N] [-o text\|json\|csv\|md] [--store-path] [--no-color]`; no target = list targets (one target = picked). Store path: flag, `STORE_PATH`, `data/runs.json` if present, else the mcp default. Text: table + min..max sparkline + reading + notes; narrow layout under 64 columns; colours only via `colorFor` (NO_COLOR, TERM=dumb, non-TTY off). Goldens `internal/cli/testdata/history-trend-{plain,50}.txt`. `brench help trends` topic, `history` in main help, completions (`history trend`, `help trends`). |
| `45726fb` | `insights.Extra.History` + rule `trend` (`internal/insights/trend.go`): this run and the previous each worse (streak >= 2, `TrendMinSteps`) among the target's last 10 same-shape runs (`TrendWindow`); warning when the run's own step is significant, info otherwise (says "may be noise"/"within noise"). p99, p50, rps, errors; significant beats longer. |
| `c939aad` | Serve `GET /api/trends` (targets), `?target=\|name=&metric=&last=` (trend doc; 404/400), `GET /api/trends/compare?a=&b=` (BaselineComparison of b vs a, redacted). `s.withInsights` passes the history (results endpoint + WS final frame). |
| `9321a06` | Web: History > **Trends** chip (`web/js/trends.js` DOM, `web/js/trendmodel.js` pure). Target select, metric chips, last N; server reading banner; SVG chart (comparable line, red filled point + marker for significant worse steps, hollow dashed square = other load); points are focusable buttons (Enter/click opens the run); table with Compare checkboxes -> `/api/trends/compare` rendered by `report.js` `baselineMarkup` (now exported, with `opts`: title, column names, `noVerdict`), and "Show side by side" -> the existing A vs B panel. `views.css` trend block. |
| `b21a24f` | `.goreleaser.yaml` cask manpages list `man/brench-history.1` (mangen test). |
| `4dacd09` | Docs: `docs/guide/trends.md` (new), cli.md (`brench history`), web-ui.md (Trends + 3 API rows + insights note), reading-results.md (`trend` row), report-schema.md (Trend section, additive), guide README, llms.txt, sitegen page "Trends over time", mangen `brench-history.1` + topic; site and packaging regenerated. |

### Follow-ups (coordinator round 2)

| Commit | What |
|---|---|
| `34a7b38` | `server.RenderReportWith(w, fr, history)`: the HTML report of a stored run (`/api/tests/{id}/report.html`) reads the history; MCP `ExplainWith`: `run_benchmark`, `get_run` and `explain_result` findings read the MCP store (`Server.history()` via `withStore`). |
| `4f79783` | Trend finding names metrics in priority order p99 > p50 > rps > errors; a later metric wins only when its last step is significant and the earlier one's is not (documented in trends.md and reading-results.md). |
| `8eba5c4`, `4de3141` | `brench run --history FILE` (also `run --agents`): reads the history before the run (bad file = exit 2 before the load), adds the redacted result after it through `store.FileStore` (same format, lock and merge as serve; keeps 1000). The trend finding shows in the terminal report (`ReportOptions.History`), Markdown (`writeMarkdown(w, r, history)`), HTML (`server.RenderReportWith`), CI step summary and annotations (`App.runHist`). Refused by `vs` and `gate` (`runOnlyFlags`, `vsRefusedFlags`). `history trend --history FILE` (alias of `--store-path`) and `--dir DIR` (`-o json` results, `--save-baseline`/gate baselines, history files; others skipped with a note; ids deduplicated). |
| `a378e45` | Web deep link `#history/trends?target=&metric=&last=` (`parseTrendsHash`/`trendsHash` in trendmodel.js): opens History on Trends, a bare URL target maps to its group, the address follows target/metric/last (`replaceState`), leaving the chip or the tab drops it. Search box hidden on the Trends chip. |
| `49b04df` | Action `history` input: adds `--history FILE` to run/ws/grpc/curl (refused for vs/gate), appends `brench history trend --history FILE -o md` to the job summary. Caching is the user's (recipe in ci.md). Not run on a real runner; `bash -n` only, shellcheck not run. |
| `5c70e7d` | Docs: ci.md "Trends across CI runs" (actions/cache restore by prefix, save on main, the action input, `--dir` for artifacts), cli.md `--history` and `--dir`, trends.md, web-ui.md (deep link), reading-results.md; man pages, completions and site regenerated. |

Full suite, round 2 (Windows, 8 CPUs, other workstreams running at the same time): run on `5c70e7d` failed `TestHelpExamplesParse` (the history help had folded `--store-path` into `--history`'s description; fixed in `1827d8f`, which also restores it in the completions); run on `1827d8f` failed only `internal/compare` `TestVsRealIdenticalTargetsNoDifference` (identical targets judged 1.31x apart at p50, p = 0.029; that package is untouched here, and 3 reruns of the test passed); a third full run on `1827d8f`: **30 ok, exit 0**. gofmt, `go vet ./...`, golangci-lint (0 issues), `sitegen -check` and `mangen -check` clean.

Tests added: `internal/cli/history_run_test.go` (run --history twice: file redacted (no login, no header token), seeded worsening history -> `p99 has risen 2 runs in a row ... may be noise` in `--md`, 3 runs after, `history trend --history` streak 2; vs refuses it; a non-history file is exit 2; `--dir` with -o json files, a non-brench JSON skipped, a duplicate counted once, `--dir` + `--history` refused), `TestTrendFindingPrefersP99`, `TestHTMLReportCarriesTheTrendFinding`, `internal/mcp/trend_test.go` (get_run + explain_result), `TestWebTrendsHash`. Smoke: three real `brench run --history` runs against the delay target at 5/10/20 ms: the third run's Markdown has the trend finding (p50 named: its step significant, p99's within noise, as documented). Browser: deep link opened History > Trends with Throughput and last 10, search hidden, hash follows and is dropped on Runs and on the Run tab, 0 console errors (`deeplink-1440.png`).

### Round 3

- `history trend --latest`: the target of the newest completed run. The action's summary step runs `brench history trend --history FILE --latest -o md` (only when brench exited 0 or 1), so it trends the target the step just ran instead of listing targets.
- `brench report FILE --history FILE`: the terminal summary, `--html` (`server.RenderReportWith`) and `--md` of a run include its trend finding; a comparison or LLM result refuses the flag.
- Tests: `TestHistoryTrendLatest`, `TestReportWithHistory` (HTML, Markdown, terminal; none without `--history`); cli package (history/report/help/completion subsets) ok, root package `-run 'Action|Workflow'` ok, `scripts/mangen` and `scripts/sitegen` ok, `mangen -check`/`sitegen -check` clean. No shared code touched, so no full suite this round.
- shellcheck (`koalaman/shellcheck:stable`, existing image) on `scripts/action/run.sh`, `scripts/action/install.sh`, `scripts/install.sh`: clean. actionlint on `.github/workflows`: clean (actionlint does not lint the composite `action.yml`; `action_test.go` does).
- Docs: cli.md (`report --history`, `--latest`), trends.md, ci.md (recipe uses `--latest`), action.yml input description; man pages, completions and site regenerated.

## Tests

- New: `internal/trend/trend_test.go` (streak + significant step, untested never significant, other shapes, one run, rps/p50 directions, errors in pp, groups/select/redaction/--last), `internal/cli/cmd_history_test.go` (goldens at default and 50 columns with no line over 50, json/csv/md, target list, STORE_PATH, errors), `internal/insights/trend_test.go`, `internal/server/api_trends_test.go` (API, redaction, 404/400, results carry the finding), `internal/server/webtrends_test.go` (node: trendmodel texts == Go `ValueText/ChangeText/TestText`, slowdown marks == status worse, path through comparable points only, points inside the box, ticks). No wall-clock assertions.
- gofmt clean, `go vet ./...` clean (windows; linux for touched packages), golangci-lint 0 issues, `sitegen -check` 54 pages ok, `mangen -check` clean. One full `go test ./... -count=1` (Windows, on `4dacd09`): 29 ok, 1 FAIL `scripts/mangen` `TestGeneratedUpToDate` (`.goreleaser.yaml` cask manpages lacked `man/brench-history.1`); fixed in the next commit, `go test ./scripts/mangen` then ok. The full suite was not rerun.
- Browser (Playwright, serve on 127.0.0.1:20020, a delay target on 20021, 9 real runs incl. one 16-worker run): screenshots in `scratchpad\s15-trends\` (`trends-1440-light.png` (pre tick-format fix), `trends-compare-1440-light.png`, `trends-1440-dark-rps.png`, `trends-375-dark.png`, `trends-375-dark-chart.png`, `trends-375-light.png`, `run-trend-finding-1440-dark.png`). No horizontal overflow at 375 (scrollWidth 360). Console: 0 errors.

## Surprises

- On Windows, short sleeps make per-second p99 very noisy: a +107% p99 step on 6 s runs tested as noise (p = 1.0). That is the honest answer; the docs say medium confidence and point at `gate --baseline-target`.
- Python text-mode writes on Windows produce CRLF; `.gitattributes` normalises on commit, but gofmt and a regex-based web test (`TestWebPerSecondWorkersLegend`) failed on the working copy until converted.

## Left / open

- Round 1's open items (HTML report/MCP history, CLI history, metric choice, deep link, search box) are done above.
- POST `/api/insights` reads the body alone (documented). `--latest` follows the newest *completed* run: after a failed CI run the summary trend is skipped.
- Every `/api/tests/{id}/results` and report read copies the whole store (up to 1000 runs) for the trend rule: fine at that size, not measured.
- Files outside the workstream's usual ownership touched minimally: `internal/store/store.go` (`All`), `internal/server/*` (new routes, `withInsights` a method, `RenderReportWith` in `report.go`/`report_insights.go`), `internal/mcp` (`ExplainWith`, `history()`), `docs/report-schema.md` (additive Trend section), `.goreleaser.yaml`, `action.yml`, `scripts/action/run.sh`.
