package server

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

func agentsEnv() *models.Environment {
	return &models.Environment{BrenchVersion: "v0.14.0", OS: "linux", Arch: "amd64", CPUs: 8, GOMAXPROCS: 8, Agents: []models.AgentEnv{
		{Label: "agent 1", OS: "linux", CPUs: 4, ClockOffsetMs: -0.04, RTTMs: 1.26, Rate: 1500, Requests: 15000, Status: models.StatusCompleted, ClientCPUPct: 42.4},
		{Label: "agent 2", ClockOffsetMs: 3.21, RTTMs: 0.5, Workers: 20, Requests: 1234567, Status: models.StatusCompleted, ClientCPUPct: 91},
		{Label: "agent 3", Schedule: "1/3 of stages 2s:500 (slot 1 of every 3)", Status: models.StatusFailed, Error: "did not connect"},
		{Label: "agent 4", Rate: 10, Status: models.StatusCompleted, ClientCPUPct: 0.3},
	}}
}

// The web report's Agents table (web/js/results.js agentRows) writes the
// same texts as the HTML report's (rptAgents), clientCpuPct included, and
// both reports show the run's own brench CPU in the setup.
func TestWebAgentsAndClientCPUMatchGo(t *testing.T) {
	env := agentsEnv()
	ej, _ := json.Marshal(env)
	out := runWebModule(t, `import { agentRows, cpuText } from './js/results.js';
console.log(JSON.stringify({ rows: agentRows(`+string(ej)+`), cpu: [cpuText(0), cpuText(0.4), cpuText(42.5), cpuText(undefined)], none: agentRows({}) }));`)
	var got struct {
		Rows []rvAgent
		CPU  []string
		None []rvAgent
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := rptAgents(env)
	if len(got.Rows) != len(want) {
		t.Fatalf("rows %d, want %d", len(got.Rows), len(want))
	}
	for i := range want {
		if got.Rows[i] != want[i] {
			t.Errorf("agent %d:\n web %+v\n go  %+v", i+1, got.Rows[i], want[i])
		}
	}
	if !want[1].CPUHot || want[0].CPUHot || want[3].CPU != "<1%" || want[2].CPU != "—" || !want[2].Failed {
		t.Errorf("go rows: %+v", want)
	}
	if strings.Join(got.CPU, "|") != "|<1%|43%|" || len(got.None) != 0 {
		t.Errorf("cpuText %q, empty env %v", got.CPU, got.None)
	}

	// The HTML report: the Agents table in the setup, and the run's own
	// brench CPU for a single-machine run.
	fr := models.FinalResult{SchemaVersion: 2, Test: models.Test{ID: "dist-1", Status: models.StatusCompleted}, Environment: env}
	var b bytes.Buffer
	if err := RenderReport(&b, fr); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	for _, w := range []string{"<h2 style=\"margin-top:18px\">Agents</h2>", "agent 3", "did not connect", "1/3 of stages 2s:500", "1,234,567", "91%", "42%", "above 85%"} {
		if !strings.Contains(page, w) {
			t.Errorf("report lacks %q", w)
		}
	}
	fr.Environment = &models.Environment{OS: "linux", CPUs: 8, GOMAXPROCS: 8, ClientCPUPct: 37.6}
	b.Reset()
	_ = RenderReport(&b, fr)
	if !strings.Contains(b.String(), "38% of the CPUs it may use") || strings.Contains(b.String(), ">Agents</h2>") {
		t.Error("single-machine report: brench CPU missing or an empty Agents table")
	}
}

// The web Compare view's brench CPU per side (results.js sideCpuRows) has
// the same keys and texts as the comparison HTML report's setup.
func TestWebCompareSideCPUMatchesGo(t *testing.T) {
	c := cmpExportFixture()
	cj, _ := json.Marshal(c)
	out := runWebModule(t, `import { sideCpuRows } from './js/results.js';
console.log(JSON.stringify(sideCpuRows(`+string(cj)+`, 'node', 'rust')));`)
	var web []rvKV
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &web); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var gov []rvKV
	for _, kv := range buildCompareReportView(c).Setup {
		if strings.HasPrefix(kv.K, "brench CPU") {
			gov = append(gov, kv)
		}
	}
	if len(web) != 2 || len(gov) != 2 || web[0] != gov[0] || web[1] != gov[1] || web[1].V != "<1% of the CPUs it may use" {
		t.Errorf("web %+v, go %+v", web, gov)
	}
}
