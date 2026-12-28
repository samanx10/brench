package insights

import (
	"fmt"
	"strings"

	"github.com/samanx10/brench/internal/protowords"
)

// LiveLagSeconds: a fixed-rate run whose newest closed window trails the
// clock by this much, while completing under LiveRateShort of its target,
// is falling behind (a growing backlog), even though each window, counted
// by due time, still reads the target.
const LiveLagSeconds = 3.0

// Live line tones, for a view that colours the line.
const (
	ToneOK   = "ok"   // running as planned
	ToneInfo = "info" // nothing wrong yet, nothing to claim either
	ToneWarn = "warn" // a rate or latency problem in the last seconds
	ToneBad  = "bad"  // failing requests in the last seconds
)

// LiveLine is one plain-English sentence about a running test, for live
// views that have room for a whole sentence (the web UI). It always says
// something once a window has closed: the LiveHint problem when there is
// one, else how the run is going. Like LiveHint it reads closed one-second
// windows (and the running totals), so it changes about once a second.
type LiveLine struct {
	// ID is the rule: "errors", "rate", "latency" (LiveHint's problems),
	// "behind" (a growing backlog), "planned", "catchup" (a backlog clearing),
	// "paused" (a live control paused the load),
	// "below" (a fixed rate not yet clearly behind) or "running".
	ID   string `json:"id"`
	Tone string `json:"tone"`
	Text string `json:"text"`
}

// LiveStatus returns the live line, or a zero LiveLine before the first
// one-second window has closed. Total, Failed and P99Ms in l are the
// running totals of the measured window.
func LiveStatus(l Live) LiveLine {
	w := l.Words
	if w.Proto == "" {
		w = protowords.HTTP
	}
	n := len(l.Intervals)
	if n == 0 {
		return LiveLine{}
	}
	id, h := liveProblem(l)
	if id == "errors" {
		// the terminal's short "errors failing:" reads better as a sentence
		h = strings.Replace(h, "errors failing:", w.Title()+" failing:", 1)
		return LiveLine{ID: id, Tone: ToneBad, Text: capFirst(h)}
	}
	if l.Paused {
		// no target while paused: a "below target" reading would blame the
		// server for load nobody sends; the last windows drain the backlog
		parts := []string{"Paused: nothing is sent until you resume"}
		if l.Total > 0 && l.Failed == 0 {
			parts = append(parts, "no errors so far")
		} else if l.Total > 0 {
			parts = append(parts, fmtPct(100*float64(l.Failed)/float64(l.Total))+" failed so far")
		}
		return LiveLine{ID: "paused", Tone: ToneInfo, Text: strings.Join(parts, "; ")}
	}
	open := l.OpenModel && l.TargetRPS > 0
	if open && l.Lag >= LiveLagSeconds && l.Completed > 0 && l.Completed < LiveRateShort*l.TargetRPS {
		return LiveLine{ID: "behind", Tone: ToneWarn, Text: w.Say(fmt.Sprintf(
			"Falling behind: %s of %s req/s completed and the backlog is growing; the target may be saturated",
			fmtRate(l.Completed), fmtRate(l.TargetRPS)))}
	}
	if h != "" {
		return LiveLine{ID: id, Tone: ToneWarn, Text: capFirst(h)}
	}

	last := l.Intervals[n-1]
	rate := last.RPS
	if open && l.Completed > 0 {
		rate = l.Completed // what the Completed tile shows
	}
	var parts []string
	id, tone := "running", ToneInfo
	switch {
	case open && rate >= LiveRateShort*l.TargetRPS && l.Lag < LiveLagSeconds:
		id, tone = "planned", ToneOK
		parts = append(parts, fmt.Sprintf("Running at %s %s as planned", fmtRate(rate), w.Rate))
	case open && rate > 1.05*l.TargetRPS:
		id = "catchup"
		parts = append(parts, fmt.Sprintf("Catching up: %s %s against a target of %s while a backlog clears", fmtRate(rate), w.Rate, fmtRate(l.TargetRPS)))
	case open:
		id = "below"
		parts = append(parts, fmt.Sprintf("Running at %s of %s %s", fmtRate(rate), fmtRate(l.TargetRPS), w.Rate))
	default:
		parts = append(parts, fmt.Sprintf("Running at %s %s", fmtRate(rate), w.Rate))
	}
	if l.P99Ms > 0 && l.Total >= 100 {
		of := w.Many
		if w.Gap {
			of = "gaps"
		}
		parts = append(parts, fmt.Sprintf("99%% of %s under %s ms", of, pageMs(l.P99Ms)))
	}
	switch {
	case l.Total == 0:
	case l.Failed == 0:
		parts = append(parts, "no errors so far")
	default:
		parts = append(parts, fmtPct(100*float64(l.Failed)/float64(l.Total))+" failed so far")
		if tone == ToneOK {
			tone = ToneInfo
		}
	}
	return LiveLine{ID: id, Tone: tone, Text: strings.Join(parts, "; ")}
}

// capFirst gives a hint a capital first letter.
func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
