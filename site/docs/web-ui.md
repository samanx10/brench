# Web UI and HTTP API

`brench serve` starts a local dashboard and a small JSON API. Everything is embedded in the binary and makes no external requests.

## Start it

```bash
brench serve                              # http://127.0.0.1:8080
brench serve --port 9000 --allow-private  # also allow targets on your own machine
```

Open the printed address in a browser. Press Ctrl-C to stop; brench shuts down gracefully within `--shutdown-timeout` (10 s by default). Every serve flag and its environment variable is in the [CLI reference](https://samanx10.github.io/brench/docs/cli.md#brench-serve).

Run history is the file `brench run` and `brench mcp` share (see [the run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history)): `STORE_PATH`, else `data/runs.json` in the folder you started brench from when that file exists (the old default, with a note), else `<user config dir>/brench/runs.json`. So CLI runs appear under History, without a restart. `brench serve` prints the file it uses. `brench serve --open` opens the UI in your browser. Pass `--store-path ""` to keep history in memory only. An empty `STORE_PATH` variable does not do this; it falls back to the default. At most `--max-history` runs (1000) are kept.

## First run

With no run yet, the right side is a three-step guide:

1. **Choose a target.** Type a URL, paste a curl command, or press **Use the demo target**. The demo target is a tiny JSON endpoint built into `brench serve` at `/demo` (`?ms=` adds latency, `?jitter=` random latency on top, `?fail=` answers that percent with 503, `?bytes=` sets the body size; all capped). It runs on your machine, so it needs local targets allowed: on a default `brench serve` the guide offers **Allow local targets** instead of the button (see [Local targets](#local-targets)). It shares the CPU with the load generator, so its reports carry a caveat: it is for learning the UI, not a measurement.
2. **Pick what you want to learn.** Presets set the load section only: *Quick check* (10 s at 20/s), *Steady load* (30 s at 100/s), *Find the limit* (50 clients, no throttle, 20 s) and *Ramp up* (stages `20s:200,20s:200`: 0 to 200/s over 20 s, then 20 s at 200/s). The load section also has a **Stages** field (fixed rate, the `--stages` syntax) and the gates section an **SLO** field (the `--slo` syntax, e.g. `p99<200ms,error-rate<1%`). *Compare two URLs* opens the Compare tab.
3. **Press Start** (or <kbd>R</kbd>). The live view, or the reason the run did not start, scrolls into view and takes the focus, however far down the form you were.

A fresh form is a quick first run: 10 s at 20 req/s after a 2 s warmup, no headers. Typing a JSON body (one that starts with `{` or `[`) adds `Content-Type: application/json` for you, and clearing the body takes that row away again unless you changed it; other bodies get no guess, so add the header that fits. *Max in-flight* shows the cap brench picks when it is empty (`auto: 20`, about one second of the rate, 10 to 1,000).

The form lives in the address: as you edit, the page's URL gets `?config=` (the format of **Copy config link**), so a reload, a bookmark or a link opens the same setup, and `?view=compare|llm|history` keeps the open tab. Secrets stay out of the address: credential headers (Authorization, Cookie, API keys, tokens), URL logins and secret query values are written as `[redacted]`, and test data rows and an inline CA are left out. The whole form, secrets included, is also kept for the browser tab (sessionStorage), so a reload of the same tab gets them back; a new tab or a shared link asks for them again.

### Local targets

`brench serve` blocks local and private addresses (localhost, 127.0.0.1, 10.x, 192.168.x, ...) unless it was started with `--allow-private`. When only this machine can reach the server, the page can turn local targets on itself: **Allow local targets** in the first-run guide, in the "did not start" message of a local target, or in the command palette. That is the switch `--allow-private` sets, and it lasts until the server stops; **Block local targets again** (palette) turns it off. The page offers the switch only when all of these hold, and the server checks them again on every request (`POST /api/local-targets`):

- the server listens on a loopback address (the default `127.0.0.1`);
- no `--allowed-hosts` and no `--cors` (both let other machines or sites reach the API);
- the request comes straight from this machine (a loopback peer, no `X-Forwarded-For`), from the page's own origin.

Anywhere else (`--host 0.0.0.0`, behind a proxy) the page shows the exact command instead, with a copy button, for example `brench serve --allow-private --port 9000`, and why the switch is not offered. A server started with `--allow-private` keeps it; the page cannot turn it off. `brench serve` prints a one-line reminder at start when local targets are blocked.

Every field in the forms has a small **?** button: what the field means and a sensible first value. Screen readers hear the same note as the field's description (the control names the key in `aria-keyshortcuts`). The **?** buttons are not tab stops, so <kbd>Tab</kbd> goes from field to field; from inside a field, <kbd>Ctrl</kbd>+<kbd>/</kbd> (<kbd>⌘</kbd>+<kbd>/</kbd> on a Mac) shows or hides its note and <kbd>Esc</kbd> closes it and stays in the field.

## Run view: configure a run

The left panel holds the run config, in folding sections. Each section shows a one-line summary when it is closed.

- **Target.** A protocol switch (*HTTP*, *WebSocket*, *gRPC*), an optional name, then the fields for that protocol:
  - *HTTP*: method, URL, headers and body. Bodies accept `{{.RandInt}}`, and `{{.Vars.name}}` inside scenarios.
  - *WebSocket*: a `ws://` or `wss://` URL, headers (sent on the upgrade request), the mode (*echo*, *connect* or *subscribe*), the message with a text/binary toggle, and an optional *expect* text every reply must contain. In echo mode with a fixed rate, *Rate per connection* sets the rate to that many messages per second on each connection (rate = per-connection rate × max in-flight, 10 connections if empty), like `--rate-per-conn`. Subscribe mode has no rate (the server sets the pace), so the form switches to *Concurrency*: the number of workers is the number of connections.
  - *gRPC*: the target as `host:port`, the method as `package.Service/Method`, the request as protobuf JSON, metadata rows, and *Plaintext* (h2c) or *Skip certificate checks* (one or the other). **Discover** asks the server for its methods by reflection (`POST /api/grpc/methods`, with the metadata rows) and fills the data box with a template of the method's request type: every field at its zero value, under its JSON name. Each method is listed with its kind (unary, server, client or bidi streaming). Streaming methods take two optional fields, shown for the kinds that use them: *Stream messages* (client streaming: messages per call, default 10; server streaming: stop after N; bidi: reopen the stream after N round trips) and *Stream rate* (client streaming: messages per second inside a call; bidi: round trips per second on each stream, which needs Concurrency with throttle 0 and gives a fixed schedule of rate × workers). They are `--stream-messages` and `--stream-rate` on the CLI line.

  The form checks the same rules as the API before it sends anything (URL scheme, echo needs a message, method shape, JSON data, plaintext and insecure together), and the *Same run from a terminal* line becomes `brench ws …` or `brench grpc …`. Scenarios are HTTP only, so the Scenario section is hidden for the other two.
- **Load model.** *Fixed rate* (open model, like real users) with a rate and a max in-flight limit, or *Concurrency* (closed model, N clients) with workers and an optional throttle. Then duration, warmup, ramp-up and timeout. Each field has a one-line hint.
- **Scenario.** Turn on a multi-step scenario in *sequence* or *weighted* mode. Each step has a name, extract rows and a think time (sequence) or a weight (weighted).
- **Test data.** Paste CSV rows with a header row (up to 10,000 rows and 1 MiB); each iteration takes one and `{{.Data.column}}` in the URL, headers or body becomes its value. *Order* is sequential, random, unique (each row once, then the run ends) or per worker; *When rows run out* starts over or ends the run; *Columns to keep* names columns whose values may be stored. History keeps only the row count and column names, so *Run again* asks you to paste the rows again. Data files stay on the command line (`brench run --data FILE`): the API refuses `data.file`. *Copy CLI* points at the config file for inline rows.
- **Checks.** One response check per line, as `brench run --check KEY=VALUE` takes them (`status=2xx`, `json=data.id`, `json=data.ok=true`, `contains=welcome`, `header=Content-Type~json`, `max-ms=500`), or a JSON object for more options (`{"name":"has id","json":"data.id"}`). The report shows each check's passes and fails; a failed check is not a failed request, so add `checks>99%` to the SLO to fail the run on them. *Copy CLI* emits `--check` flags.
- **Pass / fail gates.** Max p95, p99, p99.9 and average latency, max error rate, min throughput, min success rate and (HTTP) allowed status codes, comma-separated. Leave a gate empty to skip it.
- **Scenario extras.** *Keep cookies per virtual user* (`scenario.cookies`), headers per step, and extract sources: a JSON path, `header:NAME`, `cookie:NAME` or `regex:PATTERN`.
- **Advanced.** *Arrivals* (fixed rate, HTTP: uniform, Poisson or bursts of *Burst size*, the `arrival` config key and `--arrival`), *Send trace context* (`trace`, `--trace`) with an optional *Trace link* (`traceUrl`, `--trace-url`; [Tracing](https://samanx10.github.io/brench/docs/tracing.md)), *New connections per second* (`maxDialsPerSec`), then **TLS & connection**: *Skip certificate checks* (`-k`; a warning explains what it gives up), *TLS server name* (SNI), *Minimum TLS*, *HTTP version* (auto, 1.1 only, 2 only), *Connect timeout*, *Proxy*, *Max connections per host* and *Reuse connections* (keep-alive). Proxy and the last two are hidden for WebSocket and gRPC, which do not use them. These are the `tls`, `http` and `connection` options the API takes from a remote caller (Ctrl+/ in a field explains it). A private CA goes to the API inline as `tls.caPem` (a CA file is read only by the CLI, `--cacert`); a client certificate is refused there and stays on the CLI (`--cert`), because a key must not travel. A proxy URL is taken: unless the server allows private targets, brench resolves each target itself, refuses private addresses and gives the proxy only the checked IP (see [connection.proxy](https://samanx10.github.io/brench/docs/config.md#tls-and-connections)); `env` (the server's own proxy variables) is refused. A saved run hides the proxy's login, so Run again asks for it. A rerun from history keeps saved `resolve` and `connectTo` values the form has no field for. History does not keep an inline CA: a saved run shows `tls.caPem` as `[redacted: N bytes, sha256 ...]` (its size and a fingerprint), so Run again stops and asks for the CA (Copy CLI and add `--cacert FILE`, or send `tls.caPem` through the API); the API refuses that placeholder with the same message.
- **gRPC connections.** How many HTTP/2 connections the workers share (1 to 64, `--connections`).
- **Saved setups.** Save the config under a name, load it or delete it later (kept in the browser and on the server, `/api/profiles`: `profiles.json` next to the `--store-path` file, memory only without one, at most 200 setups of up to 1 MiB each and 8 MiB together; the server refuses more with `409`). When the server refuses a setup (a limit is reached, the name is missing or too long) the page shows its reason and keeps nothing; only when the server cannot be reached is a setup kept in the browser alone, and the page says so. *Copy config link* puts the whole config in a URL; *Download config file* saves it as `brench.json` for `brench run -f brench.json`. Both hold headers, so share them only with people who may see them.

The *Same run from a terminal* line repeats the setup exactly: stages become `--stages`, the SLO field and every gate except *Allowed status codes* become `--slo` checks with the same meaning (`p99<=300ms`, `error-rate<=1%`, ...). A scenario or a status-code gate has no `brench run` flag, so for those setups the line is `brench run -f brench.json` and a **Config file** button saves that file; it holds exactly the fields the API takes and loads with the CLI's strict config reader. The TLS & connection fields become `-k`, `--sni`, `--tls-min`, `--http1`/`--http2`, `--connect-timeout`, `--max-conns` and `--disable-keepalive`; a setup with an inline CA uses the config file. The report's **CSV** button downloads `GET /api/tests/{id}/csv` (and **Steps CSV** for scenario runs): the same columns as `brench run --csv`.

The **Compare** tab's form has the same protocol switch: both sides get the same WebSocket or gRPC settings, and each side's URL is checked for its protocol (Discover uses side A's target). Its *Advanced* section adds the HTTP method, headers (one `Name: value` per line, metadata for gRPC), body, timeout, the significance level (*alpha*, default 0.05) and the smallest change that counts as a win (default 5%). **Try it on the demo target** fills both sides with the built-in demo target (5 ms against 10 ms, five 3-second rounds; fewer than four rounds a side can never reach significance), so you can see a verdict in about half a minute. While a comparison runs, the page shows the round and the side being measured (*Warming up A (not counted)…* during a side's warmup), a progress bar and **Stop**. A finished comparison has **Open report** and the same **Share or download** menu as a run: the HTML report as a file (the verdict, every metric with its CI and p, the rounds as a chart and a table, the setup), Copy Markdown, the share images, the JSON, a CSV with one row per metric and a rounds CSV with one row per round of each side (the same files as `brench vs --html`, `-o csv` and `-o csv:rounds`), and a **What next** list: run again with more rounds when there was no clear winner, run again to confirm one, or load-test one side on its own in the Run tab. Each fills a form and leaves Start to you. Under the form, *Same comparison from a terminal* is the matching `brench vs` command for HTTP; `brench vs` has no WebSocket or gRPC flags, so those comparisons run from the page or `POST /api/compare`.

**Import curl** in the top bar fills the form from a curl command. It reads the URL, `-X`, `-H` and `-d`/`--data`. Nothing is sent until you press **Start run**.

## Run view: live and final report

While a run is going, a line under the progress bar says in plain English how it is going, for example *Running at 1,000 req/s as planned; 99% of requests under 12.0 ms; no errors so far*, or *Falling behind: 640 of 1,000 req/s completed and the backlog is growing; the target may be saturated*. The server writes it (`insights.LiveStatus`, the same rules as the terminal dashboard's hint) and sends it in each live WebSocket frame as `live`; it changes at most once per closed second, and a screen reader hears it when its meaning changes (a new problem, or back to normal), not every second. Errors come first, then a growing backlog (completions under 90% of the target while the charts trail the clock by 3 s or more), then a missed rate or climbing latency. WebSocket and gRPC runs get the same line in their own words (*Running at 100 calls/s as planned; 99% of calls under 37.1 ms; no errors so far*). Distributed runs (`brench run --agents`) start from the terminal only; their dashboard shows a one-line hint when the same rules find a problem.

Below it, the live per-second charts:

- requests per second, with the target rate and dropped requests;
- p50, p95, p99 and max latency for each second;
- failed requests per second, with requests in flight.

**Live controls.** Every run started from the page can be changed while it runs: a control row appears under the progress bar. A rate run has the rate with **−** / **+** (10% a press) and **Set rate**; a closed-loop run has the active workers with **−** / **+** and **Set workers** (1 to the run's workers); both have **Pause** / **Resume** and **Stop**. The status pill says *paused* while paused. Each change starts a new segment: the result carries `controls` and `segments`, and the report (in the page and in **Open report**) shows them in a "Load changes" table, one row per load with its own requests, req/s, errors and percentiles. The page sends `POST /api/tests/{id}/control` (see the API table below); a 404 (the run is over) or 409 (not for this run now, such as during warmup or on a fixed load) is shown as a plain sentence. Against a server without controls, Stop stays in the run bar as before.

Each point is one independent second, never a running average. Charts count a second by when its requests were due, so in a fixed-rate run the throughput line stays at the target even while a stalled target queues them. The *Completed* tile above the charts counts requests as they finish over the last second instead, the way the terminal dashboard does: it reads below the target during a stall and above it, marked *catching up*, while the backlog clears. When the run ends, the same area shows the full report. An SLO block lists each `slo` check as ok or miss. The report opens with **In plain words**: the verdict, the trust level (high, medium or low, with why) and the ranked findings with their next steps. This is the same reading as the terminal's *What this means*, the HTML report and MCP's `explain_result` (`internal/insights`, see [Reading results](https://samanx10.github.io/brench/docs/reading-results.md)); the server sends it with the result, and the page reads a sample or older report through `POST /api/insights`. A run against the demo target adds a note that it shares the CPU with brench. **What next** turns the findings into runs (push the rate harder, back off, try a fixed rate at 80% of what a Concurrency run reached, run for 60 seconds, add an SLO 25% above this run, run again, compare). A suggestion fills the form and leaves Start to you; **Run again** in the report header starts the same setup at once (if the saved setup had credentials, which history stores as `[redacted]`, the form is filled without them and you are asked to re-enter them instead), and **Copy CLI** copies its command (or saves `brench.json`). **Open report** opens the HTML report in a new tab. **Share or download** is one menu for everything you can hand to someone else: under *Send this result to someone*, the HTML report as a file (one file with the charts and the reading, opens in any browser), **Copy Markdown** (a short table for a pull request or issue) and the poster, link card and badge images; under *Data files*, the JSON result, the per-second CSV and, for scenarios, the steps CSV. Every file is made on this machine by the same writers as the CLI, and none holds credentials, host names or test data values. The menu opens with Enter or Space and closes with <kbd>Esc</kbd>. Then:

- the headline numbers and percentiles up to p99.9, each with a plain-English hint;
- the coordinated-omission callout with the "truth bar": service-time p99 against the p99 users felt, with the gap marked;
- a latency histogram and a scatter of sampled requests over time (at most 5,000 points; no number is computed from them);
- where the time went: DNS, connect, TLS, time to first byte, transfer and connection reuse;
- per-step numbers for scenarios, status codes and errors, and assertion results;
- response checks (passes, fails, pass rate) and what happened to the test data (rows, and whether they ran out);
- for a result saved by `brench run --baseline` and opened here, a *Compared with the baseline* table: each metric's baseline and current value, the change, whether it was significant, the `--fail-on-regression` limit and its status. The HTML report has the same table.

Green appears only for gates that passed.

WebSocket and gRPC reports use the protocol's words: *messages*, *handshakes* or *calls* and `msg/s` or `calls/s` instead of requests and `req/s`. A gRPC report has a **gRPC status** table (OK plus each status code that came back, with what it means) instead of HTTP status codes; a WebSocket report has an **Outcomes** table, plus the upgrade's HTTP status when there is one (connect mode's `101`, or a refused upgrade). The *where the time went* panel is HTTP only and is left out. A subscribe run reads as a feed: *p99 gap*, gap percentiles and a note that there is nothing to queue, so no coordinated-omission correction applies. Per-request samples carry no outcome for these protocols, so the scatter is drawn in one colour and says so. The HTML report follows the same rules.

## History

The History tab lists past runs. A WebSocket message or *expect* text and gRPC request data are stored as their size only (`[redacted: N bytes]`), the same as in `--json` and share links; HTTP bodies are stored as sent. Opening such a run fills the form again without that text and says so. Open one to see its report again, **Rerun** it with the same setup, filter the page by name or URL, pick two to compare them side by side, or delete runs. Compare warns when the two runs used different load models or targets, and reminds you that one run per side is not a statistical test; use [`brench vs`](https://samanx10.github.io/brench/docs/compare.md) for that. Runs saved by older builds (schema 1) are marked and shown with their limits explained.

**Trends** shows one target's runs over time ([Trends guide](https://samanx10.github.io/brench/docs/trends.md)): pick a target, a metric (p50, p99, Throughput or Errors) and how many runs. brench's reading of the trend comes first ("p99 has risen 3 runs in a row, +18% since 12 Dec: the last change was a real slowdown (p = 0.011, medium confidence)"), then a chart of the runs, oldest to newest, with significant worsening steps marked in red and runs with another load drawn as hollow squares (they are not compared). Click a point, or focus it and press Enter, to open its run. The table under the chart lists each run's value, change and test; tick **Compare** on two runs to test the newer against the older (`GET /api/trends/compare`, the same table as a `--baseline` report), and **Show side by side** opens them in the A vs B view. A run that continues a worsening streak also gets a `trend` finding in its report. The view has its own address: `/#history/trends?target=GET%20http://...&metric=p99&last=20` opens History on Trends with that target, metric and number of runs, and the address follows your choices.

**Open a file…** shows a result from disk: a run saved with `brench run -o json` or the report's JSON download, a `brench vs` comparison or an LLM run. It is shown with an *Opened from a file* note and not added to history. Its Share or download menu still gives the HTML report and the CSV files: the page posts the result back to the server, which renders it (`POST /api/report.html`, `POST /api/csv`). The sample report works the same way.

Comparisons from `brench vs` and LLM runs are kept in history too, each with its own view: side-by-side numbers with ratio bars and confidence intervals for a comparison, and TTFT, inter-token latency and tokens per second against concurrency for an LLM run.

## LLM view

The LLM tab lists LLM runs and starts new ones. **New LLM run** takes the endpoint's base URL (the API root ending in `/v1`: Ollama on `:11434`, vLLM on `:8000`, llama.cpp on `:8080`), the model, the concurrency levels (`1,4,16`), how long each level runs (seconds, or a fixed number of requests), a built-in prompt or your own, max tokens and a name. The server fills the same defaults as `brench llm` and refuses what it refuses; *Same run from a terminal* shows the matching `brench llm` line. A local endpoint needs `brench serve --allow-private`. The page never sends an API key: for a hosted API, start the server with `BRENCH_LLM_API_KEY_ENV` (the variable holding the key) and `BRENCH_LLM_API_KEY_HOSTS` (the hosts it may go to), or run `brench llm` in a terminal. While a sweep runs the page shows its plan, the time so far and **Stop the run**, and opens the report when it ends; the address holds the run's id, so a reload comes back to it. A report has **Open report** and **Share or download**: the HTML report as a file (charts, the per-level table and the setup, endpoint by host only, no prompt text), the share images, the JSON and a CSV with one row per concurrency level. When streams failed, the report lists why (refused connection, timeout, cut streams, HTTP status codes such as 401 or 404) with what usually fixes each, and leaves out the charts when nothing was measured; **Run again…** in a report fills the form with that run's setup. The form remembers its last values in the browser.

## Keyboard

Press <kbd>?</kbd> for the list and <kbd>Ctrl</kbd>+<kbd>K</kbd> (<kbd>⌘</kbd>+<kbd>K</kbd> on a Mac) for the command palette. It has every action (start, stop, presets, theme, curl import, config file and link), *Jump to* each form section, your six most recent runs, the docs, **Check for updates**, **Report a problem**, and **Allow local targets** when the server offers it. Type any words in any order to filter.

The footer has the version, Docs, the shortcut list, **Check for updates** and **Report a problem**. *Check for updates* asks the server, which asks GitHub once (like `brench version --check`) and keeps the answer for an hour; the page never checks on its own. A newer release shows a banner until you dismiss it. *Report a problem* opens a new GitHub issue with the brench version, the view and the browser family filled in, and nothing about your runs. Single-key shortcuts are ignored while you type in a field (<kbd>Esc</kbd> leaves it); <kbd>Ctrl</kbd>+<kbd>K</kbd> works anywhere and <kbd>Ctrl</kbd>+<kbd>/</kbd> inside a field.

| Key | Does |
|---|---|
| <kbd>R</kbd> / <kbd>S</kbd> | Start a run with the current setup / stop it |
| <kbd>/</kbd> | Jump to the URL field |
| <kbd>1</kbd>–<kbd>4</kbd>, or <kbd>G</kbd> then <kbd>R</kbd>/<kbd>C</kbd>/<kbd>L</kbd>/<kbd>H</kbd> | Switch view |
| <kbd>C</kbd> | Copy the CLI command for the current setup |
| <kbd>D</kbd> | Use the built-in demo target |
| <kbd>I</kbd> | Import a curl command |
| <kbd>T</kbd> | Switch light / dark (until you do, the page follows the system setting, also when it changes) |
| <kbd>Ctrl</kbd>+<kbd>/</kbd> in a field | Show or hide the field's help note |

**Latency by percentile and the heatmap.** Under the distribution, two more charts. *Latency by percentile* is the HDR "nines" plot: the x axis gives 90%, 99%, 99.9% and so on equal room, so the tail is as wide as the median; the line steps through the histogram's buckets and dots mark the exact p50, p90, p99 and p99.9 (only where the run has enough requests to resolve them: p99.9 needs 1,000). The axis ends at the last nine the run can show. *Latency heatmap* puts seconds across and latency bands up (4 per decade, log scale) with darker cells for more requests, so a second mode or a periodic stall shows as a band; it is drawn from the sampled requests (up to 5,000), so it shows shape, not totals, and needs at least 50 of them. The HTML report has both charts too.

**Times** in tables read as "5 min ago", "yesterday" or "4 days ago" (the date after a week); hover for the exact local and UTC time. Copy buttons confirm in place ("Copied ✓").

## HTML report

Every run has a self-contained HTML report at `/api/tests/{id}/report.html`: one file, inline CSS and SVG charts, no scripts and no external requests. Add `?download=1` to save it as a file; downloads (HTML and CSV, for runs, comparisons and LLM runs) are named after the result's name, else its id, made safe for a file name like the page's own downloads (`brench-checkout-api.html`, `brench-llm-laptop-sweep.csv`, `brench-vs-node-vs-rust-metrics.csv`). It prints cleanly. Header names are shown, never their values or request bodies. The setup shows *brench CPU* (how busy brench's own process was, `environment.clientCpuPct`), and for a distributed run an **Agents** table: each agent's status, share of the load, requests, clock offset, round trip and brench CPU (above 85% marked: that agent may have been the bottleneck). The web report shows the same.

## HTTP API

The UI talks to this API, and you can script against it. All bodies are JSON.

| Method and path | Does |
|---|---|
| `POST /api/tests` | Start a run. Body: a config as in [Config files](https://samanx10.github.io/brench/docs/config.md) (`slo` and `stages` included). `tls`, `http` and `connection` take the [remote subset](https://samanx10.github.io/brench/docs/config.md#tls-and-connections): no file paths (send a CA as `tls.caPem`) and a proxy only as a URL (not `env`). At most 10 per minute per client IP. Answers `{id, status, config}`; `config` is redacted like history (secret headers, the proxy login, URL secrets, an inline CA's text). |
| `POST /api/insights` | Read any result: body a FinalResult, answer `{verdict, trust, trustWhy, findings[{id, severity, title, detail, next, trust}], next}`. `/api/tests/{id}/results` and the WebSocket `final` frame carry the same object as `insights` once a run finished, read with the server's history, so they can include a `trend` finding (POST reads the body alone). |
| `GET /api/tests?limit=&offset=` | List past runs. `limit` defaults to 50, at most 200. |
| `GET /api/tests/{id}` | Status of a run. |
| `GET /api/trends` | The targets in the history: `{kind: "brench.trend.targets", version: 1, targets: [{target, name?, runs, shapes, latest, latestId}]}`, the most recently run first. Targets are redacted like history (no login, no secret query values). |
| `GET /api/trends?target=T[&metric=p99][&last=20]`, `?name=N` | One target's [trend document](https://samanx10.github.io/brench/docs/reference/report-schema.md#trend-brench-history-trend), as `brench history trend -o json`: `T` is a target as listed or its URL; `metric` is `p50`, `p95`, `p99`, `rps` or `errors`; `last` 1 to 500. 404 when no completed run matches, 400 for a bad metric or `last`. |
| `GET /api/trends/compare?a=ID&b=ID` | Run `b` against run `a` with the baseline test: a [BaselineComparison](https://samanx10.github.io/brench/docs/reference/report-schema.md#baseline-comparison-baseline-in-a-run-result) (no `failOn`). Both must have completed; 404 for an unknown run. |
| `POST /api/tests/{id}/stop` | Stop a run. |
| `GET /api/local-targets` | Whether local and private targets are allowed: `{allowed, fromFlag, session, toggle, reason?, restart}`. `toggle` says whether `POST` may change it here; `restart` is the serve command with `--allow-private`. `/api/capabilities` carries the same object as `localTargets`. |
| `POST /api/local-targets` | `{"allow": true}` or `{"allow": false}`: allow local targets until the server stops, or block them again. Only on a loopback listener without `--allowed-hosts` or `--cors`, from a loopback peer (403 with the reason and `restart` otherwise); 409 when the server was started with `--allow-private`. See [Local targets](#local-targets). |
| `GET /api/version/check` | Ask GitHub for the latest release, as `brench version --check`: `{version, latest?, latestUrl?, updateAvailable, note}`. Only when called; the answer is kept for an hour. 502 when GitHub cannot be reached. |
| `POST /api/tests/{id}/control` | Change a running run's load: body `{"action":"rate","rate":N}`, `{"action":"workers","workers":N}` (closed-loop runs, 1 to the run's workers), `{"action":"pause"}`, `{"action":"resume"}` or `{"action":"stop"}`. Answers `{state, rate, segment, openModel, workers?, maxWorkers?}`: `state` is `running`, `paused` or `stopping`, `rate` the arrivals per second (the rate a resume returns to while paused; 0 for closed-loop runs), `segment` how many load changes so far. 400 for a bad body or value (a rate below 1 or over `MAX_REQUESTS_PER_SECOND`), 404 for an unknown run, 409 when the run cannot take it now: finished, still warming up, a rate for a closed-loop run (or workers for a `--rate` run), or a run whose load is fixed (stages, a request count, WebSocket subscribe, a gRPC stream rate). Every change is in the result as `controls`, and the report splits the run at them (`segments`, see [Live controls](https://samanx10.github.io/brench/docs/cli.md#live-controls-keys)). |
| `GET /api/tests/{id}/results` | The report, schema v2 JSON. |
| `GET /api/tests/{id}/report.html` | Self-contained HTML report. |
| `GET /api/tests/{id}/csv?kind=windows\|steps` | The run as CSV: one row per measured second (`windows`, the default) or per scenario step (`steps`). The same writers and columns as `brench run --csv` and `-o csv:steps`. 404 when the run has no such rows. |
| `POST /api/csv?kind=windows\|steps`, `POST /api/report.html[?download=1]` | The CSV or HTML report for a result the server does not hold (an opened file, the sample): body a FinalResult, an LLMRun (a body with `levels`; its CSV is the per-level table) or a Comparison (a body with sides `a`, `b` and `metrics`; `?kind=metrics` (default) or `rounds`), at most 16 MiB. With `POST /api/insights`, at most 4 such uploads are read at once; more get `503` with `Retry-After`. Same writers as the GET routes; credentials are redacted like history; other origins are refused. |
| `GET /api/tests/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Poster, social card and badge. See [Share](https://samanx10.github.io/brench/docs/share.md). |
| `DELETE /api/tests/{id}` | Delete a run from history. |
| `POST /api/compare` | Start a `brench vs` comparison. Same safety rules and limits as tests. |
| `GET /api/compare`, `GET /api/compare/{id}` | List comparisons, or get one. |
| `POST /api/compare/{id}/stop`, `DELETE /api/compare/{id}` | Stop or delete a comparison. |
| `GET /api/compare/{id}/report.html[?download=1]`, `GET /api/compare/{id}/csv?kind=metrics\|rounds` | Self-contained HTML report of a comparison, and its metrics (`metric,unit,lower_is_better,a,b,ratio_b_over_a,ci_low,ci_high,p,significant,better`) or rounds (`side,label,round,started_at,throughput_per_s,error_rate_pct,p50_ms,p90_ms,p95_ms,p99_ms,p999_ms,max_ms`) as CSV. Targets, header values and bodies are redacted like the JSON. 404 when there are no such rows. |
| `GET /api/compare/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Share images for a comparison. |
| `POST /api/llm`, `GET /api/llm`, `GET /api/llm/{id}` | Start, list and get LLM runs. The server's limits apply: no level above `MAX_WORKERS` streams, and the whole sweep within `MAX_DURATION` (a `requestsPerLevel` sweep is stopped there and marked `cancelled`, with the levels that ran). MCP `benchmark_llm` does the same. |
| `POST /api/llm/{id}/stop` | Stop an LLM run. |
| `GET /api/llm/{id}/report.html[?download=1]`, `GET /api/llm/{id}/csv` | Self-contained HTML report of an LLM run, and its levels as CSV (`concurrency,requests,failed,ttft_p50_ms,ttft_p99_ms,itl_p50_ms,itl_p99_ms,e2e_p50_ms,e2e_p99_ms,output_tok_per_s,stream_tok_per_s_p50,output_tokens,prompt_tokens,tokens_estimated,wall_s`). |
| `GET /api/llm/{id}/poster.svg`, `/og.svg`, `/badge.svg` | Share images for an LLM run. |
| `GET, POST /api/profiles`, `GET, DELETE /api/profiles/{name}` | Saved configs. |
| `GET /api/grpc/methods?target=host:port[&plaintext=1][&insecure=1]`, `POST /api/grpc/methods` `{"target","plaintext","insecure","headers"}` | Methods of a gRPC server by reflection: `{"methods":[{"name","input","output","template","streaming","kind"}]}`, `kind` is `unary`, `server-streaming`, `client-streaming` or `bidi-streaming`. POST sends `headers` as metadata on the reflection requests (for servers that require auth to list methods); they travel in the body, not the URL, are never stored or echoed, and with `--expand-env` their `${env:NAME}` placeholders are filled from `--env-allow` as for a run. Keys are lowercase letters, digits, `-_.`, not `grpc-*` (400). Same private-target rule as a run (400), 5 s timeout (504), other reflection failures 502; 30 lookups per minute per client. |
| `GET /ws/tests/{id}` | WebSocket of live snapshots. While a run can take controls each snapshot carries `control: {state, rate, segment, openModel, workers?, maxWorkers?}` (as the control answer), and `targetRps` follows the live rate (absent while paused). |
| `GET /ws/compare/{id}` | WebSocket of comparison progress: `{type: "progress", progress: {status, round, rounds, side, label, step, steps, warmup}}` every 500 ms (`warmup` is true while the running side is warming up), then `{type: "result", comparison}`. |
| `GET /api/capabilities` | What this server offers the UI: `{"share":true,"allowPrivate","demo":{"path":"/demo","usable"},"limits":{"maxWorkers","maxDurationSeconds","maxRps","maxBodyBytes","defaultTimeoutSeconds"}}`. |
| `ANY /demo`, `/demo/...` | The built-in demo target: `?ms=` (0-2000), `?jitter=` (0-2000), `?fail=` (percent answered 503), `?bytes=` (0-65536). Not logged per request. |
| `GET /health`, `GET /readyz` | Liveness (`{"status":"ok","service":"brench"}`) and readiness. |
| `GET /metrics` | Prometheus metrics for the current run: the same `brench_*` families as `brench run --prometheus` ([metrics guide](https://samanx10.github.io/brench/docs/metrics.md)), plus a `test_id` label. |

Only one run is active at a time; tests and comparisons share that slot. Starting another while one is running returns `409 Conflict` with the `activeTestId` (or `activeCompareId`). LLM runs have their own slot, one at a time. Going over the start limit returns `429 Too Many Requests`.

```bash
curl -s -X POST http://127.0.0.1:8080/api/tests \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://staging.example.com/","requestsPerSecond":100,"durationSeconds":10}'
```

## WebSocket

`/ws/tests/{id}` sends a snapshot about every 500 ms while the run is going. Each snapshot is a JSON object with:

- `status` and `phase` (`warmup` or `measure`), and `elapsedSeconds`;
- running totals: `totalRequests`, `successfulRequests`, `failedRequests`, `statusCodes`, `errors`, `inFlight`, `droppedIterations`;
- cumulative latency fields (`p50LatencyMs` to `p999LatencyMs`, min, max, average) and `requestsPerSecond`, a cumulative average;
- `interval`: the last closed one-second window (`t`, `requests`, `rps`, `ok`, `failed`, `p50Ms`, `p95Ms`, `p99Ms`, `maxMs`, `inFlight`, `dropped`);
- `live` (once a measured window has closed): the plain-English live line, `{"id", "tone", "text"}`. `id` is the rule (`errors`, `behind`, `rate`, `latency`, `planned`, `catchup`, `below` or `running`) and `tone` is `ok`, `info`, `warn` or `bad`.

Plot `interval`, not the cumulative fields, if you build your own live chart. The field list is in [report-schema.md](https://samanx10.github.io/brench/docs/reference/report-schema.md).

## Safe binding

`brench serve` listens on `127.0.0.1` by default, so only your machine can reach it.

> [!WARNING]
> Do not run `brench serve --host 0.0.0.0 --allow-private`. Anyone who can reach the port could use your machine to send load into your private network. brench prints a warning if you listen on a non-loopback address with private targets allowed.

With Docker, publish the port on loopback only: `-p 127.0.0.1:8080:8080`. The API has no login; treat the port like a local development server.
