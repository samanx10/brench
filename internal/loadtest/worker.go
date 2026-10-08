package loadtest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"api-benchmark/internal/models"

	"golang.org/x/time/rate"
)

// worker runs loop until context cancelled
func worker(ctx context.Context, client *http.Client, cfg testConfigInternal, limiter *rate.Limiter, metrics *Metrics, responseBodyLimit int64) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// rate limiting via token bucket
		if limiter != nil {
			if err := limiter.Wait(ctx); err != nil {
				return
			}
		}

		// create request with context
		var bodyReader io.Reader
		if cfg.body != "" {
			bodyReader = bytes.NewReader([]byte(cfg.body))
		}
		req, err := http.NewRequestWithContext(ctx, cfg.method, cfg.url, bodyReader)
		if err != nil {
			metrics.Record(0, 0, categorizeError(err), false)
			continue
		}
		for k, v := range cfg.headers {
			// skip empty
			if k == "" {
				continue
			}
			req.Header.Set(k, v)
		}
		if cfg.body != "" && req.Header.Get("Content-Type") == "" {
			// default if body present and no CT
			req.Header.Set("Content-Type", "application/json")
		}

		start := time.Now()
		resp, err := client.Do(req)
		latency := time.Since(start)

		if err != nil {
			// context cancellation is not counted as error spam but as cancelled
			if ctx.Err() != nil {
				return
			}
			metrics.Record(0, latency, categorizeError(err), false)
			continue
		}
		// drain and cap body to allow connection reuse
		if resp.Body != nil {
			_, _ = io.CopyN(io.Discard, resp.Body, responseBodyLimit+1)
			resp.Body.Close()
		}
		success := isSuccess(resp.StatusCode)
		metrics.Record(resp.StatusCode, latency, "", success)
	}
}

// scenarioWorker executes weighted steps with templating and extractor
func scenarioWorker(ctx context.Context, client *http.Client, cfg models.TestConfig, limiter *rate.Limiter, metrics *Metrics, responseBodyLimit int64) {
	// per-worker state for prev extractor
	prev := make(map[string]interface{})
	// pre-seed RandInt helper via global rand
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if limiter != nil {
			if err := limiter.Wait(ctx); err != nil {
				return
			}
		}
		step := pickStep(cfg.Scenario)
		// build headers (inherit global + step)
		headers := make(map[string]string)
		for k, v := range cfg.Headers {
			headers[k] = v
		}
		for k, v := range step.Headers {
			headers[k] = v
		}
		method := step.Method
		if method == "" {
			method = "GET"
		}
		urlStr := step.URL
		if urlStr == "" {
			urlStr = cfg.URL
		}
		bodyStr := step.Body
		if bodyStr == "" && step.Method == "" {
			bodyStr = cfg.Body
		}
		// templating data
		data := map[string]interface{}{
			"RandInt": rand.Intn(1000000),
			"Prev":    prev,
		}
		// also expose prev flat keys for {{.Prev.field}}
		for k, v := range prev {
			data[k] = v
		}
		if strings.Contains(bodyStr, "{{") {
			if rendered, err := renderTemplate(bodyStr, data); err == nil {
				bodyStr = rendered
			}
		}
		if strings.Contains(urlStr, "{{") {
			if rendered, err := renderTemplate(urlStr, data); err == nil {
				urlStr = rendered
			}
		}
		var bodyReader io.Reader
		if bodyStr != "" {
			bodyReader = bytes.NewReader([]byte(bodyStr))
		}
		req, err := http.NewRequestWithContext(ctx, method, urlStr, bodyReader)
		if err != nil {
			metrics.Record(0, 0, categorizeError(err), false)
			continue
		}
		for k, v := range headers {
			if k == "" {
				continue
			}
			req.Header.Set(k, v)
		}
		if bodyStr != "" && req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/json")
		}
		start := time.Now()
		resp, err := client.Do(req)
		latency := time.Since(start)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			metrics.Record(0, latency, categorizeError(err), false)
			continue
		}
		// read body for extractor (bounded)
		var bodyBytes []byte
		if resp.Body != nil {
			limited := io.LimitReader(resp.Body, responseBodyLimit+1)
			bodyBytes, _ = io.ReadAll(limited)
			resp.Body.Close()
		}
		// extractor
		if step.Extractor != "" && len(bodyBytes) > 0 {
			val := extractJSON(bodyBytes, step.Extractor)
			if val != "" {
				// try to store as json number/string, otherwise string
				var jv interface{}
				if err := json.Unmarshal([]byte(val), &jv); err == nil {
					prev["value"] = jv
				} else {
					prev["value"] = val
				}
				prev[strings.TrimPrefix(step.Extractor, ".")] = val
				prev["prev"] = val
			}
		}
		success := isSuccess(resp.StatusCode)
		metrics.Record(resp.StatusCode, latency, "", success)
	}
}

func isSuccess(code int) bool {
	return code >= 200 && code < 400
}

func categorizeError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "connection refused"):
		return "connection refused"
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "DNS"):
		return "DNS failure"
	case strings.Contains(msg, "tls"):
		return "TLS failure"
	case strings.Contains(msg, "connection reset"):
		return "connection reset"
	case strings.Contains(msg, "context canceled"):
		return "context cancellation"
	default:
		// truncate long messages
		if len(msg) > 120 {
			msg = msg[:120]
		}
		return "network error: " + msg
	}
}

type testConfigInternal struct {
	url     string
	method  string
	headers map[string]string
	body    string
}
