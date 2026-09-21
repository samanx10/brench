package loadtest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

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
