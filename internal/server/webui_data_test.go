package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// The run form's Test data and Checks sections build TestConfig.data and
// TestConfig.check the API accepts, parse --check lines like the CLI, and
// "Copy CLI" emits --check flags (inline rows need the config file).
func TestWebDataAndChecks(t *testing.T) {
	lines := []string{"status=2xx", "json=data.id", "json=data.ok=true", "contains=welcome back", "not-contains=error", "header=Content-Type~json", "max-ms=500ms", "matches=id\":\\d+", "not-matches=(?i)error"}
	lj, _ := json.Marshal(lines)
	got := runWebModule(t, `
const d = await import('./js/datachecks.js');
const c = await import('./js/config.js');
const csv = 'username,password,note\nada,demo-pass,"likes, commas"\n\ngrace,"say ""hi""",x\r\n';
const rows = d.parseDataRows(csv);
const ck = d.parseChecks(`+"`"+`# comment\n`+"`"+` + `+string(lj)+`.join('\n') + '\n{"name":"has id","json":"data.id","exists":true}');
const base = { url: 'https://api.example.com/', method: 'GET', headers: {}, body: '', executor: 'closed', workers: 2, requestsPerSecond: 0, durationSeconds: 5, timeoutSeconds: 10 };
const saved = { ...base, data: { rowCount: 2, columns: ['username', 'password'], mode: 'unique' } };
const out = {
  rows, checks: ck.checks, back: ck.checks.map(d.checkText),
  errs: [d.parseDataRows('a,b\n1').error, d.parseDataRows('a,a\n1,2').error, d.parseDataRows('a\n').error, d.parseDataRows('a\n"x').error, d.parseChecks('status').error, d.parseChecks('max-ms=fast').error, d.parseChecks('size=1').error],
  cli: c.cliCommand({ ...base, check: ck.checks.slice(0, 2) }, { fromForm: false }),
  cliData: c.cliCommand({ ...base, data: { rows: rows.rows } }, { fromForm: false }),
  cliNamed: c.cliCommand({ ...base, check: [{ name: 'x', status: '200' }] }, { fromForm: false }),
  hidden: c.redactedParts(saved), stripped: 'data' in c.withoutRedacted(saved),
  kept: 'data' in c.withoutRedacted({ ...base, data: { rows: [{ plan: 'pro' }], rowCount: 1, columns: ['plan'], public: ['plan'] } }),
};
process.stdout.write(JSON.stringify(out));`)
	var r struct {
		Rows struct {
			Rows    []map[string]string
			Columns []string
		}
		Checks                 []json.RawMessage
		Back, Errs             []string
		CLI, CLIData, CLINamed string
		Hidden                 []map[string]string
		Stripped, Kept         bool
	}
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if want := []map[string]string{{"username": "ada", "password": "demo-pass", "note": "likes, commas"}, {"username": "grace", "password": `say "hi"`, "note": "x"}}; !reflect.DeepEqual(r.Rows.Rows, want) {
		t.Errorf("rows %v", r.Rows.Rows)
	}
	// Each line parses as loadtest.ParseCheckFlag does.
	if len(r.Checks) != len(lines)+1 {
		t.Fatalf("%d checks", len(r.Checks))
	}
	for i, l := range lines {
		want, err := loadtest.ParseCheckFlag(l)
		if err != nil {
			t.Fatalf("Go refuses %q: %v", l, err)
		}
		var js models.Check
		dec := json.NewDecoder(strings.NewReader(string(r.Checks[i])))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&js); err != nil || !reflect.DeepEqual(js, want) {
			t.Errorf("%q: web %s (%v), Go %+v", l, r.Checks[i], err, want)
		}
		if r.Back[i] != strings.Replace(l, "max-ms=500ms", "max-ms=500", 1) {
			t.Errorf("back to a line: %q, want %q", r.Back[i], l)
		}
	}
	if r.Back[len(lines)] != `{"name":"has id","json":"data.id","exists":true}` {
		t.Errorf("JSON check line %q", r.Back[len(lines)])
	}
	for i, e := range r.Errs {
		if e == "" {
			t.Errorf("error case %d accepted", i)
		}
	}
	// The API takes what the form sends.
	cfgJSON, _ := json.Marshal(map[string]any{"url": "https://api.example.com/?u={{.Data.username}}", "workers": 2, "durationSeconds": 5, "timeoutSeconds": 10,
		"data": map[string]any{"rows": r.Rows.Rows, "mode": "unique"}, "check": r.Checks})
	var cfg models.TestConfig
	dec := json.NewDecoder(strings.NewReader(string(cfgJSON)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("form fields are not TestConfig fields: %v", err)
	}
	if err := loadtest.CheckRemoteConfig(cfg); err != nil {
		t.Fatalf("the API refuses the form's data/checks: %v", err)
	}
	if err := loadtest.ValidateConfig(cfg, models.DefaultLimits()); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	if !strings.Contains(r.CLI, " --check status=2xx --check json=data.id") {
		t.Errorf("cli %q", r.CLI)
	}
	if !strings.HasPrefix(r.CLIData, "brench run -f brench.json") || !strings.Contains(r.CLIData, "--data FILE") {
		t.Errorf("inline rows: %q", r.CLIData)
	}
	if !strings.HasPrefix(r.CLINamed, "brench run -f brench.json") {
		t.Errorf("named check: %q", r.CLINamed)
	}
	if len(r.Hidden) != 1 || r.Hidden[0]["kind"] != "data" || r.Stripped || !r.Kept {
		t.Errorf("redacted data: hidden %v, data left in %v, kept %v", r.Hidden, r.Stripped, r.Kept)
	}
}
