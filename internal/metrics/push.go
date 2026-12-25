package metrics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Format is a push wire format.
type Format string

const (
	FormatOTLP   Format = "otlp"
	FormatInflux Format = "influx"
)

// Pusher sends the collector's families to a URL every Interval and once
// more at Stop. A failed push is counted and reported by Stop; it never
// stops the run.
type Pusher struct {
	Format   Format
	URL      string // the endpoint to POST to (see CheckPushURL)
	Headers  map[string]string
	Interval time.Duration
	Version  string
	Start    time.Time // when the cumulative series began
	Client   *http.Client

	c        *Collector
	stop     chan struct{}
	stopped  chan struct{}
	once     sync.Once
	mu       sync.Mutex
	pushes   int
	failures int
	lastErr  error
}

// DefaultPushInterval is how often --otlp and --influx push.
const DefaultPushInterval = 10 * time.Second

// NewPusher returns a Pusher for c; call Run to start it.
func NewPusher(c *Collector, f Format, u string, headers map[string]string, every time.Duration, version string) *Pusher {
	if every <= 0 {
		every = DefaultPushInterval
	}
	return &Pusher{Format: f, URL: u, Headers: headers, Interval: every, Version: version, Start: time.Now(),
		Client: &http.Client{Timeout: 5 * time.Second}, c: c, stop: make(chan struct{}), stopped: make(chan struct{})}
}

// Run pushes every Interval until Stop.
func (p *Pusher) Run() {
	go func() {
		defer close(p.stopped)
		t := time.NewTicker(p.Interval)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-t.C:
				p.push()
			}
		}
	}()
}

// Stop ends the loop, pushes the final values once and returns how many
// pushes failed out of how many, with the last error.
func (p *Pusher) Stop() (failed, total int, last error) {
	p.once.Do(func() {
		close(p.stop)
		<-p.stopped
		p.push()
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failures, p.pushes, p.lastErr
}

// Cancel ends the loop without a final push (a run that never started).
func (p *Pusher) Cancel() {
	p.once.Do(func() {
		close(p.stop)
		<-p.stopped
	})
}

// PushOnce sends the current values once (tests, final export).
func (p *Pusher) PushOnce() error { return p.push() }

func (p *Pusher) push() error {
	fams, ts := p.c.Collect()
	if ts.IsZero() {
		ts = time.Now()
	}
	var body []byte
	ctype := "application/json"
	switch p.Format {
	case FormatInflux:
		body, ctype = EncodeInflux(fams, ts), "text/plain; charset=utf-8"
	default:
		var err error
		if body, err = EncodeOTLP(fams, p.Version, p.Start, ts); err != nil {
			return p.done(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(body))
	if err != nil {
		return p.done(err)
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("User-Agent", "brench/"+p.Version)
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	resp, err := p.Client.Do(req)
	if err != nil {
		// The error text names the URL; drop any userinfo from it.
		return p.done(errors.New(strings.ReplaceAll(err.Error(), p.URL, RedactURL(p.URL))))
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return p.done(fmt.Errorf("%s answered %s", RedactURL(p.URL), resp.Status))
	}
	return p.done(nil)
}

func (p *Pusher) done(err error) error {
	p.mu.Lock()
	p.pushes++
	if err != nil {
		p.failures++
		p.lastErr = err
	}
	p.mu.Unlock()
	return err
}

// CheckPushURL validates a collector URL and returns the URL to POST to.
// OTLP: a base URL ("http://collector:4318") gets the standard
// /v1/metrics path; a URL with a path is used as given. Influx: the full
// write URL, for example
// http://127.0.0.1:8086/api/v2/write?org=me&bucket=brench (v2) or
// http://127.0.0.1:8086/write?db=brench (v1); a bare host gets
// /api/v2/write. Collector URLs may be private or loopback: the operator
// chose them on the command line.
func CheckPushURL(flag string, f Format, raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s wants an http:// or https:// URL, got %q", flag, RedactURL(raw))
	}
	if u.User != nil {
		return "", fmt.Errorf("%s: put credentials in --metrics-header \"Authorization: ...\", not in the URL", flag)
	}
	if u.Path == "" || u.Path == "/" {
		switch f {
		case FormatInflux:
			u.Path = "/api/v2/write"
		default:
			u.Path = "/v1/metrics"
		}
	}
	if f == FormatInflux {
		q := u.Query()
		if q.Get("precision") == "" {
			q.Set("precision", "ns")
			u.RawQuery = q.Encode()
		}
	}
	return u.String(), nil
}

// RedactURL drops userinfo and the query string (tokens often travel there).
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid URL)"
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "…"
	}
	return u.String()
}
