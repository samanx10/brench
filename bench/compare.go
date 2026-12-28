package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/samanx10/brench/internal/compare"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// CompareOptions describes an A/B comparison (brench vs A B): the same load
// against two targets in interleaved rounds (A,B then B,A, ...) so drift on
// the machine hits both sides alike. Each metric is tested across rounds
// with a Mann-Whitney U test and a bootstrap confidence interval.
type CompareOptions struct {
	// A and B are the two targets; A is usually the baseline and B the
	// candidate.
	A, B string
	// LabelA and LabelB name the sides in the verdict (default "A", "B").
	LabelA, LabelB string
	// Load is the request and load shape both sides share. Its URL,
	// Duration and Requests are ignored: each round runs Round on A and
	// then on B. Warmup runs once per side, before its first round.
	Load Options
	// Rounds per side (default 6, the smallest count that can reach
	// p < 0.01; 4 can reach p < 0.05).
	Rounds int
	// Round is how long each round runs (default 10s; whole seconds).
	Round time.Duration
	// Alpha is the significance level (default 0.05).
	Alpha float64
	// MinChange is the smallest change that counts as a difference, as a
	// fraction (default 0.05: 5%).
	MinChange float64
}

// Comparison is the outcome of Compare.
type Comparison struct {
	// Status is StatusCompleted, StatusCancelled or StatusFailed.
	Status string
	// Winner is "a", "b" or "" when no metric differs significantly.
	Winner string
	// Verdict is one plain sentence, such as
	// "B is 2.9x faster at p99 (95% CI 2.7x-3.1x, p < 0.001)".
	Verdict string
	// Metrics compares p50, p95, p99, p999, throughput and errorRate.
	Metrics []ComparedMetric
	// A and B are each side's rounds merged into one result (histograms
	// added, never averaged).
	A, B *Result

	report models.Comparison
}

// ComparedMetric is one metric of a Comparison.
type ComparedMetric struct {
	Name          string  // "p50", "p95", "p99", "p999", "throughput", "errorRate"
	Unit          string  // "ms", "req/s", "%"
	LowerIsBetter bool    // true for latency and errors
	A, B          float64 // each side's merged value, in Unit
	Ratio         float64 // median per-round B/A
	CILow, CIHigh float64 // 95% bootstrap CI of Ratio
	P             float64 // Mann-Whitney U p-value
	Significant   bool    // p below Alpha and the change at least MinChange
	Better        string  // "a", "b" or "" (no significant difference)
}

// Metric returns the named metric and whether it is present.
func (c *Comparison) Metric(name string) (ComparedMetric, bool) {
	for _, m := range c.Metrics {
		if m.Name == name {
			return m, true
		}
	}
	return ComparedMetric{}, false
}

// Regressions lists the metrics where B is significantly worse than A.
func (c *Comparison) Regressions() []ComparedMetric {
	var out []ComparedMetric
	for _, m := range c.Metrics {
		if m.Significant && m.Better == "a" {
			out = append(out, m)
		}
	}
	return out
}

// JSON returns the comparison as brench vs --json writes it
// (docs/report-schema.md), with secrets redacted.
func (c *Comparison) JSON() ([]byte, error) {
	var b bytes.Buffer
	if err := c.WriteJSON(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// WriteJSON writes JSON's document to w.
func (c *Comparison) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(compare.Redact(c.report))
}

// Compare runs an interleaved A/B comparison and returns its verdict. It
// blocks for 2 x Rounds x Round plus warmup. Cancelling ctx stops it: the
// rounds finished so far are analysed and returned with ctx's error.
func Compare(ctx context.Context, o CompareOptions) (*Comparison, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if o.A == "" || o.B == "" {
		return nil, errors.New("bench: Compare needs two targets: set CompareOptions.A and B")
	}
	if o.Round < 0 {
		return nil, errors.New("bench: CompareOptions.Round must not be negative")
	}
	if o.Load.file != nil || len(o.Load.Steps) > 0 {
		return nil, errors.New("bench: Compare sends one request shape to A and B: Load cannot come from LoadFile or have Steps")
	}
	load := o.Load
	load.URL = o.A
	load.Requests = 0
	load.Duration = time.Second
	base, limits, err := load.testConfig()
	if err != nil {
		return nil, err
	}
	base.URL = ""
	cfg := models.VsConfig{
		Base:         base,
		TargetA:      o.A,
		TargetB:      o.B,
		LabelA:       o.LabelA,
		LabelB:       o.LabelB,
		Rounds:       o.Rounds,
		RoundSeconds: wholeSeconds(o.Round),
		Alpha:        o.Alpha,
		MinChange:    o.MinChange,
	}
	id := fmt.Sprintf("lib-vs-%d-%d", time.Now().UnixNano(), runSeq.Add(1))
	r, err := compare.New(id, cfg, limits)
	if err != nil {
		if errors.Is(err, loadtest.ErrPrivateAddress) {
			return nil, fmt.Errorf("bench: %w (set Load.AllowPrivate to test a local or private address you own)", err)
		}
		return nil, fmt.Errorf("bench: %w", err)
	}
	{
		tlsCfg, seed, logger := o.Load.TLSConfig, o.Load.Seed, o.Load.logger()
		r.SetEngineSetup(func(e *loadtest.Engine) {
			e.SetLogger(logger)
			if tlsCfg != nil {
				e.SetTLSConfig(tlsCfg.Clone())
			}
			if seed != nil {
				e.SetSeed(*seed)
			}
		})
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("bench: not started: %w", err)
	}
	r.Start(ctx)
	r.Wait()
	rep := r.Result()
	out := newComparison(rep)
	switch {
	case rep.Status == models.StatusFailed:
		return out, fmt.Errorf("bench: comparison failed: %s", rep.Error)
	case ctx.Err() != nil:
		return out, fmt.Errorf("bench: comparison cancelled: %w", ctx.Err())
	}
	return out, nil
}

func newComparison(c models.Comparison) *Comparison {
	out := &Comparison{Status: c.Status, Winner: c.Winner, Verdict: c.Verdict, report: c}
	for _, m := range c.Metrics {
		out.Metrics = append(out.Metrics, ComparedMetric{
			Name: m.Name, Unit: m.Unit, LowerIsBetter: m.LowerIsBetter,
			A: m.A, B: m.B, Ratio: m.Ratio, CILow: m.CILow, CIHigh: m.CIHigh,
			P: m.P, Significant: m.Significant, Better: m.Better,
		})
	}
	a, b := c.A.Result, c.B.Result
	finishReport(&a)
	finishReport(&b)
	out.A, out.B = newResult(a), newResult(b)
	return out
}
