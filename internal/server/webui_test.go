package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// runWebModule copies web/js and web/fixtures into a temp dir marked as an ES
// module package and runs script there with node, after stubbing the few
// globals the modules touch at load time. The script imports modules as
// './js/<name>.js'. Skips without node.
func runWebModule(t *testing.T, script string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	for _, sub := range []string{"js", "fixtures"} {
		src := filepath.Join("..", "..", "web", sub)
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(src, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, sub, e.Name()), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stub := `globalThis.document = { addEventListener() {}, querySelector() { return null; }, querySelectorAll() { return []; }, getElementById() { return null; } };
globalThis.location = { origin: 'http://127.0.0.1:8080', search: '', pathname: '/' };
import { readFileSync } from 'node:fs';
const fixture = (n) => JSON.parse(readFileSync(new URL('./fixtures/' + n + '.json', import.meta.url), 'utf8'));
`
	path := filepath.Join(dir, "check.mjs")
	if err := os.WriteFile(path, []byte(stub+script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, path)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v\n%s%s", err, out.String(), errb.String())
	}
	return strings.TrimSpace(out.String())
}

// The report's "In plain words" panel renders internal/insights' reading
// (the server's result.insights) and never judges the numbers itself: the
// verdict, trust and findings in the page are the Go ones, and the "What
// next" actions follow the finding ids.
func TestWebPlainSummary(t *testing.T) {
	fx := loadFixture(t)
	lat := models.LatencyStats{Count: 12000, P50: 2, P90: 2.4, P95: 2.6, P99: 3, P999: 4, Max: 5}
	good := models.FinalResult{SchemaVersion: 2, DurationSec: 60, WarmupSec: 5, Throughput: 200, TargetRPS: 200, SuccessRate: 100,
		Test: models.Test{Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://x/", Method: "GET",
			Executor: models.ExecutorConstantRate, RequestsPerSecond: 200, Workers: 32, DurationSeconds: 60, WarmupSeconds: 5}},
		Metrics:     models.MetricsSnapshot{TotalRequests: 12000, SuccessfulRequests: 12000},
		Latency:     lat,
		ServiceTime: &lat,
		StatusCodes: map[int]int64{200: 12000},
		Omission: &models.OmissionReport{Executor: models.ExecutorConstantRate, Corrected: true,
			ServiceP99Ms: 3, CorrectedP99Ms: 3, Verdict: "No hidden queueing."}}
	closed := models.FinalResult{SchemaVersion: 2, DurationSec: 5, Throughput: 16, SuccessRate: 100,
		Test:    models.Test{Status: models.StatusCompleted, Config: models.TestConfig{URL: "http://x/", Method: "GET", Executor: models.ExecutorClosed, Workers: 4, DurationSeconds: 5}},
		Metrics: models.MetricsSnapshot{TotalRequests: 80, SuccessfulRequests: 80},
		Latency: models.LatencyStats{Count: 80, P50: 2, P99: 9, Max: 12}}
	reps := map[string]any{}
	for name, r := range map[string]models.FinalResult{"fixture": fx, "good": good, "closed": closed} {
		reps[name] = map[string]any{"result": r, "rep": insights.Analyze(r)}
	}
	in, _ := json.Marshal(reps)
	got := runWebModule(t, `
const { normalize } = await import('./js/normalize.js');
const { reading, whatNext, applyPatch } = await import('./js/summary.js');
const R = JSON.parse(Buffer.from('`+base64.StdEncoding.EncodeToString(in)+`', 'base64').toString('utf8'));
const out = {};
for (const k of Object.keys(R)) {
  const v = normalize(R[k].result);
  const s = reading(R[k].rep);
  out[k] = { verdict: s.verdict, level: s.trust.level, name: s.trust.name, why: s.trust.why, tone: s.tone, ids: s.findings.map((f) => f.id), titles: s.findings.map((f) => f.title),
    next: whatNext(v, R[k].rep).map((n) => n.id + ':' + JSON.stringify(n.patch || {})) };
}
const g = normalize(R.good.result);
const push = whatNext(g, R.good.rep).find((n) => n.id === 'push');
out.push = push ? applyPatch({ requestsPerSecond: 200, workers: 32 }, push.patch).requestsPerSecond : 0;
// a result that already carries insights (the API's /results) is read as is
const withRep = normalize({ ...R.good.result, insights: R.good.rep });
out.carried = !!withRep.insights && withRep.insights.verdict === R.good.rep.verdict;
// no reading: nothing is invented
out.none = reading(null) === null && reading({}) === null;
// every request failed: one action, fix the target
const dead = JSON.parse(JSON.stringify(R.closed.result));
dead.metrics.successfulRequests = 0; dead.metrics.failedRequests = 80; dead.successRate = 0;
out.dead = whatNext(normalize(dead), R.closed.rep).map((n) => n.id);
// the demo target is always called out
out.demo = reading(R.good.rep, { demo: true }).notes.some((x) => /demo target/.test(x));
process.stdout.write(JSON.stringify(out));`)
	type one struct {
		Verdict, Level, Name, Why, Tone string
		IDs                             []string
		Titles                          []string
		Next                            []string
	}
	var r struct {
		Fixture, Good, Closed one
		Push                  int
		Carried, None, Demo   bool
		Dead                  []string
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	for name, o := range map[string]one{"fixture": r.Fixture, "good": r.Good, "closed": r.Closed} {
		var src models.FinalResult
		switch name {
		case "fixture":
			src = fx
		case "good":
			src = good
		default:
			src = closed
		}
		rep := insights.Analyze(src)
		if o.Verdict != rep.Verdict || o.Name != string(rep.Trust) || o.Why != rep.TrustWhy || len(o.IDs) != len(rep.Findings) {
			t.Errorf("%s: page reading differs from insights:\npage %+v\ngo   %+v", name, o, rep)
			continue
		}
		for i, f := range rep.Findings {
			if o.IDs[i] != f.ID || o.Titles[i] != f.Title {
				t.Errorf("%s: finding %d is %s %q, insights says %s %q", name, i, o.IDs[i], o.Titles[i], f.ID, f.Title)
			}
		}
	}
	if r.Good.Tone != "good" || r.Good.Level != "solid" {
		t.Errorf("healthy run: %+v", r.Good)
	}
	if len(r.Good.Next) == 0 || !strings.HasPrefix(r.Good.Next[0], "push:") || r.Push != 400 {
		t.Errorf("healthy run should suggest pushing to 400/s first: %v, %d", r.Good.Next, r.Push)
	}
	if !strings.Contains(strings.Join(r.Good.Next, " "), `gate:{"slo":"p99<`) {
		t.Errorf("healthy run should offer an SLO: %v", r.Good.Next)
	}
	if r.Closed.Level != "weak" || r.Closed.Tone == "good" {
		t.Errorf("80 requests must not read as trustworthy: %+v", r.Closed)
	}
	if len(r.Closed.Next) == 0 || !strings.HasPrefix(r.Closed.Next[0], `fixed:{"executor":"constant-rate","requestsPerSecond":13`) {
		t.Errorf("closed run should suggest a fixed rate at 80%% of 16/s first: %v", r.Closed.Next)
	}
	if !r.Carried || !r.None || !r.Demo {
		t.Errorf("carried=%v none=%v demo=%v", r.Carried, r.None, r.Demo)
	}
	if len(r.Dead) != 1 || r.Dead[0] != "rerun" {
		t.Errorf("all-failed run: %v", r.Dead)
	}
}

// The terminal line is only ever a command that repeats the setup: gates and
// scenarios have no flags, so those setups point at a config file, and the
// file is a TestConfig the CLI's strict loader accepts.
func TestWebCliAndConfigFile(t *testing.T) {
	got := runWebModule(t, `
const c = await import('./js/config.js');
const base = { url: 'http://127.0.0.1:18090/', method: 'GET', headers: {}, body: '', executor: 'constant-rate', requestsPerSecond: 50, workers: 50, durationSeconds: 10, warmupSeconds: 2, rampUpSeconds: 0, timeoutSeconds: 10 };
const out = {
  plain: c.cliCommand(base, { fromForm: false }),
  gated: c.cliCommand({ ...base, assertions: { maxP99Ms: 40, requireStatus: { 200: true } } }, { fromForm: false }),
  grpc: c.cliCommand({ ...base, url: 'api.example.com:443', protocol: 'grpc', grpc: { method: 'pkg.S/M', connections: 4 } }, { fromForm: false }),
  file: c.configFileText({ ...base, name: 'x', maxDialsPerSec: -1, assertions: { maxP99Ms: 40, minSuccessRate: 99, requireStatus: { 200: true, 204: true } },
    scenario: { mode: 'sequence', cookies: true, steps: [{ method: 'GET', url: 'http://127.0.0.1:18090/', headers: { 'X-A': '1' }, extract: { loc: 'header:Location' } }] } }),
  status: [c.parseStatusList('200, 201 204,200'), c.parseStatusList('200,abc'), c.parseStatusList('99'), c.parseStatusList('')],
  preset: c.PRESETS.map((p) => p.id),
};
process.stdout.write(JSON.stringify(out));`)
	var r struct {
		Plain, Gated, Grpc, File string
		Status                   []struct {
			Codes []int
			Bad   string
		}
		Preset []string
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if r.Plain != "brench run http://127.0.0.1:18090/ --rate 50 -d 10s --warmup 2s --allow-loopback" {
		t.Errorf("plain: %s", r.Plain)
	}
	if !strings.HasPrefix(r.Gated, "brench run -f brench.json --allow-loopback") {
		t.Errorf("gated: %s", r.Gated)
	}
	if !strings.Contains(r.Grpc, "brench grpc api.example.com:443 --method pkg.S/M") || !strings.Contains(r.Grpc, "--connections 4") {
		t.Errorf("grpc: %s", r.Grpc)
	}
	dec := json.NewDecoder(strings.NewReader(r.File))
	dec.DisallowUnknownFields() // the same rule as brench run -f file.json
	var cfg models.TestConfig
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("config file does not load as a TestConfig: %v\n%s", err, r.File)
	}
	if cfg.Assertions == nil || !cfg.Assertions.RequireStatus[204] || cfg.Assertions.MinSuccessRate != 99 || cfg.Scenario == nil || !cfg.Scenario.Cookies ||
		cfg.Scenario.Steps[0].Headers["X-A"] != "1" || cfg.MaxDialsPerSec != -1 {
		t.Errorf("config file lost fields: %+v", cfg)
	}
	if len(r.Status) != 4 || len(r.Status[0].Codes) != 3 || r.Status[0].Bad != "" || r.Status[1].Bad != "abc" || r.Status[2].Bad != "99" || len(r.Status[3].Codes) != 0 {
		t.Errorf("parseStatusList: %+v", r.Status)
	}
	if strings.Join(r.Preset, ",") != "quick,steady,limit,ramp" {
		t.Errorf("presets: %v", r.Preset)
	}
}

// The compare form's header box and its brench vs line.
func TestWebCompareHeaderLines(t *testing.T) {
	got := runWebModule(t, `
const { readHeaderLines } = await import('./js/compare.js');
process.stdout.write(JSON.stringify([readHeaderLines('Authorization: Bearer a:b\n\nX-Id:  7 '), readHeaderLines('oops')]));`)
	if got != `[{"headers":{"Authorization":"Bearer a:b","X-Id":"7"},"bad":""},{"headers":{},"bad":"oops"}]` {
		t.Fatalf("readHeaderLines: %s", got)
	}
}

// Every field marked data-help has a note in HELP (hints.js), so no (?) opens empty.
func TestWebHelpKeys(t *testing.T) {
	got := runWebModule(t, `
const { HELP } = await import('./js/hints.js');
process.stdout.write(Object.keys(HELP).filter((k) => HELP[k].length === 2 && HELP[k].every((s) => s.length > 10)).join(','));`)
	have := map[string]bool{}
	for _, k := range strings.Split(got, ",") {
		have[k] = true
	}
	re := regexp.MustCompile(`data-help="([A-Za-z0-9]+)"`)
	n := 0
	for _, f := range []string{"index.html", "js/config.js", "js/proto.js", "js/compare.js"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "web", f))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			n++
			if !have[m[1]] {
				t.Errorf("%s: data-help=%q has no complete HELP entry", f, m[1])
			}
		}
	}
	if n < 25 {
		t.Errorf("only %d fields have help; every run-form field should", n)
	}
}

// A run that did not start says what usually fixes it.
func TestWebErrorFix(t *testing.T) {
	got := runWebModule(t, `
const { errorFix } = await import('./js/live.js');
process.stdout.write(JSON.stringify(['127.0.0.1 is a private or loopback address', 'server answered 429', 'could not reach the brench server', 'bad json'].map(errorFix)));`)
	var fixes []string
	if err := json.Unmarshal([]byte(got), &fixes); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if !strings.Contains(fixes[0], "--allow-private") || !strings.Contains(fixes[1], "10 runs") || !strings.Contains(fixes[2], "not answering") || fixes[3] != "" {
		t.Fatalf("errorFix: %q", fixes)
	}
}

// Doubling the rate of a run whose in-flight cap brench picked (the old rate)
// must not keep that cap: the new rate gets its own.
func TestWebPatchResetsAutoInFlight(t *testing.T) {
	got := runWebModule(t, `
const { applyPatch } = await import('./js/summary.js');
const auto = applyPatch({ requestsPerSecond: 20, maxInFlight: 20, workers: 20 }, { requestsPerSecond: 40 });
const own = applyPatch({ requestsPerSecond: 20, maxInFlight: 5, workers: 5 }, { requestsPerSecond: 40 });
const gate = applyPatch({ assertions: { maxErrorRate: 2 } }, { assertions: { maxP99Ms: 50 } });
process.stdout.write(JSON.stringify([auto.maxInFlight ?? null, auto.workers, own.maxInFlight, gate.assertions]));`)
	if got != `[null,40,5,{"maxErrorRate":2,"maxP99Ms":50}]` {
		t.Fatalf("applyPatch: %s", got)
	}
}

// The form's stages and SLO fields use brench run's syntax, and the copied
// command carries them (gates become --slo checks with the same meaning), so
// only a status-code gate or a scenario still needs a config file.
func TestWebStagesAndSLOCommand(t *testing.T) {
	got := runWebModule(t, `
const c = await import('./js/config.js');
const base = { url: 'https://api.example.com/', method: 'GET', headers: {}, body: '', executor: 'constant-rate', requestsPerSecond: 200, workers: 200, durationSeconds: 40, timeoutSeconds: 10 };
const out = {
  st: c.parseStages('20s:200, 1m:200 ,30s:0'),
  bad: c.parseStages('20s-200').error || '',
  zero: c.parseStages('10s:0').error || '',
  text: c.stagesText([{ durationSeconds: 20, rate: 200 }, { durationSeconds: 60, rate: 0 }]),
  staged: c.cliCommand({ ...base, stages: [{ durationSeconds: 20, rate: 200 }, { durationSeconds: 20, rate: 200 }] }, { fromForm: false }),
  slo: c.cliCommand({ ...base, slo: 'p99<200ms', assertions: { maxP99Ms: 300, maxErrorRate: 1 } }, { fromForm: false }),
  status: c.cliCommand({ ...base, assertions: { requireStatus: { 200: true } } }, { fromForm: false }),
};
process.stdout.write(JSON.stringify(out));`)
	var r struct {
		St struct {
			Stages []models.Stage
		}
		Bad, Zero, Text, Staged, SLO, Status string
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if len(r.St.Stages) != 3 || r.St.Stages[1].DurationSeconds != 60 || r.St.Stages[2].Rate != 0 {
		t.Errorf("stages = %+v", r.St.Stages)
	}
	if r.Bad == "" || r.Zero == "" || r.Text != "20s:200,60s:0" {
		t.Errorf("bad=%q zero=%q text=%q", r.Bad, r.Zero, r.Text)
	}
	if !strings.Contains(r.Staged, "--stages 20s:200,20s:200") || strings.Contains(r.Staged, "--rate") || strings.Contains(r.Staged, " -d ") {
		t.Errorf("staged command: %s", r.Staged)
	}
	if !strings.Contains(r.SLO, "--slo 'p99<200ms,p99<=300ms,error-rate<=1%'") || strings.Contains(r.SLO, "-f brench.json") {
		t.Errorf("slo command: %s", r.SLO)
	}
	if !strings.Contains(r.Status, "-f brench.json") {
		t.Errorf("a status-code gate needs the config file: %s", r.Status)
	}
}

// History hides credentials (loadtest.RedactCredentials); a rerun must not
// send the placeholders as real values: the UI finds them and drops them.
func TestWebRerunDropsRedactedCredentials(t *testing.T) {
	cfg := loadtest.RedactCredentials(models.TestConfig{URL: "http://alice:pw@127.0.0.1:1/x?api_key=s3cret&q=1", Method: "GET",
		Headers: map[string]string{"Authorization": "Bearer tok", "Cookie": "sid=1", "Accept": "application/json"},
		TLS:     &models.TLSOptions{CAPEM: "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n", SNI: "api.internal"}})
	b, _ := json.Marshal(cfg)
	got := runWebModule(t, `
const c = await import('./js/config.js');
const cfg = JSON.parse(Buffer.from('`+base64.StdEncoding.EncodeToString(b)+`', 'base64').toString('utf8'));
const clean = c.withoutRedacted(cfg);
process.stdout.write(JSON.stringify({ parts: c.redactedParts(cfg).map((p) => p.name), clean: { url: clean.url, headers: clean.headers, tls: clean.tls }, none: c.redactedParts({ url: 'http://x/', headers: { A: 'b' } }).length }));`)
	var r struct {
		Parts []string
		Clean struct {
			URL     string
			Headers map[string]string
			TLS     *models.TLSOptions
		}
		None int
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	all := strings.Join(r.Parts, ",")
	for _, want := range []string{"Authorization", "Cookie", "URL login", "URL secret query value", "CA certificate"} {
		if !strings.Contains(all, want) {
			t.Errorf("redacted parts %q lack %q", all, want)
		}
	}
	if r.Clean.TLS == nil || r.Clean.TLS.CAPEM != "" || r.Clean.TLS.SNI != "api.internal" {
		t.Errorf("clean tls = %+v, want the stored CA's placeholder dropped and sni kept", r.Clean.TLS)
	}
	if _, ok := r.Clean.Headers["Authorization"]; ok || r.Clean.Headers["Accept"] != "application/json" || strings.Contains(r.Clean.URL, "redacted@") {
		t.Errorf("clean = %+v", r.Clean)
	}
	if r.None != 0 {
		t.Errorf("a clean setup reported %d hidden parts", r.None)
	}
}
