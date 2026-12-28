package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/flagx"
)

// Short help pages for features that span several flags and config fields.
// Each says what the feature is for, the flags and config field, and a few
// examples; docs/guide has the long version.

const stagesHelp = `brench help stages: change the load over time

--stages LIST is a list of DURATION:TARGET pairs. Each stage moves the load
from where the previous stage ended to TARGET over DURATION (linearly), so
a stage with the same target as the one before holds it.

  Rate stages (a fixed schedule; latency counts from the intended send):
    --stages 30s:100,1m:100,30s:0   ramp 0->100 req/s in 30s, hold 1m, ramp down
  Worker stages (closed loop: connections, not a schedule):
    --stages 30s:10w,1m:50w,30s:0w

Rate stages set -d (their sum) and --rate (the peak); worker stages set -d
and -c (the peak) and the closed loop. Not with --ramp, --warmup, -n, vs or
gate; worker stages not with --rate or --max-rate. In a config file:
stages: [{durationSeconds: 30, rate: 100}, ...] (or workers: 10). The
report's per-second chart shows the shape; an SLO judges the whole run.

Examples:
  brench https://api.example.com/ --stages 30s:200,2m:200,30s:0
  brench https://api.example.com/ --stages 20s:100,20s:200,20s:400 \
      --slo 'p99<300ms'
  brench https://api.example.com/ --stages 30s:10w,1m:50w

See also: brench help run (Load shape), docs/guide/cli.md
`

const sloHelp = `brench help slo: pass or fail a run on its numbers

--slo LIST checks the finished run; a missed check exits 1 and is listed in
every report (terminal, JSON, Markdown, JUnit, HTML). Checks are separated
by commas; --slo is repeatable. In a config file: slo: "p99<200ms,...".

  METRIC OP VALUE    ops: <  <=  >  >=
  latency            p50 p90 p95 p99 p999 avg min max   (ms, s or us)
  rates              error-rate success-rate            (%)
  throughput         rps
  counts             requests failed dropped
  response checks    checks                             (% of --check passed)

Narrow a check with filters in braces after the metric:
  METRIC{step=NAME}  one scenario step's own numbers (latency, rates, rps,
                     requests, failed); quote a name with spaces:
                     p99{step="GET /items"}<100ms
  METRIC{status=S}   requests that got status S (503) or class S (5xx):
                     error-rate{status=5xx}<0.1% is their share of all
                     requests, requests{status=429}<10 their count
  Both together: failed{step=login,status=401}<1. Latency has no status
  filter (brench keeps no histogram per status code).

Stop early: --abort-on-fail ends the run once a check has clearly failed and
writes the partial report, marked "stopped early", exit 1. It judges once a
second from --abort-after (default 10s) into the measured window: a
percentile pX needs 10/(1-X) requests in its scope (1,000 for p99), rates
and avg 100; counts that only grow (failed<N, max<D) fail at once; rps and
requests>N are judged at the end only. With --agents the controller judges
the merged numbers (step= checks at the end only).

Examples:
  brench https://api.example.com/ --rate 200 -d 1m \
      --slo 'p99<250ms,error-rate<0.1%'
  brench https://api.example.com/ -c 50 --slo 'rps>1000' --slo 'p95<100ms'
  brench https://api.example.com/ --check status=200 --slo 'checks>99%'
  brench -f flow.yaml --slo 'p99{step=login}<500ms,error-rate{status=5xx}<0.1%'
  brench https://api.example.com/ --rate 500 -d 10m --slo 'error-rate<1%' \
      --abort-on-fail

Quote the list in your shell: < and > are redirections.
See also: brench help checks, brench help baseline, brench gate
`

const checksHelp = `brench help checks: look at every response

--check KEY=VALUE tests each response and counts passes and fails per check
(repeatable). A failed check is not a failed request, so latency and error
numbers stay comparable; to fail the run on its checks use --slo 'checks>99%'.

  status=2xx              status is 2xx (also 200, 200,201 or 200-299)
  contains=TEXT           the body contains TEXT
  not-contains=TEXT       the body does not contain TEXT
  matches=REGEX           the body matches the Go regular expression
  not-matches=REGEX       the body does not match it
  header=NAME             the header is present
  header=NAME~TEXT        its value contains TEXT
  json=PATH               the JSON path is present (data.id, items.0.price)
  json=PATH=VALUE         its value equals VALUE (json=PATH= : the empty string)
  max-ms=500              the request took at most 500 ms

In a config file: check: [{status: 2xx}, {json: data.id}, {maxMs: 300}], at
the top level (every request) or on a scenario step. A request without a
response fails every check. Reports show a Checks table; JUnit has one test
case per check.

Examples:
  brench https://api.example.com/items --check status=200 \
      --check json=items.0.id
  brench https://api.example.com/ --check header=Content-Type~json \
      --check max-ms=300
  brench https://api.example.com/ --check not-contains=error \
      --slo 'checks>99.9%'

See also: brench help data, brench help slo, docs/guide/config.md (Checks)
`

const dataHelp = `brench help data: feed rows from a file into requests

--data FILE gives each iteration one row; templates read its columns as
{{.Data.COLUMN}} in the URL, headers and body. In a URL a value is escaped
for the path segment or query value it stands in (a space, & or / is safe);
{{raw .Data.COLUMN}} keeps URL syntax such as a whole query string.

  CSV / TSV   the first row names the columns
  JSON        an array of objects (an array of values gives the column value)
  text        one row per line, column line

--data-mode picks the row:
  sequential  (default) in file order, one cursor shared by all workers; wraps
  random      a random row per iteration; repeatable with --seed N
  unique      each row once in the whole run, then the run ends (completed)
  per-worker  worker i always uses row i: one identity per connection

Row values are never stored in reports: only the file name, row count,
columns and rows used. In a config file: data: {file: users.csv, mode:
unique} (relative to the config file). Distributed runs deal the rows out to
agents.

Examples:
  brench 'https://api.example.com/users/{{.Data.line}}' --data ids.txt
  brench https://api.example.com/login -m POST --data users.csv \
      --data-mode unique -b '{"email":"{{.Data.email}}"}'
  brench run -f examples/data-login.yaml --allow-private

See also: brench help checks, docs/guide/config.md (Test data)
`

const metricsTopicHelp = `brench help metrics: watch a run in Prometheus, Grafana, OTel or InfluxDB

A run can publish its live numbers while it runs. Nothing is sent unless you
ask; series carry a protocol label (http, ws, grpc) and never hosts or URLs.

  --prometheus ADDR    serve /metrics (loopback only unless --prometheus-public)
  --metrics-linger D   keep /metrics up after the run for the last scrape
  --otlp URL           push OTLP/HTTP JSON to a collector
  --influx URL         push InfluxDB line protocol
  --metrics-interval D push interval (default 10s; a final push always follows)
  --metrics-label K=V  extra label on every series (repeatable)

Main series: brench_requests_total{outcome}, brench_responses_total,
brench_latency_seconds (histogram, corrected latency),
brench_service_time_seconds, brench_latency_quantile_seconds{quantile}.
brench report FILE --prometheus-textfile PATH writes a saved result for the
node_exporter textfile collector.

Examples:
  brench https://api.example.com/ --rate 200 -d 5m --prometheus 9464 \
      --metrics-linger 30s
  brench https://api.example.com/ -d 10m --otlp http://127.0.0.1:4318 \
      --metrics-label env=staging
  brench report out.json \
      --prometheus-textfile /var/lib/node_exporter/brench.prom

See also: docs/guide/metrics.md, examples/grafana/
`

const baselineHelp = `brench help baseline: catch a regression against a saved run

--save-baseline FILE saves this run; --baseline FILE compares a run with it:
p50, p95, p99, rps and error rate, each with its change and whether it is
significant (tested over the per-second windows; medium confidence, because
the two runs were measured at different times). A missing FILE is a note, so
a first CI run passes and --save-baseline creates it.

--fail-on-regression LIMITS exits 1 when a metric got worse by more than its
limit: 10% (p50, p95, p99 and rps) or a list such as
p99:10%,rps:-5%,error-rate:1 (points). It needs --baseline. A failed run is
never saved as a baseline.

For a decision that holds up on noisy shared runners, brench gate
--baseline-target URL measures both builds in alternating rounds.

Examples:
  brench run -f bench.yaml --save-baseline base.json
  brench run -f bench.yaml --baseline base.json --fail-on-regression p99:10%
  brench run -f bench.yaml --baseline base.json --fail-on-regression 10% \
      --save-baseline base.json

See also: brench help gate, docs/guide/ci.md
`

const trendsHelp = `brench help trends: is my service getting slower over time?

brench serve and brench mcp keep every finished run in a history file.
brench history trend reads one target's runs as a series: a table and a
sparkline of p50, p95, p99, rps or errors, the change of each step, its
significance test, and a reading such as "p99 has risen 3 runs in a row, +18%
since 12 Dec: the last change was a real slowdown (p = 0.01, medium
confidence)".

Runs are grouped by target (method and URL, credentials redacted). Only runs
with the latest run's load shape (load model, rate, workers, duration) are
compared; the others are listed and named. A step is tested like --baseline
(per-second windows, Mann-Whitney, Holm-adjusted); runs with fewer than 5
windows are shown as not tested, never as significant.

The web UI shows the same as a chart (History, Trends), and a new run that
continues a worsening streak gets a "trend" finding in its report.

Examples:
  brench history trend
  brench history trend http://127.0.0.1:8080/api --metric p99 --last 10
  brench history trend --name checkout -o md

See also: brench help history, brench help baseline, docs/guide/trends.md
`

const tracingHelp = `brench help tracing: why is p99 slow, and would real traffic see it?

--trace sends a W3C traceparent header (random trace id, sampled) with every
HTTP request and gRPC call. The report lists the trace ids of the 10 slowest
requests (latency from the scheduled send) and of failed ones; your tracing
backend has those traces if the target follows its caller's sampling.
--trace-url T turns the ids into links ({trace_id} is replaced): clickable
in terminals that show hyperlinks, links in the HTML report and the web UI.
In a config file: trace: true, traceUrl: https://...

Server-Timing headers (db;dur=53, cache;desc=hit) are read with no flag: the
report shows each metric's p50/p99 and share of the server's time, and how
much of the latency brench measured the server accounts for.

--arrival spaces a fixed-rate run's requests: uniform (default, evenly),
poisson (random gaps at the same average rate: many independent users) or
burst:N (N at once, every N/rate seconds). Latency still counts from each
request's scheduled time, so queueing is measured. A poisson run's seed is
recorded (test.config.arrivalSeed); --seed N fixes it.

Examples:
  brench https://api.example.com/ --rate 200 -d 1m --trace
  brench https://api.example.com/ --rate 200 \
      --trace-url 'https://jaeger.example.com/trace/{trace_id}'
  brench https://api.example.com/ --rate 500 -d 2m --arrival poisson
  brench https://api.example.com/ --rate 500 -d 2m --arrival burst:50

See also: docs/guide/tracing.md
`

// featureTopics are the help pages that are not commands.
var featureTopics = map[string]string{
	"tracing":  tracingHelp,
	"trace":    tracingHelp,
	"arrival":  tracingHelp,
	"stages":   stagesHelp,
	"slo":      sloHelp,
	"checks":   checksHelp,
	"check":    checksHelp,
	"data":     dataHelp,
	"metrics":  metricsTopicHelp,
	"baseline": baselineHelp,
	"trends":   trendsHelp,
}

// helpTopicNames lists every name brench help accepts, for "did you mean"
// and the error text.
func helpTopicNames() []string {
	names := append([]string(nil), commandNames...)
	names = append(names, "glossary")
	for k := range featureTopics {
		if k != "check" && k != "trace" && k != "arrival" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

// unknownHelpTopic explains a topic brench help does not have.
func (a *App) unknownHelpTopic(topic string) int {
	msg := fmt.Sprintf("brench: no help for %q", topic)
	if s := flagx.Suggest(topic, helpTopicNames()); len(s) > 0 {
		msg += fmt.Sprintf(" (did you mean 'brench help %s'?)", s[0])
	}
	fmt.Fprintln(a.stderr, msg)
	fmt.Fprintf(a.stderr, "Commands: %s\n", strings.Join(withoutTopics(commandNames), ", "))
	fmt.Fprintf(a.stderr, "Topics: %s\n", strings.Join(topicOrder, ", "))
	return ExitUsage
}

// topicOrder is the help topics in the order they are listed; a test keeps
// it in step with featureTopics, so a new topic is never left out.
var topicOrder = []string{"stages", "slo", "checks", "data", "metrics", "baseline", "trends", "tracing", "glossary"}

func withoutTopics(names []string) []string {
	var out []string
	for _, n := range names {
		switch n {
		case "help", "demo":
		case "quickstart":
			out = append(out, "quickstart (or demo)")
		default:
			out = append(out, n)
		}
	}
	return out
}
