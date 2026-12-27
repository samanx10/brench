package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestParseSLO(t *testing.T) {
	cases := []struct {
		in, want, err string
	}{
		{"ttft<500ms,itl<50ms", "ttft<500ms,itl<50ms", ""},
		{" TTFT <= 0.5s ; tpot<20 ", "ttft<=500ms,itl<20ms", ""},
		{"e2e<10s,first-token<300000us", "e2e<10000ms,ttft<300ms", ""},
		{"", "", "--slo is empty"},
		{"ttft>5ms", "", "use < or <="},
		{"p99<5ms", "", `unknown metric "p99"`},
		{"ttft<abc", "", "not a positive number"},
		{"ttft<0ms", "", "not a positive number"},
		{"ttft<5h", "", `unit "h"`},
		{"ttft<5ms,ttft<6ms", "", "names ttft twice"},
		{"ttft", "", "want METRIC<VALUE"},
	}
	for _, tc := range cases {
		got, err := ParseSLO(tc.in)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: err %v, want %q", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || SLOSpec(got) != tc.want {
			t.Errorf("%q: %q %v, want %q", tc.in, SLOSpec(got), err, tc.want)
		}
	}
}

func TestGoodRequest(t *testing.T) {
	checks, _ := ParseSLO("ttft<100ms,itl<=10ms")
	ms := time.Millisecond
	cases := []struct {
		name string
		r    result
		want bool
	}{
		{"meets both", result{ok: true, ttft: 50 * ms, gaps: []time.Duration{5 * ms, 15 * ms}}, true}, // mean gap 10 ms (<=)
		{"slow first token", result{ok: true, ttft: 100 * ms, gaps: []time.Duration{ms}}, false},      // < is strict
		{"slow tokens", result{ok: true, ttft: 10 * ms, gaps: []time.Duration{11 * ms, 11 * ms}}, false},
		{"one chunk: no gap to miss", result{ok: true, ttft: 10 * ms}, true},
		{"failed", result{ok: false, ttft: ms}, false},
	}
	for _, tc := range cases {
		if got := good(tc.r, checks); got != tc.want {
			t.Errorf("%s: good = %v", tc.name, got)
		}
	}
}

func TestGoodputLevelsAndVerdict(t *testing.T) {
	checks, _ := ParseSLO("ttft<100ms")
	ms := time.Millisecond
	mk := func(conc, fast, slow int) models.LLMLevel {
		var rs []result
		for range fast {
			rs = append(rs, result{ok: true, ttft: 20 * ms, e2e: 100 * ms, outTokens: 10})
		}
		for range slow {
			rs = append(rs, result{ok: true, ttft: 300 * ms, e2e: 400 * ms, outTokens: 10})
		}
		lv := aggregate(conc, rs, 2*time.Second)
		addGoodput(&lv, rs, 2*time.Second, checks, 99)
		return lv
	}
	levels := []models.LLMLevel{mk(1, 100, 0), mk(4, 400, 2), mk(8, 500, 300)}
	if l := levels[0]; l.Good != 100 || l.GoodPct != 100 || l.GoodPerSec != 50 || l.GoodTokensPerSec != 500 || !l.MeetsSLO {
		t.Fatalf("level 1 %+v", l)
	}
	if l := levels[1]; l.Good != 400 || l.GoodPct != 99.5 || !l.MeetsSLO {
		t.Fatalf("level 4 %+v", l)
	}
	if l := levels[2]; l.GoodPct != 62.5 || l.MeetsSLO || l.GoodPerSec != 250 {
		t.Fatalf("level 8 %+v", l)
	}
	cfg := models.LLMConfig{SLO: "ttft<100ms", SLOAttainment: 99}
	g := Goodput(cfg, levels)
	if g.BestConcurrency != 4 || g.BestGoodPerSec != 200 || g.PeakConcurrency != 8 || g.PeakGoodPerSec != 250 {
		t.Fatalf("goodput %+v", g)
	}
	v := goodputVerdict(g, levels)
	for _, w := range []string{"Goodput (ttft<100ms for 99% of requests): the highest concurrency meeting it is 4 (200 good req/s).",
		"At 8 only 62.5% were good.", "Most good req/s: 250 at concurrency 8, where fewer than 99% of requests met the SLO."} {
		if !strings.Contains(v, w) {
			t.Errorf("verdict %q missing %q", v, w)
		}
	}
	none := Goodput(cfg, levels[2:])
	if v := goodputVerdict(none, levels[2:]); none.BestConcurrency != 0 || !strings.Contains(v, "no level met it; the best was concurrency 8 with 62.5% of requests good") {
		t.Errorf("none: %+v %q", none, v)
	}
	if Goodput(models.LLMConfig{}, levels) != nil {
		t.Error("goodput without an SLO")
	}
}

func TestValidateSLO(t *testing.T) {
	base := func() models.LLMConfig {
		return models.LLMConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "m"}
	}
	c := base()
	c.SLO = "TTFT<0.5s"
	if err := Validate(&c, true); err != nil || c.SLO != "ttft<500ms" || c.SLOAttainment != 99 {
		t.Fatalf("validate: %v %+v", err, c)
	}
	c = base()
	c.SLOAttainment = 95
	if err := Validate(&c, true); err == nil || !strings.Contains(err.Error(), "--slo-attainment needs --slo") {
		t.Fatalf("attainment without slo: %v", err)
	}
	c = base()
	c.SLO, c.SLOAttainment = "ttft<1s", 150
	if err := Validate(&c, true); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("attainment 150: %v", err)
	}
	c = base()
	c.SLO = "ttft>1s"
	if err := Validate(&c, true); err == nil {
		t.Fatal("bad slo accepted")
	}
}

func TestRunGoodput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, delta("a"), delta("b"), finish, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	cfg := models.LLMConfig{BaseURL: srv.URL + "/v1", Model: "m", Concurrency: []int{1, 2}, RequestsPerLevel: 6, TimeoutSeconds: 5, PromptSet: "short", SLO: "ttft<5s,itl<5s"}
	got := Run(context.Background(), cfg, Options{AllowPrivate: true})
	if got.Goodput == nil || got.Goodput.BestConcurrency != 2 || got.Goodput.Spec != "ttft<5000ms,itl<5000ms" || got.Goodput.Attainment != 99 {
		t.Fatalf("goodput %+v (status %s %s)", got.Goodput, got.Status, got.Error)
	}
	for _, l := range got.Levels {
		if l.Good != 6 || l.GoodPct != 100 || !l.MeetsSLO || l.GoodPerSec <= 0 {
			t.Fatalf("level %+v", l)
		}
	}
	if !strings.Contains(got.Verdict, "the highest concurrency meeting it is 2") {
		t.Errorf("verdict %q", got.Verdict)
	}
	var b strings.Builder
	WriteText(&b, got)
	if !strings.Contains(b.String(), "Goodput  SLO ttft<5000ms,itl<5000ms, met by a level when 99% of its requests are good") || !strings.Contains(b.String(), "100%") {
		t.Errorf("text:\n%s", b.String())
	}
	b.Reset()
	WriteMarkdown(&b, got)
	if !strings.Contains(b.String(), "| Concurrency | Good | Good % |") {
		t.Errorf("markdown:\n%s", b.String())
	}
	// Without an SLO: no goodput anywhere.
	cfg.SLO = ""
	plain := Run(context.Background(), cfg, Options{AllowPrivate: true})
	if plain.Goodput != nil || plain.Levels[0].Good != 0 || strings.Contains(plain.Verdict, "Goodput") {
		t.Errorf("goodput without --slo: %+v", plain.Goodput)
	}
}
