package llm

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
)

func TestSSEReader(t *testing.T) {
	in := ": keep-alive\n\nevent: message\ndata: {\"a\":\ndata: 1}\r\n\r\nid: 7\ndata: second\n\n\n:ping\ndata: [DONE]"
	s := newSSEReader(strings.NewReader(in))
	var got []string
	for {
		d, err := s.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(d))
	}
	want := []string{"{\"a\":\n1}", "second", "[DONE]"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestSSELineTooLong(t *testing.T) {
	s := newSSEReader(strings.NewReader("data: " + strings.Repeat("x", maxSSELine+10) + "\n\n"))
	if _, err := s.next(); err != errLineTooLong {
		t.Fatalf("err = %v", err)
	}
}

func sse(w http.ResponseWriter, lines ...string) {
	f := w.(http.Flusher)
	for _, l := range lines {
		fmt.Fprint(w, l)
		f.Flush()
	}
}

func delta(s string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", s)
}

const roleChunk = "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n"
const finish = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"

func runAgainst(t *testing.T, h http.HandlerFunc, opt Options) models.LLMRun {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	opt.AllowPrivate = true
	cfg := models.LLMConfig{BaseURL: srv.URL + "/v1", Model: "m", Concurrency: []int{1}, RequestsPerLevel: 3, TimeoutSeconds: 5, PromptSet: "short"}
	return Run(context.Background(), cfg, opt)
}

func TestRoleChunkIsNotFirstToken(t *testing.T) {
	run := runAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, roleChunk)
		time.Sleep(60 * time.Millisecond)
		sse(w, delta("Hi"), delta(" there"), finish,
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":2}}\n\n", "data: [DONE]\n\n")
	}, Options{})
	l := run.Levels[0]
	if l.Failed != 0 || l.Requests != 3 {
		t.Fatalf("level %+v", l)
	}
	if l.TTFT.P50 < 55 {
		t.Fatalf("TTFT p50 %.1fms: the role-only chunk was counted as the first token", l.TTFT.P50)
	}
	if l.TokensEstimated || l.OutputTokens != 6 || l.PromptTokens != 27 {
		t.Fatalf("usage not used: %+v", l)
	}
}

func TestEstimatedTokensWithoutUsage(t *testing.T) {
	var sawUsageOpt bool
	run := runAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sawUsageOpt = strings.Contains(string(b), "include_usage")
		sse(w, delta("a"), delta("b"), delta("c"), "data: [DONE]\n\n")
	}, Options{NoUsage: true})
	l := run.Levels[0]
	if sawUsageOpt {
		t.Fatal("include_usage sent with NoUsage")
	}
	if !l.TokensEstimated || l.OutputTokens != 9 {
		t.Fatalf("%+v", l)
	}
	if !strings.Contains(run.Verdict, "estimated") {
		t.Fatalf("verdict does not flag estimate: %s", run.Verdict)
	}
}

func TestFailures(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"http 500": func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) },
		"stream cut": func(w http.ResponseWriter, r *http.Request) {
			sse(w, delta("a"), delta("b")) // no finish, no [DONE]
		},
		"stream error": func(w http.ResponseWriter, r *http.Request) {
			sse(w, delta("a"), "data: {\"error\":{\"message\":\"overloaded\"}}\n\n")
		},
		"bad chunk": func(w http.ResponseWriter, r *http.Request) { sse(w, "data: {nope\n\n") },
		"timeout": func(w http.ResponseWriter, r *http.Request) {
			sse(w, delta("a"))
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		},
	}
	for kind, h := range cases {
		t.Run(kind, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			cfg := models.LLMConfig{BaseURL: srv.URL, Model: "m", Concurrency: []int{2}, RequestsPerLevel: 2, TimeoutSeconds: 1, PromptSet: "short"}
			run := Run(context.Background(), cfg, Options{AllowPrivate: true})
			l := run.Levels[0]
			if l.Failed != 2 || l.Errors[kind] != 2 {
				t.Fatalf("want 2x %q, got failed=%d errors=%v", kind, l.Failed, l.Errors)
			}
		})
	}
}

func TestPrivateBlocked(t *testing.T) {
	cfg := models.LLMConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "m"}
	run := Run(context.Background(), cfg, Options{})
	if run.Status != "failed" || !strings.Contains(run.Error, "private") {
		t.Fatalf("%s: %s", run.Status, run.Error)
	}
}

func TestAPIKeyHeaderNotStored(t *testing.T) {
	var auth string
	run := runAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		sse(w, delta("x"), delta("y"), "data: [DONE]\n\n")
	}, Options{APIKey: "sk-secret"})
	if auth != "Bearer sk-secret" {
		t.Fatalf("auth header %q", auth)
	}
	var sb strings.Builder
	WriteText(&sb, run)
	WriteMarkdown(&sb, run)
	if strings.Contains(sb.String(), "sk-secret") || strings.Contains(fmt.Sprintf("%+v", run), "sk-secret") {
		t.Fatal("API key leaked into the report")
	}
}

func TestKneeAndVerdict(t *testing.T) {
	lv := func(c int, tps float64) models.LLMLevel {
		return models.LLMLevel{Concurrency: c, Requests: 10, OutputTokensPerSec: tps}
	}
	if k, ok := Knee([]models.LLMLevel{lv(1, 50), lv(4, 190), lv(8, 360), lv(16, 380)}); !ok || k != 8 {
		t.Fatalf("knee %d %v", k, ok)
	}
	if _, ok := Knee([]models.LLMLevel{lv(1, 50), lv(4, 190)}); ok {
		t.Fatal("knee reported while still scaling")
	}
	v := Verdict([]models.LLMLevel{lv(1, 50), lv(4, 190), lv(8, 360), lv(16, 380)})
	if !strings.Contains(v, "stops scaling after concurrency 8") {
		t.Fatal(v)
	}
}

func TestValidate(t *testing.T) {
	bad := []models.LLMConfig{
		{BaseURL: "ftp://x", Model: "m"},
		{BaseURL: "https://example.com", Model: ""},
		{BaseURL: "https://example.com", Model: "m", Concurrency: []int{0}},
		{BaseURL: "https://example.com", Model: "m", Concurrency: []int{MaxConcurrency + 1}},
		{BaseURL: "https://example.com", Model: "m", PromptSet: "huge"},
	}
	for _, c := range bad {
		if err := Validate(&c, true); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	c := models.LLMConfig{BaseURL: "https://example.com/v1/", Model: "m"}
	if err := Validate(&c, true); err != nil || c.BaseURL != "https://example.com/v1" || c.DurationSeconds != 30 || c.PromptSet != "medium" {
		t.Fatalf("%v %+v", err, c)
	}
}

// A level where every request failed measured no latency or token rate: the
// table says "-" (not measured), not "0.0 ms", which reads as instant.
func TestAllFailedLevelIsNotMeasured(t *testing.T) {
	run := models.LLMRun{Status: "completed", Config: models.LLMConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "m"},
		Levels: []models.LLMLevel{
			{Concurrency: 1, Requests: 2, Failed: 2},
			{Concurrency: 2, Requests: 2, TTFT: models.LatencyStats{Count: 2, P50: 104, P99: 110},
				ITL: models.LatencyStats{Count: 38, P50: 10, P99: 12}, E2E: models.LatencyStats{Count: 2, P50: 295},
				OutputTokensPerSec: 135.5, PerStreamTokensPerSec: models.LatencyStats{Count: 2, P50: 99.8}},
		}}
	for _, write := range []func(io.Writer, models.LLMRun){WriteText, WriteMarkdown} {
		var b strings.Builder
		write(&b, run)
		out := b.String()
		if strings.Contains(out, " 0.0 ms") || strings.Contains(out, "| 0.0 ms") || strings.Contains(out, " 0.0 ") || strings.Contains(out, "| 0.0 |") {
			t.Fatalf("all-failed level reads as measured:\n%s", out)
		}
		for _, want := range []string{"104 ms", "10.0 ms", "295 ms", "135.5", "99.8"} {
			if !strings.Contains(out, want) {
				t.Fatalf("measured level lacks %q:\n%s", want, out)
			}
		}
	}
}
