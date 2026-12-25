package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/metrics"
	"github.com/samanx10/brench/internal/models"
)

// Metric export flags (`--prometheus`, `--otlp`, `--influx`, ...): watch a
// run in Prometheus, Grafana, an OpenTelemetry collector or InfluxDB. They
// are CLI-only on purpose: TestConfig has no such fields, so the serve API,
// MCP and distributed agents can never be told to send numbers to a host
// (see TestMetricsFlagsNotInTestConfig). In a distributed run the controller
// exports the merged view; agents export nothing.

const metricsHelp = `
Metrics export (watch the run in Prometheus, Grafana, OTel, InfluxDB):
      --prometheus ADDR    serve /metrics in the Prometheus text format while
                           the run lasts, e.g. 127.0.0.1:9464 (or just 9464).
                           Loopback only unless --prometheus-public
      --prometheus-public  allow a non-loopback --prometheus address (anyone
                           who reaches it can read the run's numbers)
      --metrics-linger D   keep /metrics up for D after the run ends so the
                           last scrape sees the final numbers (e.g. 30s;
                           Ctrl-C ends it early)
      --otlp URL           push OTLP/HTTP JSON metrics to a collector, e.g.
                           http://127.0.0.1:4318 (adds /v1/metrics)
      --influx URL         push InfluxDB line protocol to a write URL, e.g.
                           "http://127.0.0.1:8086/api/v2/write?org=o&bucket=b"
      --metrics-interval D how often --otlp/--influx push (default 10s); a
                           final push always follows the run
      --metrics-header H   "Name: value" header on pushes, repeatable (e.g.
                           "Authorization: Token $INFLUX_TOKEN")
      --metrics-label K=V  extra label on every series, repeatable
      --metrics-buckets L  latency histogram bounds, e.g. 1ms,10ms,100ms,1s
                           (default 0.5ms to 30s)
`

// metricsFlags are the run options for metric export.
type metricsFlags struct {
	prometheus string
	public     bool
	linger     duration
	otlp       string
	influx     string
	interval   duration
	headers    headerList
	labels     stringList
	buckets    string
}

func (m metricsFlags) any() bool { return m.prometheus != "" || m.otlp != "" || m.influx != "" }

// metricsExport is the running exporters of one run.
type metricsExport struct {
	coll    *metrics.Collector
	prom    *metrics.PromServer
	pushers []namedPusher
	linger  time.Duration
}

type namedPusher struct {
	flag string
	p    *metrics.Pusher
}

// checkMetricsFlags validates the export flags without binding anything.
func (o runOptions) checkMetricsFlags() error {
	m := o.metrics
	if !m.any() {
		for _, f := range []string{"prometheus-public", "metrics-linger", "metrics-interval", "metrics-header", "metrics-label", "metrics-buckets"} {
			if o.set[f] {
				return usagef("--%s needs --prometheus, --otlp or --influx", f)
			}
		}
		return nil
	}
	if o.set["metrics-linger"] && m.prometheus == "" {
		return usagef("--metrics-linger keeps the --prometheus endpoint up: add --prometheus ADDR")
	}
	if o.set["prometheus-public"] && m.prometheus == "" {
		return usagef("--prometheus-public needs --prometheus ADDR")
	}
	if (o.set["metrics-interval"] || o.set["metrics-header"]) && m.otlp == "" && m.influx == "" {
		return usagef("--metrics-interval and --metrics-header apply to --otlp and --influx pushes")
	}
	if o.set["metrics-interval"] && m.interval.d < time.Second {
		return usagef("--metrics-interval must be at least 1s, got %s", m.interval.d)
	}
	if m.linger.d > time.Hour {
		return usagef("--metrics-linger is at most 1h, got %s", m.linger.d)
	}
	if m.prometheus != "" {
		addr := metrics.NormalizeAddr(m.prometheus)
		if !metrics.IsLoopbackAddr(addr) && !m.public {
			return usageError{metrics.ErrPublicListen}
		}
	}
	for _, p := range []struct {
		flag, url string
		f         metrics.Format
	}{{"--otlp", m.otlp, metrics.FormatOTLP}, {"--influx", m.influx, metrics.FormatInflux}} {
		if p.url == "" {
			continue
		}
		if _, err := metrics.CheckPushURL(p.flag, p.f, p.url); err != nil {
			return usageError{err}
		}
	}
	if _, err := metrics.ParseLabels(m.labels); err != nil {
		return usageError{err}
	}
	if o.set["metrics-buckets"] {
		if _, err := metrics.ParseBuckets(m.buckets); err != nil {
			return usageError{err}
		}
	}
	return nil
}

// startMetrics binds --prometheus and starts the pushers. It returns nil
// when no export flag was given. Call it before the load starts, so a busy
// port stops the run before any request is sent.
func (a *App) startMetrics(o runOptions, cfg models.TestConfig, src func() metrics.Snapshot) (*metricsExport, error) {
	if err := o.checkMetricsFlags(); err != nil {
		return nil, err
	}
	m := o.metrics
	if !m.any() {
		return nil, nil
	}
	labels, _ := metrics.ParseLabels(m.labels)
	var buckets []float64
	if o.set["metrics-buckets"] {
		buckets, _ = metrics.ParseBuckets(m.buckets)
	}
	proto := cfg.Protocol
	if proto == "" {
		proto = models.ProtocolHTTP
	}
	x := &metricsExport{linger: m.linger.d}
	x.coll = metrics.NewCollector(src, metrics.Options{Run: cfg.Name, Protocol: proto, Labels: labels, Buckets: buckets, Version: a.build.Version})
	if m.prometheus != "" {
		srv, err := metrics.Listen(m.prometheus, m.public, x.coll)
		if err != nil {
			_, port, _ := strings.Cut(metrics.NormalizeAddr(m.prometheus), ":")
			return nil, fmt.Errorf("--prometheus: cannot listen on %s: %s", metrics.NormalizeAddr(m.prometheus), listenAdvice(err, port, "--prometheus 127.0.0.1:PORT"))
		}
		x.prom = srv
		if !metrics.IsLoopbackAddr(metrics.NormalizeAddr(m.prometheus)) {
			a.printWrapped(a.stderr, "warning: --prometheus-public: /metrics is reachable from other machines; anyone who reaches it can read this run's numbers")
		}
		fmt.Fprintf(a.stderr, "metrics: Prometheus endpoint on %s\n", srv.URL())
	}
	hdrs := map[string]string{}
	for _, h := range m.headers {
		k, v, _ := strings.Cut(h, ":")
		hdrs[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	for _, p := range []struct {
		flag, url string
		f         metrics.Format
	}{{"--otlp", m.otlp, metrics.FormatOTLP}, {"--influx", m.influx, metrics.FormatInflux}} {
		if p.url == "" {
			continue
		}
		u, _ := metrics.CheckPushURL(p.flag, p.f, p.url)
		pu := metrics.NewPusher(x.coll, p.f, u, hdrs, m.interval.d, a.build.Version)
		pu.Run()
		x.pushers = append(x.pushers, namedPusher{p.flag, pu})
		fmt.Fprintf(a.stderr, "metrics: pushing to %s every %s\n", metrics.RedactURL(u), pu.Interval)
	}
	return x, nil
}

// finish publishes the run's final snapshot: every later scrape sees it,
// and each pusher sends it once more. Push failures are warnings; the run's
// exit code does not change.
func (x *metricsExport) finish(w io.Writer, final metrics.Snapshot) {
	if x == nil {
		return
	}
	x.coll.Freeze(final)
	for _, np := range x.pushers {
		failed, total, last := np.p.Stop()
		if failed > 0 {
			fmt.Fprintf(w, "warning: %s: %d of %d pushes failed (last: %v)\n", np.flag, failed, total, last)
		}
	}
}

// lingerAndClose keeps /metrics up for --metrics-linger (stop ends it
// early), then closes it.
func (x *metricsExport) lingerAndClose(w io.Writer, stop <-chan os.Signal) {
	if x == nil || x.prom == nil {
		return
	}
	defer x.prom.Close()
	if x.linger <= 0 {
		return
	}
	fmt.Fprintf(w, "metrics: %s stays up for %s with the final numbers (Ctrl-C to stop now)\n", x.prom.URL(), x.linger)
	t := time.NewTimer(x.linger)
	defer t.Stop()
	select {
	case <-t.C:
	case <-stop:
	}
}

// close shuts everything down without a final push (a run that never
// started).
func (x *metricsExport) close() {
	if x == nil {
		return
	}
	for _, np := range x.pushers {
		np.p.Cancel()
	}
	if x.prom != nil {
		x.prom.Close()
	}
}
