package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

const probeHelp = `Usage:
  brench probe URL [flags]
  brench probe [-f FILE] [-e ENV] [flags]
  brench run --once ...              the same

Sends ONE request (or one pass through a scenario's steps, in order) and
shows everything: the request line, headers (secrets hidden) and body, the
response status, headers and body, the timings (DNS, connect, TLS, time to
first byte, total), the values each step extracted and every check. Nothing
is recorded. Use it before a load test to see that the URL, token, body
template, extract rules and checks are right.

It takes every brench run flag for the request (-X, -H, -b, --bearer, --data,
--check, -k, --cacert, --resolve, ...) and the config ones (-f, -e,
--env-file). With no URL and no -f it uses brench.yaml in this folder.

Flags (besides the run flags):
      --body-limit N      show at most N bytes of each body (default 2048;
                          0 = all)
  -o, --output json       print the request(s) and response(s) as JSON

Exit codes: 0 every request got a response and every check passed,
1 a check failed or a request got no response, 2 usage or config error.

Examples:
  brench probe https://api.example.com/health
  brench probe https://api.example.com/orders -X POST -b @order.json \
      --bearer "$TOKEN"
  brench probe http://127.0.0.1:8080/ --allow-private --check status=200
  brench probe -e staging                      the scenario in brench.yaml, once
`

// probe is brench probe: brench run --once.
func (a *App) probe(args []string) int {
	for _, x := range args {
		if x == "--" {
			break
		}
		if isHelpArg(x) {
			a.showHelp(probeHelp)
			return ExitOK
		}
	}
	return a.run(append([]string{"--once"}, args...))
}

// onceFlagsRefused are run flags that make no sense for one request.
var onceFlagsRefused = []string{"requests", "rate", "max-rate", "stages", "warmup", "ramp", "duration", "concurrency", "max-in-flight",
	"executor", "slo", "baseline", "save-baseline", "fail-on-regression", "history", "json", "junit", "md", "html", "csv",
	"share-dir", "share", "github-summary", "live", "prometheus", "otlp", "influx", "dry-run"}

// once sends one request (or one scenario pass) and prints it all.
func (a *App) once(o runOptions, cfg models.TestConfig, limits models.Limits, setup func(*loadtest.Engine), notes []string) int {
	if err := o.rejectFlags(onceFlagsRefused, "does not apply to --once (it sends one request; drop the flag)"); err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	asJSON := false
	switch strings.ToLower(o.output) {
	case "":
	case "json":
		asJSON = true
	default:
		fmt.Fprintf(a.stderr, "brench: --once prints to the terminal (or -o json), not -o %s\n", o.output)
		return ExitUsage
	}
	for _, n := range notes {
		a.printWrapped(a.stderr, "note: "+n)
	}
	eng := loadtest.NewEngine("once", cfg, limits)
	if setup != nil {
		setup(eng)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.TimeoutSeconds)*time.Second*time.Duration(max(1, len(stepsOf(cfg))))+5*time.Second)
	defer cancel()
	sig := make(chan os.Signal, 1)
	a.notify(sig)
	defer a.stop(sig)
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()
	steps, err := eng.Probe(ctx)
	if err != nil && len(steps) == 0 {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		if ctx.Err() != nil {
			return ExitInterrupted
		}
		return ExitUsage
	}
	h := newHider(o.info.secrets)
	code := ExitOK
	for _, st := range steps {
		if st.Err != "" {
			code = ExitAssertions
		}
		for _, c := range st.Checks {
			if !c.Passed {
				code = ExitAssertions
			}
		}
	}
	limit := o.bodyLimit
	if !o.set["body-limit"] {
		limit = 2048
	}
	if asJSON {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		_ = enc.Encode(onceJSON(steps, h, limit))
		return code
	}
	a.writeOnce(a.stdout, steps, h, limit, len(stepsOf(cfg)) > 1 || cfg.Scenario != nil)
	return code
}

func stepsOf(cfg models.TestConfig) []models.Step {
	if cfg.Scenario == nil {
		return nil
	}
	return cfg.Scenario.Steps
}

// writeOnce prints the probe for a person, curl -v style.
func (a *App) writeOnce(w io.Writer, steps []loadtest.ProbeStep, h hider, limit int, scenario bool) {
	color := a.colorFor(w, false)
	paint := func(code, s string) string {
		if !color {
			return s
		}
		return "\x1b[" + code + "m" + s + "\x1b[0m"
	}
	for i, st := range steps {
		if scenario {
			title := fmt.Sprintf("step %d of %d", i+1, len(steps))
			if st.Name != "" {
				title += ": " + st.Name
			}
			fmt.Fprintf(w, "%s\n", paint("1", "== "+title))
		}
		u := h.hide(st.URL)
		fmt.Fprintf(w, "> %s %s\n", st.Method, u)
		writeHeaderLines(w, "> ", h.headers(flatten(st.RequestHeader)))
		if len(st.RequestBody) > 0 {
			fmt.Fprintf(w, ">\n%s", indentBody("> ", h.hide(bodyText(st.RequestBody, limit, int64(len(st.RequestBody)), false))))
		}
		if st.Status == 0 {
			fmt.Fprintf(w, "%s %s\n", paint("31", "x"), h.hide(st.Err))
		} else {
			status := fmt.Sprintf("< %s %d %s", st.Proto, st.Status, http.StatusText(st.Status))
			switch {
			case st.Status >= 500:
				status = paint("31", status)
			case st.Status >= 400:
				status = paint("33", status)
			default:
				status = paint("32", status)
			}
			fmt.Fprintln(w, status)
			writeHeaderLines(w, "< ", h.headers(flatten(st.ResponseHeader)))
			if len(st.ResponseBody) > 0 {
				fmt.Fprintf(w, "<\n%s", indentBody("< ", h.hide(bodyText(st.ResponseBody, limit, st.ResponseSize, st.Cut))))
			}
			if st.Err != "" {
				fmt.Fprintf(w, "%s %s\n", paint("31", "x"), h.hide(st.Err))
			}
		}
		fmt.Fprintf(w, "  timing   %s\n", timingText(st.Timings))
		names := make([]string, 0, len(st.Extracted))
		for n := range st.Extracted {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(w, "  extract  %s = %s\n", n, h.hide(shorten(st.Extracted[n], 120)))
		}
		for _, n := range st.Missing {
			fmt.Fprintf(w, "  extract  %s %s\n", n, paint("33", "not found in the response (later steps get <no value>)"))
		}
		for _, c := range st.Checks {
			mark := paint("32", "pass")
			if !c.Passed {
				mark = paint("31", "FAIL")
			}
			fmt.Fprintf(w, "  check    %s  %s\n", mark, h.hide(c.Name))
			if c.Why != "" {
				fmt.Fprintf(w, "           %s\n", paint("33", c.Why))
			}
		}
		if st.Status == 401 || st.Status == 403 {
			fmt.Fprintln(w, "  hint     the server refused the credentials: check the Authorization header or token (--bearer, -H, ${env:NAME})")
		}
		if i < len(steps)-1 {
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintln(w, "Nothing was recorded. brench run (without --once) runs the load test.")
}

func timingText(t loadtest.ProbeTimings) string {
	d := func(name string, v time.Duration) string {
		if v < 0 {
			return ""
		}
		return fmt.Sprintf("%s %s  ", name, fmtDurMs(v))
	}
	s := d("dns", t.DNS) + d("connect", t.Connect) + d("tls", t.TLS) + d("ttfb", t.TTFB) + "total " + fmtDurMs(t.Total)
	switch {
	case t.Reused:
		s += "  (reused connection)"
	case t.TLSVersion != "":
		s += "  (new connection, " + t.TLSVersion + ")"
	case t.Connect >= 0:
		s += "  (new connection)"
	}
	return s
}

func fmtDurMs(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	switch {
	case ms < 10:
		return fmt.Sprintf("%.2f ms", ms)
	case ms < 100:
		return fmt.Sprintf("%.1f ms", ms)
	}
	return fmt.Sprintf("%.0f ms", ms)
}

func flatten(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = strings.Join(v, ", ")
	}
	return out
}

func writeHeaderLines(w io.Writer, prefix string, h map[string]string) {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s%s: %s\n", prefix, k, h[k])
	}
}

// bodyText is a body for the terminal: text up to limit bytes, or a note
// for binary data.
func bodyText(b []byte, limit int, size int64, cut bool) string {
	shown := b
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
		for len(shown) > 0 && !utf8.Valid(shown) {
			shown = shown[:len(shown)-1]
		}
	}
	if !utf8.Valid(shown) || strings.ContainsRune(string(shown), 0) {
		return fmt.Sprintf("(%d bytes of binary data)", size)
	}
	s := string(shown)
	if len(shown) < len(b) || cut {
		more := fmt.Sprintf("%d bytes", size)
		if cut {
			more = "more than " + more
		}
		s += fmt.Sprintf("\n… (first %d of %s; --body-limit 0 shows all)", len(shown), more)
	}
	return s
}

func indentBody(prefix, s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(prefix + strings.TrimRight(line, "\r") + "\n")
	}
	return b.String()
}

func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// onceStep is a probe step as JSON.
type onceStep struct {
	Name            string            `json:"name,omitempty"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	RequestHeaders  map[string]string `json:"requestHeaders,omitempty"`
	RequestBody     string            `json:"requestBody,omitempty"`
	Status          int               `json:"status"`
	Proto           string            `json:"proto,omitempty"`
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
	ResponseBody    string            `json:"responseBody,omitempty"`
	ResponseBytes   int64             `json:"responseBytes"`
	Error           string            `json:"error,omitempty"`
	TimingsMs       map[string]any    `json:"timingsMs"`
	Extracted       map[string]string `json:"extracted,omitempty"`
	Missing         []string          `json:"missing,omitempty"`
	Checks          []map[string]any  `json:"checks,omitempty"`
}

func onceJSON(steps []loadtest.ProbeStep, h hider, limit int) map[string]any {
	ms := func(d time.Duration) any {
		if d < 0 {
			return nil
		}
		return float64(d.Microseconds()) / 1000
	}
	out := make([]onceStep, 0, len(steps))
	ok := true
	for _, st := range steps {
		j := onceStep{Name: st.Name, Method: st.Method, URL: h.hide(st.URL), RequestHeaders: h.headers(flatten(st.RequestHeader)),
			RequestBody: h.hide(bodyText(st.RequestBody, limit, int64(len(st.RequestBody)), false)), Status: st.Status, Proto: st.Proto,
			ResponseHeaders: h.headers(flatten(st.ResponseHeader)), ResponseBytes: st.ResponseSize, Error: h.hide(st.Err), Missing: st.Missing,
			TimingsMs: map[string]any{"dns": ms(st.Timings.DNS), "connect": ms(st.Timings.Connect), "tls": ms(st.Timings.TLS), "ttfb": ms(st.Timings.TTFB), "total": ms(st.Timings.Total), "reused": st.Timings.Reused}}
		if len(st.RequestBody) == 0 {
			j.RequestBody = ""
		}
		if len(st.ResponseBody) > 0 {
			j.ResponseBody = h.hide(bodyText(st.ResponseBody, limit, st.ResponseSize, st.Cut))
		}
		if len(st.Extracted) > 0 {
			j.Extracted = map[string]string{}
			for k, v := range st.Extracted {
				j.Extracted[k] = h.hide(v)
			}
		}
		for _, c := range st.Checks {
			jc := map[string]any{"name": h.hide(c.Name), "passed": c.Passed}
			if c.Why != "" {
				jc["why"] = c.Why
			}
			j.Checks = append(j.Checks, jc)
			ok = ok && c.Passed
		}
		ok = ok && st.Err == ""
		out = append(out, j)
	}
	return map[string]any{"ok": ok, "steps": out}
}
