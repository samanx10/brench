package loadtest

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// A server whose status line changes per response made one error kind per
// request (369 requests, 369 kinds) carrying the server's bytes into the
// report. The quoted bytes are dropped and the kinds stay bounded.
func TestMalformedResponsesShareOneErrorKind(t *testing.T) {
	var n atomic.Int64
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		if _, err := http.ReadRequest(br); err != nil {
			return
		}
		fmt.Fprintf(c, "HTTP/1.1 2x%d OK\r\nContent-Length: 0\r\n\r\n", n.Add(1))
	})
	for _, h1 := range []bool{false, true} {
		func() {
			defer func(v bool) { useH1 = v }(useH1)
			useH1 = h1
			fr := runEngine(t, models.TestConfig{URL: url + "/", Method: "GET", Workers: 4, DurationSeconds: 1, TimeoutSeconds: 2})
			if fr.Metrics.FailedRequests < 10 {
				t.Fatalf("h1=%v: %d failed, want many", h1, fr.Metrics.FailedRequests)
			}
			if len(fr.Errors) != 1 {
				t.Errorf("h1=%v: %d error kinds for %d requests, want 1", h1, len(fr.Errors), fr.Metrics.TotalRequests)
			}
			for k := range fr.Errors {
				if strings.Contains(k, "2x") {
					t.Errorf("h1=%v: error kind %q repeats server bytes", h1, k)
				}
			}
		}()
	}
}

func TestErrorKindsAreBounded(t *testing.T) {
	m := map[string]int64{}
	for i := range 1000 {
		countError(m, fmt.Sprint("kind ", i))
	}
	if len(m) != maxErrorKinds+1 || m[errOtherKinds] != 1000-maxErrorKinds {
		t.Fatalf("%d kinds, other %d", len(m), m[errOtherKinds])
	}
	if got := withoutServerBytes(`malformed HTTP response "\x00ab"`); got != `malformed HTTP response "…"` {
		t.Fatalf("got %q", got)
	}
}
