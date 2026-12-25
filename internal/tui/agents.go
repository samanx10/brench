package tui

import (
	"fmt"
	"math"
)

// AgentRow is one load agent's line on a distributed run's dashboard. The
// rest of the frame is the merged view over every agent.
type AgentRow struct {
	Label  string // "agent 1"
	Name   string // address as given to --agents (terminal only, never stored)
	Status string // connecting, ready, warmup, measure, done, failed
	Error  string // why it failed

	RPS      float64 // completed per second, last window
	Target   float64 // this agent's share of the rate (constant-rate only)
	Requests int64
	Failed   int64
	P99Ms    float64 // this agent's corrected p99 so far
	OffsetMs float64 // clock offset, agent minus controller
	RTTMs    float64
}

// skewWarnMs is when a clock offset is drawn as a warning (as the controller warns).
const skewWarnMs = 50

// agentRows draws the per-agent table: label, status, rate, errors, p99 and
// clock skew, dropping the address and then p99 when the terminal is narrow.
func agentRows(f RunFrame, p pen, in int) []string {
	const (
		lw, sw, ew, pw, cw = 9, 11, 9, 11, 13
	)
	rw := 10
	if f.OpenModel {
		rw = 16
	}
	fixed := lw + sw + rw + ew + cw
	showP99 := fixed+pw <= in
	if showP99 {
		fixed += pw
	}
	// Addresses only when the longest fits whole (a cut address misleads).
	nameW := 0
	for _, a := range f.Agents {
		nameW = max(nameW, visible(a.Name))
	}
	nameW = min(nameW, 28) + 2
	if nameW > in-fixed || nameW <= 2 {
		nameW = 0
	}

	head := padR("agents", lw)
	if nameW > 0 {
		head += padR("", nameW)
	}
	head += padR("status", sw) + padL(f.words().RateLabel(rw-1), rw) + padL("errors", ew)
	if showP99 {
		head += padL("p99", pw)
	}
	head += padL("clock", cw)
	out := []string{p.label(head)}

	for _, a := range f.Agents {
		s := padR(a.Label, lw)
		if nameW > 0 {
			s += p.dim(padR(truncate(a.Name, nameW-2), nameW))
		}
		st := padR(a.Status, sw)
		switch a.Status {
		case "failed":
			st = p.red(st)
		case "warmup", "connecting", "ready":
			st = p.yellow(st)
		case "measure":
			st = p.cyan(st)
		}
		s += st
		if a.Status == "failed" {
			msg := a.Error
			if msg == "" {
				msg = "no result"
			}
			out = append(out, s+p.red(truncate(msg, in-visible(s))))
			continue
		}
		rate := "-"
		if a.RPS > 0 {
			rate = agentRate(a.RPS)
		}
		if f.OpenModel && a.Target > 0 {
			rate += " / " + agentRate(a.Target)
		}
		s += padL(rate, rw)
		errs := fmtInt(a.Failed)
		if a.Status == "connecting" || a.Status == "ready" {
			errs = "-"
		}
		if a.Failed > 0 {
			errs = p.red(errs)
		}
		s += padL(errs, ew)
		if showP99 {
			v := "-"
			if a.Requests > 0 {
				v = fmtMs(a.P99Ms)
				if a.P99Ms <= 0 {
					v = "0 ms"
				}
			}
			s += padL(v, pw)
		}
		clock := "-"
		if a.Status != "connecting" {
			clock = fmt.Sprintf("%+.1f ms", a.OffsetMs)
			if math.Abs(a.OffsetMs) > skewWarnMs {
				clock = p.yellow(clock)
			}
		}
		s += padL(clock, cw)
		out = append(out, s)
	}
	note := "merged above: exact over all agents' requests · clock: agent minus controller"
	out = append(out, p.dim(truncate(note, in)))
	return out
}

// agentRate is a per-agent rate: whole numbers from 100 req/s up, so the
// column stays narrow.
func agentRate(v float64) string {
	if v >= 100 {
		return fmtInt(int64(math.Round(v)))
	}
	return fmtRate(v)
}

// agentsSummary is "2 of 3 agents" style text for the footer.
func agentsSummary(rows []AgentRow) string {
	failed := 0
	for _, a := range rows {
		if a.Status == "failed" {
			failed++
		}
	}
	if failed == 0 {
		return fmt.Sprintf("%d agents", len(rows))
	}
	return fmt.Sprintf("%d of %d agents running", len(rows)-failed, len(rows))
}
