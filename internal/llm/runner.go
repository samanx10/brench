package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samanx10/brench/internal/clock"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Limits for a sweep. They keep brench llm from becoming a hammer.
const (
	MaxConcurrency     = 256
	MaxLevels          = 12
	MaxDurationSeconds = 600
	MaxRequestsLevel   = 100000
	MaxTokensLimit     = 32768
)

// Options are the runtime settings that are not part of the stored config.
type Options struct {
	APIKey       string // sent as a Bearer token, never stored or printed
	AllowPrivate bool
	// AllowLoopback allows this machine only (--allow-loopback).
	AllowLoopback bool
	NoUsage       bool // do not send stream_options.include_usage
	// Progress, if set, is called after every finished request.
	Progress func(level, done int, concurrency int)
	// Observe, if set, gets every finished request (live dashboards, live.go).
	Observe func(level int, s Sample)
	Client  *http.Client // optional, for tests
}

// Validate normalises cfg and checks it against the limits and safety rules.
func Validate(cfg *models.LLMConfig, allowPrivate bool) error {
	return ValidateWith(cfg, models.Limits{AllowPrivate: allowPrivate})
}

// ValidateWith is Validate with the address rule of limits (AllowPrivate,
// or AllowLoopback for this machine only).
func ValidateWith(cfg *models.LLMConfig, limits models.Limits) error {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		return errors.New("no server given: pass --base-url with the OpenAI-compatible API root, for example --base-url http://127.0.0.1:11434/v1 (Ollama) or http://127.0.0.1:8000/v1 (vLLM)")
	}
	if err := loadtest.ValidateTargetFor(cfg.BaseURL, limits); err != nil {
		return err
	}
	if cfg.Model == "" {
		return errors.New("no model given: pass --model NAME with a model the server has loaded (for example --model llama3.2; GET BASE_URL/models lists them)")
	}
	if len(cfg.Concurrency) == 0 {
		cfg.Concurrency = []int{1}
	}
	if len(cfg.Concurrency) > MaxLevels {
		return fmt.Errorf("-c lists %d concurrency levels; at most %d are allowed: drop some, for example -c 1,4,16,64", len(cfg.Concurrency), MaxLevels)
	}
	for _, c := range cfg.Concurrency {
		if c < 1 || c > MaxConcurrency {
			return fmt.Errorf("concurrency %d in -c is out of range: each level must be 1-%d", c, MaxConcurrency)
		}
	}
	if cfg.RequestsPerLevel < 0 || cfg.RequestsPerLevel > MaxRequestsLevel {
		return fmt.Errorf("-n %d is out of range: requests per level must be 0-%d (0 means run each level for --duration)", cfg.RequestsPerLevel, MaxRequestsLevel)
	}
	if cfg.RequestsPerLevel == 0 && cfg.DurationSeconds <= 0 {
		cfg.DurationSeconds = 30
	}
	if cfg.DurationSeconds > MaxDurationSeconds {
		return fmt.Errorf("--duration %ds per level is over the %ds limit: shorten it, or use -n to send a fixed number of requests per level", cfg.DurationSeconds, MaxDurationSeconds)
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 256
	}
	if cfg.MaxTokens > MaxTokensLimit {
		return fmt.Errorf("--max-tokens %d is over the limit of %d", cfg.MaxTokens, MaxTokensLimit)
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = 120
	}
	if cfg.Prompt == "" {
		if cfg.PromptSet == "" {
			cfg.PromptSet = "medium"
		}
		if _, ok := PromptSets[cfg.PromptSet]; !ok {
			return fmt.Errorf("unknown prompt set %q: choose short, medium or long, or give your own with --prompt-file", cfg.PromptSet)
		}
	} else {
		cfg.PromptSet = ""
	}
	if strings.TrimSpace(cfg.SLO) == "" {
		cfg.SLO = ""
		if cfg.SLOAttainment != 0 {
			return errors.New("--slo-attainment needs --slo: give the per-request checks, for example --slo 'ttft<500ms,itl<50ms'")
		}
		return nil
	}
	checks, err := ParseSLO(cfg.SLO)
	if err != nil {
		return err
	}
	cfg.SLO = SLOSpec(checks)
	if cfg.SLOAttainment == 0 {
		cfg.SLOAttainment = DefaultAttainment
	}
	if cfg.SLOAttainment < 1 || cfg.SLOAttainment > 100 {
		return fmt.Errorf("--slo-attainment %g is out of range: the share of good requests a level needs, 1-100%%", cfg.SLOAttainment)
	}
	return nil
}

// result of one streamed request.
type result struct {
	ok           bool
	status       int
	errKind      string
	ttft         time.Duration
	e2e          time.Duration
	gaps         []time.Duration
	chunks       int64 // content deltas
	outTokens    int64 // from usage, or chunks
	promptTokens int64
	usage        bool
}

type requester struct {
	client *http.Client
	url    string
	body   []byte
	apiKey string
	prompt string
}

func (q *requester) do(ctx context.Context) result {
	var r result
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.url, bytes.NewReader(q.body))
	if err != nil {
		r.errKind = "request"
		return r
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", loadtest.UserAgent())
	if q.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+q.apiKey)
	}
	start := clock.Now()
	resp, err := q.client.Do(req)
	if err != nil {
		r.errKind = classify(ctx, err)
		return r
	}
	defer resp.Body.Close()
	r.status = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		r.errKind = fmt.Sprintf("http %d", resp.StatusCode)
		return r
	}
	sse := newSSEReader(resp.Body)
	var last time.Time
	done, finished := false, false
	for !done {
		data, err := sse.next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			r.errKind = classify(ctx, err)
			return r
		}
		now := clock.Now()
		if bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
			done = true
			break
		}
		c, err := parseChunk(data)
		if err != nil {
			r.errKind = "bad chunk"
			return r
		}
		if c.Error != nil {
			r.errKind = "stream error"
			return r
		}
		if c.Usage != nil {
			r.usage = true
			r.outTokens = c.Usage.CompletionTokens
			r.promptTokens = c.Usage.PromptTokens
		}
		for _, ch := range c.Choices {
			if ch.Delta.Content != "" || ch.Delta.ReasoningContent != "" {
				if r.chunks == 0 {
					r.ttft = now.Sub(start)
				} else {
					r.gaps = append(r.gaps, now.Sub(last))
				}
				last = now
				r.chunks++
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				finished = true
			}
		}
	}
	r.e2e = clock.Since(start)
	if !done && !finished {
		r.errKind = "stream cut" // body ended without [DONE] or a finish_reason
		return r
	}
	if r.chunks == 0 {
		r.errKind = "no tokens"
		return r
	}
	if !r.usage {
		r.outTokens = r.chunks
		r.promptTokens = int64(len(q.prompt)+3) / 4
	}
	r.ok = true
	return r
}

func classify(ctx context.Context, err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, loadtest.ErrPrivateAddress):
		return "private address blocked"
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(msg, "Client.Timeout"), strings.Contains(msg, "timeout"):
		return "timeout"
	case ctx.Err() != nil:
		return "cancelled"
	case errors.Is(err, errLineTooLong):
		return "line too long"
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "actively refused"):
		return "connection refused"
	case errors.Is(err, io.ErrUnexpectedEOF), strings.Contains(msg, "reset"), strings.Contains(msg, "EOF"):
		return "stream cut"
	}
	return "network"
}

// Run executes the sweep. A cancelled ctx stops the sweep; finished levels
// are kept and the run is marked "cancelled".
func Run(ctx context.Context, cfg models.LLMConfig, opt Options) models.LLMRun {
	run := models.LLMRun{SchemaVersion: models.SchemaVersion, CreatedAt: time.Now().UTC(), Config: cfg, Status: "running", Environment: loadtest.Environment()}
	if err := ValidateWith(&run.Config, models.Limits{AllowPrivate: opt.AllowPrivate, AllowLoopback: opt.AllowLoopback}); err != nil {
		run.Status, run.Error = "failed", err.Error()
		return run
	}
	cfg = run.Config
	prompt := cfg.Prompt
	if prompt == "" {
		prompt = PromptSets[cfg.PromptSet]
	}
	body := map[string]any{
		"model":       cfg.Model,
		"messages":    []map[string]string{{"role": "user", "content": prompt}},
		"stream":      true,
		"max_tokens":  cfg.MaxTokens,
		"temperature": cfg.Temperature,
	}
	if !opt.NoUsage {
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	raw, _ := json.Marshal(body)
	maxC := 1
	for _, c := range cfg.Concurrency {
		maxC = max(maxC, c)
	}
	client := opt.Client
	if client == nil {
		client = loadtest.NewGuardedClientFor(models.Limits{AllowPrivate: opt.AllowPrivate, AllowLoopback: opt.AllowLoopback}, maxC, time.Duration(cfg.TimeoutSeconds)*time.Second)
	}
	q := &requester{client: client, url: cfg.BaseURL + "/chat/completions", body: raw, apiKey: opt.APIKey, prompt: prompt}
	var checks []SLOCheck
	if cfg.SLO != "" {
		checks, _ = ParseSLO(cfg.SLO) // Validate parsed it
	}
	for i, c := range cfg.Concurrency {
		if ctx.Err() != nil {
			break
		}
		run.Levels = append(run.Levels, runLevel(ctx, q, cfg, c, i, opt.Progress, opt.Observe, checks))
	}
	run.Status = "completed"
	if ctx.Err() != nil {
		run.Status = "cancelled"
	}
	run.Goodput = Goodput(cfg, run.Levels)
	run.Verdict = Verdict(run.Levels) + goodputVerdict(run.Goodput, run.Levels)
	return run
}

func runLevel(ctx context.Context, q *requester, cfg models.LLMConfig, conc, idx int, progress func(int, int, int), observe func(int, Sample), checks []SLOCheck) models.LLMLevel {
	var (
		mu      sync.Mutex
		results []result
		issued  int64
		wg      sync.WaitGroup
	)
	var deadline time.Time
	if cfg.RequestsPerLevel == 0 {
		deadline = clock.Now().Add(time.Duration(cfg.DurationSeconds) * time.Second)
	}
	start := clock.Now()
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				mu.Lock()
				if cfg.RequestsPerLevel > 0 && issued >= int64(cfg.RequestsPerLevel) {
					mu.Unlock()
					return
				}
				if !deadline.IsZero() && !clock.Now().Before(deadline) {
					mu.Unlock()
					return
				}
				issued++
				mu.Unlock()
				r := q.do(ctx)
				if r.errKind == "cancelled" {
					return // user stop: not a failure of the target
				}
				mu.Lock()
				results = append(results, r)
				n := len(results)
				mu.Unlock()
				if progress != nil {
					progress(idx, n, conc)
				}
				if observe != nil {
					observe(idx, r.sample())
				}
			}
		}()
	}
	wg.Wait()
	wall := clock.Since(start)
	lv := aggregate(conc, results, wall)
	if len(checks) > 0 {
		addGoodput(&lv, results, wall, checks, cfg.SLOAttainment)
	}
	return lv
}

func aggregate(conc int, results []result, wall time.Duration) models.LLMLevel {
	lv := models.LLMLevel{Concurrency: conc, StatusCodes: map[int]int64{}}
	var ttft, itl, e2e loadtest.Histogram
	var perStream []float64
	for _, r := range results {
		lv.Requests++
		if r.status != 0 {
			lv.StatusCodes[r.status]++
		}
		if !r.ok {
			lv.Failed++
			if lv.Errors == nil {
				lv.Errors = map[string]int64{}
			}
			lv.Errors[r.errKind]++
			continue
		}
		ttft.Record(r.ttft)
		e2e.Record(r.e2e)
		for _, g := range r.gaps {
			itl.Record(g)
		}
		lv.OutputTokens += r.outTokens
		lv.Chunks += r.chunks
		lv.PromptTokens += r.promptTokens
		if !r.usage {
			lv.TokensEstimated = true
		}
		// The first token arrived at TTFT: the n-1 after it took e2e-ttft
		// (n/(e2e-ttft) read 20 tok/s for two tokens 100 ms apart).
		if gen := r.e2e - r.ttft; gen > 0 && r.outTokens > 1 {
			perStream = append(perStream, float64(r.outTokens-1)/gen.Seconds())
		}
	}
	lv.TTFT, lv.ITL, lv.E2E = ttft.Stats(), itl.Stats(), e2e.Stats()
	lv.PerStreamTokensPerSec = floatStats(perStream)
	// Microseconds, not milliseconds: a fast level (a local fake server) can
	// finish in under 0.5 ms, and rounding that to 0 s made the stored wall
	// time disagree with the tokens/s computed from it.
	lv.WallSeconds = round(wall.Seconds(), 6)
	if wall > 0 {
		lv.OutputTokensPerSec = round(float64(lv.OutputTokens)/wall.Seconds(), 2)
	}
	return lv
}

// floatStats summarises a small set of values (one per request) exactly.
func floatStats(v []float64) models.LatencyStats {
	if len(v) == 0 {
		return models.LatencyStats{}
	}
	sort.Float64s(v)
	q := func(p float64) float64 {
		i := int(p*float64(len(v))+0.999999) - 1
		return round(v[min(max(i, 0), len(v)-1)], 2)
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return models.LatencyStats{Count: int64(len(v)), Min: round(v[0], 2), Avg: round(sum/float64(len(v)), 2),
		P50: q(0.5), P90: q(0.9), P95: q(0.95), P99: q(0.99), Max: round(v[len(v)-1], 2)}
}

func round(v float64, d int) float64 {
	p := 1.0
	for i := 0; i < d; i++ {
		p *= 10
	}
	if v < 0 {
		return -float64(int64(-v*p+0.5)) / p
	}
	return float64(int64(v*p+0.5)) / p
}
