package llm

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/models"
)

// Goodput: a request is good when it succeeded and met every check of the
// SLO (LLMConfig.SLO), judged per request: ttft is its time to first token,
// itl its mean gap between tokens (time per output token after the first;
// a request with one chunk has no gap and meets any itl check), e2e its
// whole stream. A level meets the SLO when at least SLOAttainment percent
// of its requests are good.

// DefaultAttainment is the share of good requests a level needs by default.
const DefaultAttainment = 99.0

// SLOCheck is one parsed per-request check.
type SLOCheck struct {
	Metric string        // ttft, itl or e2e
	Op     string        // < or <=
	Limit  time.Duration // the threshold
}

func (c SLOCheck) String() string {
	return c.Metric + c.Op + strconv.FormatFloat(float64(c.Limit)/float64(time.Millisecond), 'f', -1, 64) + "ms"
}

var sloAliases = map[string]string{
	"ttft": "ttft", "first-token": "ttft", "time-to-first-token": "ttft",
	"itl": "itl", "tpot": "itl", "inter-token": "itl", "inter-token-latency": "itl",
	"e2e": "e2e", "latency": "e2e", "end-to-end": "e2e",
}

// ParseSLO reads "ttft<500ms,itl<50ms,e2e<10s". Units: ns, us, ms
// (default), s; operators < and <=.
func ParseSLO(spec string) ([]SLOCheck, error) {
	var out []SLOCheck
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(spec, func(r rune) bool { return r == ',' || r == ';' }) {
		part = strings.Join(strings.Fields(part), "")
		if part == "" {
			continue
		}
		i := strings.IndexAny(part, "<>=")
		if i <= 0 {
			return nil, fmt.Errorf("--slo check %q: want METRIC<VALUE, for example ttft<500ms or itl<50ms", part)
		}
		name, ok := sloAliases[strings.ToLower(part[:i])]
		if !ok {
			return nil, fmt.Errorf("--slo check %q: unknown metric %q (known: ttft, itl, e2e)", part, part[:i])
		}
		rest := part[i:]
		op := "<"
		switch {
		case strings.HasPrefix(rest, "<="):
			op = "<="
		case strings.HasPrefix(rest, "<"):
		default:
			return nil, fmt.Errorf("--slo check %q: a request is good when it is faster than a limit: use < or <=", part)
		}
		v := rest[len(op):]
		num := strings.TrimRight(v, "abcdefghijklmnopqrstuvwxyzµ")
		unit := strings.ToLower(v[len(num):])
		f, err := strconv.ParseFloat(num, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			return nil, fmt.Errorf("--slo check %q: %q is not a positive number", part, num)
		}
		mult := map[string]float64{"": 1e6, "ms": 1e6, "s": 1e9, "us": 1e3, "µs": 1e3, "ns": 1}
		m, ok := mult[unit]
		if !ok {
			return nil, fmt.Errorf("--slo check %q: unit %q: use ns, us, ms (default) or s", part, unit)
		}
		if seen[name] {
			return nil, fmt.Errorf("--slo names %s twice", name)
		}
		seen[name] = true
		out = append(out, SLOCheck{Metric: name, Op: op, Limit: time.Duration(f * m)})
	}
	if len(out) == 0 {
		return nil, errors.New("--slo is empty: give per-request checks, for example --slo 'ttft<500ms,itl<50ms'")
	}
	return out, nil
}

// SLOSpec writes checks back in canonical form.
func SLOSpec(checks []SLOCheck) string {
	parts := make([]string, len(checks))
	for i, c := range checks {
		parts[i] = c.String()
	}
	return strings.Join(parts, ",")
}

// good says whether one finished request met every check.
func good(r result, checks []SLOCheck) bool {
	if !r.ok {
		return false
	}
	for _, c := range checks {
		var v time.Duration
		switch c.Metric {
		case "ttft":
			v = r.ttft
		case "e2e":
			v = r.e2e
		case "itl":
			if len(r.gaps) == 0 {
				continue
			}
			var sum time.Duration
			for _, g := range r.gaps {
				sum += g
			}
			v = sum / time.Duration(len(r.gaps))
		}
		if v > c.Limit || (c.Op == "<" && v == c.Limit) {
			return false
		}
	}
	return true
}

// addGoodput fills a level's goodput fields from its requests.
func addGoodput(lv *models.LLMLevel, results []result, wall time.Duration, checks []SLOCheck, attainment float64) {
	var goodTokens int64
	for _, r := range results {
		if good(r, checks) {
			lv.Good++
			goodTokens += r.outTokens
		}
	}
	if lv.Requests > 0 {
		lv.GoodPct = round(100*float64(lv.Good)/float64(lv.Requests), 2)
		lv.MeetsSLO = lv.GoodPct >= attainment
	}
	if wall > 0 {
		lv.GoodPerSec = round(float64(lv.Good)/wall.Seconds(), 3)
		lv.GoodTokensPerSec = round(float64(goodTokens)/wall.Seconds(), 2)
	}
}

// Goodput reads the sweep against the SLO: the highest level that met it
// and the level with the most good requests per second.
func Goodput(cfg models.LLMConfig, levels []models.LLMLevel) *models.LLMGoodput {
	if cfg.SLO == "" {
		return nil
	}
	g := &models.LLMGoodput{Spec: cfg.SLO, Attainment: cfg.SLOAttainment}
	for _, l := range levels {
		if l.MeetsSLO && l.Concurrency >= g.BestConcurrency {
			g.BestConcurrency, g.BestGoodPerSec = l.Concurrency, l.GoodPerSec
		}
		if l.GoodPerSec > g.PeakGoodPerSec {
			g.PeakGoodPerSec, g.PeakConcurrency = l.GoodPerSec, l.Concurrency
		}
	}
	return g
}

// goodputVerdict is the sentence the verdict gets with an SLO.
func goodputVerdict(g *models.LLMGoodput, levels []models.LLMLevel) string {
	if g == nil || len(levels) == 0 {
		return ""
	}
	share := strconv.FormatFloat(g.Attainment, 'f', -1, 64) + "%"
	if g.BestConcurrency == 0 {
		best := levels[0]
		for _, l := range levels {
			if l.GoodPct > best.GoodPct {
				best = l
			}
		}
		return fmt.Sprintf(" Goodput (%s for %s of requests): no level met it; the best was concurrency %d with %.4g%% of requests good.",
			g.Spec, share, best.Concurrency, best.GoodPct)
	}
	s := fmt.Sprintf(" Goodput (%s for %s of requests): the highest concurrency meeting it is %d (%.3g good req/s).", g.Spec, share, g.BestConcurrency, g.BestGoodPerSec)
	for _, l := range levels {
		if l.Concurrency > g.BestConcurrency && !l.MeetsSLO && l.Requests > 0 {
			s += fmt.Sprintf(" At %d only %.4g%% were good.", l.Concurrency, l.GoodPct)
			break
		}
	}
	for _, l := range levels {
		if l.Concurrency == g.PeakConcurrency && !l.MeetsSLO && g.PeakGoodPerSec > g.BestGoodPerSec {
			s += fmt.Sprintf(" Most good req/s: %.3g at concurrency %d, where fewer than %s of requests met the SLO.", g.PeakGoodPerSec, g.PeakConcurrency, share)
			break
		}
	}
	return s
}
