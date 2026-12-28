package tui

import (
	"fmt"
	"strings"
	"testing"
)

func vsFrame() VsFrame {
	return VsFrame{
		LabelA: "node", LabelB: "rust",
		TargetA: "http://127.0.0.1:18221/", TargetB: "http://127.0.0.1:18222/sleep?ms=2",
		Method: "fixed rate 200 req/s · 4 rounds x 5s per side, interleaved A,B,B,A",
		Round:  3, Rounds: 4, Side: "b", Step: 4, Steps: 8,
		Elapsed: 22, Total: 40,
		Live: &VsLive{Elapsed: 2, Duration: 5, RPS: 200, P99: 2.6, InFlight: 1, Requests: 400},
		A:    []VsRound{{Round: 1, P50: 0.31, P99: 0.82, RPS: 200}, {Round: 2, P50: 0.29, P99: 0.9, RPS: 200}},
		B:    []VsRound{{Round: 1, P50: 2.2, P99: 2.7, RPS: 200}, {Round: 2, P50: 2.25, P99: 2.9, RPS: 199.8, Failed: 3}},
	}
}

func llmFrame() LLMFrame {
	return LLMFrame{
		Model: "llama3.2", BaseURL: "http://127.0.0.1:18223/v1",
		Levels: []LLMLevel{
			{Concurrency: 1, State: "done", Done: 20, Target: 20, TTFTP50: 120, TTFTP99: 181, TokPerSec: 48.2},
			{Concurrency: 4, State: "running", Done: 11, Target: 20, Failed: 1, TTFTP50: 140, TTFTP99: 212, TokPerSec: 170},
			{Concurrency: 16, State: "queued", Target: 20},
		},
	}
}

func TestRenderVsAndLLMGolden(t *testing.T) {
	for _, w := range []int{60, 80, 120} {
		for _, color := range []bool{false, true} {
			suffix := map[bool]string{false: "plain", true: "color"}[color]
			o := Options{Width: w, Color: color}
			for name, got := range map[string]string{"vs": RenderVs(vsFrame(), o), "llm": RenderLLM(llmFrame(), o)} {
				file := fmt.Sprintf("%s-%d.%s.txt", name, w, suffix)
				checkWidth(t, file, got, w)
				if !color && strings.Contains(got, "\x1b") {
					t.Errorf("%s: escape code in plain frame", file)
				}
				golden(t, file, got+"\n")
			}
		}
	}
}

func TestRenderVsContent(t *testing.T) {
	got := squash(RenderVs(vsFrame(), Options{Width: 80}))
	for _, want := range []string{"● round 3/4", "A node", "B rust", "55%", "now B rust", "200.0 req/s", "p99 2.60 ms",
		"p50 0.300 ms 2.23 ms 7.42×", "p99 0.860 ms 2.80 ms 3.26×", "rounds 2 2", "errors (sum) 0 3", "Mann–Whitney"} {
		if !strings.Contains(got, want) {
			t.Errorf("vs frame missing %q\n%s", want, got)
		}
	}
}

func TestRenderLLMContent(t *testing.T) {
	got := squash(RenderLLM(llmFrame(), Options{Width: 80}))
	for _, want := range []string{"● level 2/3", "llama3.2", "done 20 0 120 ms 181 ms 48.2", "55% 11 1 140 ms 212 ms ≈170.0", "16 ░░░░░░░░░░░░ - - - - - -"} {
		if !strings.Contains(got, want) {
			t.Errorf("llm frame missing %q\n%s", want, got)
		}
	}
}

// --until-confident: the badge and time say "up to"/"at most", and each look's
// line shows (the last three, wrapped to the width).
func TestRenderVsSequentialLooks(t *testing.T) {
	f := vsFrame()
	f.Sequential, f.Rounds = true, 30
	got := squash(RenderVs(f, Options{Width: 80}))
	for _, want := range []string{"● round 3 of up to 30", "at most", "looks p99 is tested after each batch"} {
		if !strings.Contains(got, want) {
			t.Errorf("before the first look: missing %q\n%s", want, got)
		}
	}
	f.Looks = []string{
		"look 1 of 5 after 6 rounds: p99 p = 0.31, needs p < 0.015; next look at 12 rounds",
		"look 2 of 5 after 12 rounds: p99 p = 0.09, needs p < 0.011; next look at 18 rounds",
		"look 3 of 5 after 18 rounds: p99 p = 0.04, needs p < 0.0093; next look at 24 rounds",
		"look 4 of 5 after 24 rounds: p99 p = 0.002, needs p < 0.0078; the difference is clear, stopping",
	}
	for _, w := range []int{60, 80, 120} {
		out := RenderVs(f, Options{Width: w})
		checkWidth(t, fmt.Sprintf("vs-seq-%d", w), out, w)
		s := squash(out)
		if strings.Contains(s, "look 1 of 5") || !strings.Contains(s, "look 4 of 5") || !strings.Contains(s, "stopping") {
			t.Errorf("width %d: want the last three looks\n%s", w, out)
		}
	}
}
