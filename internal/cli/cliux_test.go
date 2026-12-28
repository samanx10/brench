package cli

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// ctServer records the Content-Type of each request it sees.
func ctServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Content-Type"))
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

func TestTemplateTyposAreUsageErrors(t *testing.T) {
	srv := target(t)
	csv := writeFile(t, "users.csv", "name,qty\nalice,1\n")
	usage(t, `users.csv has no column "nam" (columns: name, qty); did you mean {{.Data.name}}?`,
		srv.URL+"/?u={{.Data.nam}}", "--data", csv, "-n", "1", "--allow-private")
	usage(t, "this run has no test data", srv.URL+"/?u={{.Data.name}}", "-n", "1", "--allow-private")
	usage(t, "has a template that does not parse", srv.URL+"/?u={{.Data.name", "--data", csv, "-n", "1", "--allow-private")
}

func TestBodyContentType(t *testing.T) {
	csv := writeFile(t, "rows.csv", "name,qty\nalice,1\n")
	png := writeFile(t, "logo.png", "\x89PNG\r\n\x1a\n\x00\x00")
	blob := writeFile(t, "blob.dat", "\x00\xff\xfe binary")
	for _, tc := range []struct {
		name string
		args []string
		want string
		note string
	}{
		{"json", []string{"-b", `{"a":1}`}, "application/json", ""},
		{"form", []string{"-b", "a=b&c=d"}, "application/x-www-form-urlencoded", "the body is not JSON"},
		{"text", []string{"-b", "hello there"}, "text/plain; charset=utf-8", "the body is not JSON"},
		{"csv file", []string{"-b", "@" + csv}, "text/csv; charset=utf-8", "by the file's extension"},
		{"png file", []string{"--body-file", png}, "image/png", "by the file's extension"},
		{"binary file", []string{"-b", "@" + blob}, "application/octet-stream", "the body is binary"},
		{"explicit header wins", []string{"-b", "a=b", "-H", "content-type: text/x-mine"}, "text/x-mine", ""},
		// what -b '{"name":"ada"}' becomes in Windows PowerShell 5.1
		{"json without quotes", []string{"-b", `{name:ada,n:1}`}, "application/json", "looks like JSON but is not valid JSON; Windows PowerShell 5.1"},
		{"json with a template", []string{"-b", `{"id":{{uuid}}}`}, "application/json", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, seen := ctServer(t)
			_, code, errs := runJSON(t, append([]string{srv.URL, "-X", "POST", "-n", "1"}, tc.args...)...)
			if code != ExitOK {
				t.Fatalf("exit %d\n%s", code, errs)
			}
			if got := seen(); len(got) == 0 || got[0] != tc.want {
				t.Fatalf("sent Content-Type %v, want %q", got, tc.want)
			}
			if tc.note == "" && (strings.Contains(errs, "sending Content-Type") || strings.Contains(errs, "not valid JSON")) {
				t.Fatalf("unexpected note:\n%s", errs)
			}
			if tc.note != "" && !strings.Contains(errs, tc.note) {
				t.Fatalf("no note %q:\n%s", tc.note, errs)
			}
		})
	}
}

func TestFailVerdictAndExit(t *testing.T) {
	base := func(url string) models.FinalResult {
		r := models.FinalResult{}
		r.Test.Status = models.StatusCompleted
		r.Test.Config.URL = url
		r.Metrics.TotalRequests = 50
		return r
	}
	allFailed := func(url string, errs map[string]int64, codes map[int]int64) models.FinalResult {
		r := base(url)
		r.Metrics.FailedRequests = 50
		r.Errors, r.StatusCodes = errs, codes
		return r
	}
	checks := base("http://x/")
	checks.SuccessRate = 100
	checks.Checks = []models.CheckStat{{Name: "status is 2xx", Passes: 50}, {Name: `json ok is "false"`, Fails: 50}}
	partial := base("http://x/")
	partial.Checks = []models.CheckStat{{Name: "status is 200", Passes: 49, Fails: 1}}
	for _, tc := range []struct {
		name string
		r    models.FinalResult
		want string
		code int
	}{
		{"401", allFailed("http://x/auth", nil, map[int]int64{401: 50}), `every request failed (HTTP 401): check the auth header (-H "Authorization: Bearer $TOKEN")`, ExitAssertions},
		{"refused", allFailed("http://127.0.0.1:20399/", map[string]int64{"connection refused": 50}, nil), "every request failed (connection refused): is the server running on 127.0.0.1:20399?", ExitAssertions},
		{"refused default port", allFailed("http://localhost/", map[string]int64{"connection refused": 50}, nil), "is the server running on localhost:80?", ExitAssertions},
		{"https to http", allFailed("https://127.0.0.1:8080/a?b=1", map[string]int64{"network error: http: server gave HTTP response to HTTPS client": 50}, nil), "the server speaks plain HTTP: use http://127.0.0.1:8080/a?b=1", ExitAssertions},
		{"timeout", allFailed("http://x/", map[string]int64{"timeout": 50}, nil), "raise --timeout", ExitAssertions},
		{"checks", checks, `1 of 2 checks failed on every response: json ok is "false"`, ExitAssertions},
		{"partial check", partial, "", ExitOK},
		{"fine", base("http://x/"), "", ExitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := failVerdict(tc.r)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("failVerdict = %q, want %q", got, tc.want)
			}
			if c := exitFor(tc.r, ExitOK, false); c != tc.code {
				t.Fatalf("exit %d, want %d", c, tc.code)
			}
			q := quietLine(tc.r)
			if tc.want != "" && (!strings.Contains(q, " FAILED, ") || !strings.Contains(q, tc.want)) {
				t.Fatalf("quiet line %q", q)
			}
		})
	}
	if q := quietLine(checks); !strings.Contains(q, "checks 1/2 passed") {
		t.Fatalf("quiet line has no checks: %q", q)
	}
	// Interrupted and failed runs keep their own codes.
	if c := exitFor(allFailed("http://x/", nil, map[int]int64{500: 50}), ExitOK, true); c != ExitInterrupted {
		t.Fatalf("interrupted: %d", c)
	}
}

func TestEveryRequestFailedExitsOne(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{srv.URL, "-n", "5", "-q", "--allow-private"})
	if code != ExitAssertions {
		t.Fatalf("exit %d, want 1\n%s%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "FAILED") || !strings.Contains(out.String(), "check the auth header") {
		t.Fatalf("quiet line:\n%s", out)
	}
}

func TestPreflightAddrs(t *testing.T) {
	steps := func(urls ...string) *models.Scenario {
		s := &models.Scenario{}
		for _, u := range urls {
			s.Steps = append(s.Steps, models.Step{URL: u})
		}
		return s
	}
	for _, tc := range []struct {
		name string
		cfg  models.TestConfig
		o    runOptions
		want string
	}{
		{"http default port", models.TestConfig{URL: "http://api.example.com/x"}, runOptions{}, "api.example.com:80"},
		{"https", models.TestConfig{URL: "https://api.example.com/x"}, runOptions{}, "api.example.com:443"},
		{"port and template", models.TestConfig{URL: "http://127.0.0.1:8080/u/{{.Data.id}}"}, runOptions{}, "127.0.0.1:8080"},
		{"ipv6", models.TestConfig{URL: "http://[::1]:9/"}, runOptions{}, "[::1]:9"},
		{"ws", models.TestConfig{URL: "wss://h.example/ws"}, runOptions{}, "h.example:443"},
		{"scenario hosts once", models.TestConfig{URL: "http://a.example/", Scenario: steps("http://a.example/1", "", "http://b.example:81/")}, runOptions{}, "a.example:80 b.example:81"},
		{"proxy flag", models.TestConfig{URL: "http://a.example/"}, runOptions{set: map[string]bool{"proxy": true}}, ""},
		{"connect-to flag", models.TestConfig{URL: "http://a.example/"}, runOptions{connectTo: stringList{"a.example:80:b:80"}}, ""},
		{"config proxy", models.TestConfig{URL: "http://a.example/", Connection: &models.ConnectionOptions{Proxy: "env"}}, runOptions{}, ""},
		{"unknown scheme", models.TestConfig{URL: "grpc://h.example/"}, runOptions{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(preflightAddrs(tc.cfg, tc.o), " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDeadTarget(t *testing.T) {
	snap := func(elapsed float64, total, failed int64, errs map[string]int64, codes map[int]int64) models.MetricsSnapshot {
		return models.MetricsSnapshot{ElapsedSeconds: elapsed, TotalRequests: total, FailedRequests: failed, Errors: errs, StatusCodes: codes}
	}
	for _, tc := range []struct {
		name string
		s    models.MetricsSnapshot
		top  string
		dead bool
	}{
		{"refused for 3 s", snap(3.1, 900, 900, map[string]int64{"connection refused": 900}, map[int]int64{0: 900}), "connection refused", true},
		{"too early", snap(2.9, 900, 900, map[string]int64{"connection refused": 900}, nil), "", false},
		{"warmup", models.MetricsSnapshot{Phase: "warmup", ElapsedSeconds: 9, TotalRequests: 5, FailedRequests: 5, Errors: map[string]int64{"connection refused": 5}}, "", false},
		{"one success", snap(5, 900, 899, map[string]int64{"connection refused": 899}, map[int]int64{200: 1}), "", false},
		{"HTTP errors are a live server", snap(5, 900, 900, nil, map[int]int64{503: 900}), "", false},
		{"timeouts may be a slow server", snap(5, 10, 10, map[string]int64{"timeout": 10}, nil), "", false},
		{"mixed connection kinds", snap(5, 10, 10, map[string]int64{"connection refused": 4, "connection reset": 6}, nil), "connection reset", true},
		{"nothing sent", snap(5, 0, 0, nil, nil), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top, dead := deadTarget(tc.s)
			if top != tc.top || dead != tc.dead {
				t.Fatalf("deadTarget = %q, %v; want %q, %v", top, dead, tc.top, tc.dead)
			}
		})
	}
}

func TestPreflightStopsADeadTarget(t *testing.T) {
	// A port nothing listens on: a listener closed at once.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String() + "/"
	ln.Close()

	a, out, errb, _ := testApp(t)
	start := time.Now()
	code := a.Main([]string{dead, "-d", "30s", "--allow-private", "--no-live"})
	if code != ExitRunFailed {
		t.Fatalf("exit %d, want 3\n%s%s", code, out, errb)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %v: the run went ahead", time.Since(start))
	}
	if s := errb.String(); !strings.Contains(s, "cannot connect to "+ln.Addr().String()) || !strings.Contains(s, "Nothing was sent") || !strings.Contains(s, "--no-preflight") {
		t.Fatalf("stderr:\n%s", s)
	}

	// --no-preflight: the run goes ahead (and every request fails: exit 1).
	a, out, errb, _ = testApp(t)
	if code := a.Main([]string{dead, "-n", "5", "--allow-private", "--no-live", "--no-preflight"}); code != ExitAssertions {
		t.Fatalf("--no-preflight: exit %d, want 1\n%s%s", code, out, errb)
	}

	// The check is injectable and sees each target once.
	srv := target(t)
	var dialed []string
	a, _, errb, _ = testApp(t)
	a.preflightDial = func(_ context.Context, addr string, _ models.Limits) error { dialed = append(dialed, addr); return nil }
	if code := a.Main([]string{srv.URL, "-n", "2", "--allow-private", "--no-live"}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if len(dialed) != 1 || dialed[0] != strings.TrimPrefix(srv.URL, "http://") {
		t.Fatalf("dialed %v", dialed)
	}
}

func TestEarlyStopOnConnectionErrors(t *testing.T) {
	// A TLS URL against a plain-HTTP server: the port is open, so the
	// connect check passes, and then every request fails to connect.
	srv := target(t)
	a, out, errb, _ := testApp(t)
	start := time.Now()
	code := a.Main([]string{"https://" + strings.TrimPrefix(srv.URL, "http://") + "/", "-d", "30s", "--allow-private", "--no-live", "-c", "2"})
	if code != ExitRunFailed {
		t.Fatalf("exit %d, want 3\n%s%s", code, out, errb)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("took %v, want an early stop", took)
	}
	if !strings.Contains(out.String(), "stopped early: the first 3 s were all connection errors") ||
		!strings.Contains(out.String(), "use http://127.0.0.1") {
		t.Fatalf("report:\n%s", out)
	}
	if !strings.Contains(errb.String(), "brench: stopped early") {
		t.Fatalf("stderr:\n%s", errb)
	}
}

func TestProgressHeaderForCountRuns(t *testing.T) {
	for _, tc := range []struct {
		count int64
		want  string
		not   string
	}{
		{0, "measuring 10 s", "requests (at most"},
		{50, "50 requests (at most 10 s)", "measuring"},
		{1, "1 request (at most 10 s)", "measuring"},
	} {
		a, _, errb, _ := testApp(t)
		p := a.newProgress(models.TestConfig{URL: "http://x/", Workers: 2, DurationSeconds: 10}, false, true, time.Now())
		p.count = tc.count
		p.start()
		if s := errb.String(); !strings.Contains(s, tc.want) || strings.Contains(s, tc.not) {
			t.Errorf("count %d: header\n%s\nwant %q, not %q", tc.count, s, tc.want, tc.not)
		}
		errb.Reset()
		if tc.count > 0 {
			p.update(models.MetricsSnapshot{Phase: "measure", TotalRequests: 7})
			if s := errb.String(); !strings.Contains(s, "7/"+fmtInt(tc.count)) {
				t.Errorf("count %d: progress %q", tc.count, s)
			}
		}
	}
}

func TestSchemeForBareHost(t *testing.T) {
	for in, want := range map[string]string{
		"localhost:20200":      "http://",
		"localhost":            "http://",
		"127.0.0.1:8080/items": "http://",
		"192.168.1.10":         "http://",
		"[::1]:3000":           "http://",
		"app.local:80":         "http://",
		"api.example.com":      "https://",
		"api.example.com:443":  "https://",
		"api.example.com:8080": "http://",
		"localhost:8443":       "https://",
		"api.example.com/v1/x": "https://",
	} {
		if got := schemeFor(in); got != want {
			t.Errorf("schemeFor(%q) = %q, want %q", in, got, want)
		}
	}
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"localhost:20200"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "brench http://localhost:20200") {
		t.Fatalf("stderr:\n%s", errb)
	}
}

func TestGateProgressLine(t *testing.T) {
	r := models.FinalResult{Throughput: 25812.4, Latency: models.LatencyStats{P50: 0.336, P99: 0.91}}
	r.Test.Status = models.StatusCompleted
	r.Test.Config.URL = "http://x/"
	r.Metrics.TotalRequests = 25812
	got := gateProgress(r)
	if got != "25,812 req/s  p50 0.336 ms  p99 0.910 ms  0 errors" {
		t.Fatalf("gateProgress = %q", got)
	}
	if strings.Contains(got, "brench:") {
		t.Fatal("nested prefix")
	}
	r.Metrics.FailedRequests = 25812
	r.StatusCodes = map[int]int64{401: 25812}
	if got := gateProgress(r); !strings.Contains(got, "FAILED: every request failed (HTTP 401)") {
		t.Fatalf("failed round: %q", got)
	}
}

func TestReportNoise(t *testing.T) {
	// one request: singular, and never "in 0 s"
	r := models.FinalResult{DurationSec: 0.002, Throughput: 500, Latency: models.LatencyStats{Count: 1, P50: 1.3, P99: 1.3}, SuccessRate: 100}
	r.Test.Status = models.StatusCompleted
	r.Test.Config.URL = "http://x/"
	r.Metrics.TotalRequests = 1
	if q := quietLine(r); !strings.Contains(q, "1 request in under 0.01 s") {
		t.Fatalf("quiet line %q", q)
	}
	// the closed-loop section names the p99 the Latency section printed
	c := fixtureClosedScenario()
	c.Omission = &models.OmissionReport{Executor: models.ExecutorClosed, Verdict: "Closed-loop run: p99 9.99 ms is service time only. When ..."}
	var b strings.Builder
	RenderReport(&b, c, ReportOptions{})
	if strings.Contains(b.String(), "9.99 ms") || !strings.Contains(b.String(), "Closed-loop run: p99 "+fmtMs(c.Latency.P99)) {
		t.Fatalf("closed-loop section:\n%s", b.String())
	}
	if strings.Contains(b.String(), "--rate N") {
		t.Fatalf("literal --rate N:\n%s", b.String())
	}
}

func TestQuietRunSaysWhatItWrote(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	j, h := dir+"/r.json", dir+"/r.html"
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{srv.URL, "-n", "3", "-q", "--allow-private", "--json", j, "--html", h}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if !strings.Contains(errb.String(), "wrote "+j+", "+h) {
		t.Fatalf("stderr:\n%s", errb)
	}
}

func TestProtoFlagAliases(t *testing.T) {
	own, rest, err := takeProtoFlags([]string{"h:1", "--message", `{"a":1}`, "-k", "-c", "2"}, grpcFlags)
	if err != nil || own["data"] != `{"a":1}` || own["insecure"] != "true" || strings.Join(rest, " ") != "h:1 -c 2" {
		t.Fatalf("grpc: own %v rest %v err %v", own, rest, err)
	}
	if _, _, err := takeProtoFlags([]string{"--data", "{}", "--message", "{}"}, grpcFlags); err == nil {
		t.Fatal("--data and --message together should be refused as given twice")
	}
	// ws has its own --message: never rewritten to --data
	own, _, err = takeProtoFlags([]string{"ws://h/", "--message", "hi"}, wsFlags)
	if err != nil || own["message"] != "hi" || own["data"] != "" {
		t.Fatalf("ws: %v %v", own, err)
	}
}

func TestVsDurationSetsTheRound(t *testing.T) {
	a, b := target(t), target(t)
	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"vs", a.URL, b.URL, "-d", "1s", "--rounds", "3", "--allow-private", "--no-live", "-o", "json"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if !strings.Contains(errb.String(), "-d sets each round in vs: 1s per side per round") {
		t.Fatalf("stderr:\n%s", errb)
	}
	if !strings.Contains(out.String(), `"roundSeconds": 1`) {
		t.Fatalf("json:\n%s", out.String()[:min(out.Len(), 800)])
	}
}

func TestHelpListsAliases(t *testing.T) {
	for _, tc := range []struct{ topic, want string }{
		{"serve", "--history PATH is the same"},
		{"mcp", "(also --history P)"},
		{"grpc", "-k, --insecure"},
		{"grpc", "--message JSON is the same"},
		{"vs", "-d D means the same in vs"},
	} {
		a, out, errb, _ := testApp(t)
		a.Main([]string{"help", tc.topic})
		// help pages wrap at 80 columns: compare the words, not the lines
		if !strings.Contains(strings.Join(strings.Fields(out.String()+errb.String()), " "), tc.want) {
			t.Errorf("brench help %s lacks %q", tc.topic, tc.want)
		}
	}
}

func TestUnknownHelpTopicListsEveryTopic(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"help", "nope"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	aliases := map[string]bool{"check": true, "trace": true, "arrival": true} // other names of checks and tracing
	for k := range featureTopics {
		if !aliases[k] && !strings.Contains(errb.String(), k) {
			t.Errorf("topic %q missing from:\n%s", k, errb)
		}
	}
	if !strings.Contains(errb.String(), "trends") || !strings.Contains(errb.String(), "quickstart (or demo)") {
		t.Fatalf("stderr:\n%s", errb)
	}
	if len(topicOrder) != len(featureTopics)-len(aliases)+1 { // topicOrder adds glossary
		t.Fatalf("topicOrder %v out of step with featureTopics", topicOrder)
	}
}

func TestCurlQuotedCommandThenFlags(t *testing.T) {
	srv := target(t)
	a, out, errb, _ := testApp(t)
	code := a.Main([]string{"curl", "curl " + srv.URL + "/x -s -L", "-n", "5", "-q", "--allow-private"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if !strings.Contains(out.String(), "5 requests") {
		t.Fatalf("out:\n%s", out)
	}
	if got := quotedCurl([]string{"curl", "http://x", "-d", "curl is great"}); got != -1 {
		t.Fatalf("a value that starts with curl was taken for the command: %d", got)
	}
}

// vs and gate check both targets before the first round, as run does.
func TestPreflightVsAndGate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String() + "/"
	ln.Close()
	live := target(t)
	for _, argv := range [][]string{
		{"vs", live.URL, dead, "--allow-private", "--rounds", "3", "-d", "1s", "--no-live"},
		{"vs", dead, live.URL, "--allow-private", "--rounds", "3", "-d", "1s", "--no-live"},
		{"gate", "--baseline-target", dead, live.URL, "--allow-private", "-d", "1s"},
		{"gate", "--baseline-target", live.URL, dead, "--allow-private", "-d", "1s"},
	} {
		a, out, errb, _ := testApp(t)
		start := time.Now()
		if code := a.Main(argv); code != ExitRunFailed {
			t.Fatalf("%v: exit %d, want 3\n%s%s", argv, code, out, errb)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("%v: took %v, the rounds went ahead", argv, time.Since(start))
		}
		if s := errb.String(); !strings.Contains(s, "cannot connect to "+ln.Addr().String()) || !strings.Contains(s, "Nothing was sent") || !strings.Contains(s, "--no-preflight") {
			t.Fatalf("%v: stderr:\n%s", argv, s)
		}
	}
	// gate with a saved baseline checks its one target too
	a, out, errb, _ := testApp(t)
	base := filepath.Join(t.TempDir(), "base.json")
	if err := os.WriteFile(base, []byte(`{"schemaVersion":2,"latency":{"p50":1,"p99":2},"throughput":10,"metrics":{"totalRequests":10}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := a.Main([]string{"gate", "--baseline", base, dead, "--allow-private", "-d", "1s"}); code != ExitRunFailed || !strings.Contains(errb.String(), "Nothing was sent") {
		t.Fatalf("gate --baseline: exit %d\n%s%s", code, out, errb)
	}
	// --no-preflight is accepted by both and the check sees both targets
	var dialed []string
	a, out, errb, _ = testApp(t)
	a.preflightDial = func(_ context.Context, addr string, _ models.Limits) error {
		dialed = append(dialed, addr)
		return errors.New("refused")
	}
	if code := a.Main([]string{"vs", live.URL, dead, "--allow-private", "--no-preflight", "--rounds", "x"}); code != ExitUsage {
		t.Fatalf("vs --no-preflight: exit %d\n%s%s", code, out, errb)
	}
	if strings.Contains(errb.String(), "no-preflight is a brench run flag") {
		t.Fatalf("vs refused --no-preflight:\n%s", errb)
	}
	a, _, errb, _ = testApp(t)
	a.preflightDial = func(_ context.Context, addr string, _ models.Limits) error { dialed = append(dialed, addr); return nil }
	a.Main([]string{"gate", "--baseline-target", live.URL, dead, "--allow-private", "--no-preflight", "--rounds", "x"})
	if strings.Contains(errb.String(), "is a brench run flag") {
		t.Fatalf("gate refused --no-preflight:\n%s", errb)
	}
	if len(dialed) != 0 {
		t.Fatalf("--no-preflight dialed %v", dialed)
	}
}

// A bare host:port gets the scheme hint, and a local one the :PORT shorthand.
func TestUnknownHostPortHint(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"localhost:3000/health"}); code != ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if s := errb.String(); !strings.Contains(s, "brench http://localhost:3000/health") || !strings.Contains(s, "brench :3000/health is short for http://localhost:3000/health") {
		t.Fatalf("stderr:\n%s", s)
	}
	a, _, errb, _ = testApp(t)
	a.Main([]string{"example.com"})
	if s := errb.String(); !strings.Contains(s, "brench https://example.com") || strings.Contains(s, "short for") {
		t.Fatalf("stderr:\n%s", s)
	}
}

// brench run bench.yaml (k6 run script.js) points at -f, not https://bench.yaml.
func TestConfigFileWithoutDashF(t *testing.T) {
	for _, args := range [][]string{{"run", "bench.yaml"}, {"bench.yaml"}, {"run", "dir/Load.JSON"}, {"run", "-c", "5", "x.yml"}} {
		a, _, errb, _ := testApp(t)
		if code := a.Main(args); code != ExitUsage {
			t.Fatalf("%v: exit %d", args, code)
		}
		file := args[len(args)-1]
		if s := errb.String(); !strings.Contains(s, "brench run -f "+file) || strings.Contains(s, "https://") {
			t.Errorf("%v: stderr:\n%s", args, s)
		}
	}
}
