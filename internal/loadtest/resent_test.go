package loadtest

import (
	"bufio"
	"net"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// TestResentCounted: a server that resets a kept-alive connection after
// reading every 3rd request on it (no response byte). brench's HTTP/1.1
// client sends such a GET again, as net/http does, so the reset is not an
// error: the result counts those requests in Resent, so a server that saw
// more requests than brench reports is explained.
func TestResentCounted(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var seen atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for n := 1; ; n++ {
					req, err := http.ReadRequest(br)
					if err != nil {
						return
					}
					req.Body.Close()
					seen.Add(1)
					if n%3 == 0 {
						c.(*net.TCPConn).SetLinger(0) // RST, no response
						return
					}
					if _, err := c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")); err != nil {
						return
					}
				}
			}(c)
		}
	}()
	cfg := models.TestConfig{URL: "http://" + ln.Addr().String() + "/", DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5}
	fr := runData(t, cfg, 60, nil)
	if fr.Metrics.TotalRequests != 60 {
		t.Fatalf("total %d", fr.Metrics.TotalRequests)
	}
	if fr.Resent == 0 {
		t.Fatalf("resent 0: server saw %d requests for brench's %d (%d failed)", seen.Load(), fr.Metrics.TotalRequests, fr.Metrics.FailedRequests)
	}
	if got := fr.Metrics.TotalRequests + fr.Resent; got != seen.Load() {
		t.Errorf("total %d + resent %d = %d, server saw %d", fr.Metrics.TotalRequests, fr.Resent, got, seen.Load())
	}
}
