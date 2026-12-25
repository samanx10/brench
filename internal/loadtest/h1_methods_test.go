package loadtest

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Requests with bodies are the same bytes on the wire through net/http and
// through h1: fixed Content-Length (POST, PUT, PATCH), no body (DELETE),
// unknown length (chunked) and a zero ContentLength with a body (probed).
func TestH1WireBytesWithBodiesMatchNetHTTP(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		for {
			var raw strings.Builder
			req, err := http.ReadRequest(bufio.NewReader(io.TeeReader(br, &raw)))
			if err != nil {
				return
			}
			io.Copy(io.Discard, req.Body)
			mu.Lock()
			seen = append(seen, raw.String())
			mu.Unlock()
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		}
	})
	type mk func() *http.Request
	withBody := func(method, body string) mk {
		return func() *http.Request {
			req, _ := http.NewRequest(method, url+"/items?x=1", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test", "v")
			return req
		}
	}
	unknown := func(n int64) mk {
		return func() *http.Request {
			req, _ := http.NewRequest("POST", url+"/upload", nil)
			req.Body = io.NopCloser(strings.NewReader("chunk-of-data"))
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("chunk-of-data")), nil }
			req.ContentLength = n
			return req
		}
	}
	cases := map[string]mk{
		"POST":            withBody("POST", `{"a":1}`),
		"PUT":             withBody("PUT", `{"b":2}`),
		"PATCH":           withBody("PATCH", `{"c":3}`),
		"DELETE":          func() *http.Request { r, _ := http.NewRequest("DELETE", url+"/items/7", nil); return r },
		"POST chunked":    unknown(-1),
		"POST probed len": unknown(0),
	}
	for name, newReq := range cases {
		var got [2]string
		for i, mode := range []string{"nethttp", "h1"} {
			var c *http.Client
			if mode == "h1" {
				var tr *h1Transport
				c, tr = h1Client()
				defer tr.pool.abort()
				if !tr.pool.eligible(newReq()) {
					t.Fatalf("%s: not eligible for h1", name)
				}
			} else {
				c = &http.Client{Transport: &http.Transport{DisableCompression: true}}
			}
			mu.Lock()
			seen = nil
			mu.Unlock()
			if code, body := getBody(t, c, newReq()); code != 200 || body != "ok" {
				t.Fatalf("%s %s: %d %q", name, mode, code, body)
			}
			mu.Lock()
			if len(seen) != 1 {
				mu.Unlock()
				t.Fatalf("%s %s: server saw %d requests", name, mode, len(seen))
			}
			got[i] = seen[0]
			mu.Unlock()
		}
		if got[0] != got[1] {
			t.Errorf("%s: h1 wrote\n%q\nnet/http wrote\n%q", name, got[1], got[0])
		}
		if name == "POST chunked" && !strings.Contains(got[0], "Transfer-Encoding: chunked") {
			t.Errorf("chunked case is not chunked: %q", got[0])
		}
	}
}

// A server that closes a keep-alive connection while it is idle: net/http's
// background reader drops the connection, so the next POST dials a new one
// and succeeds. h1 checks the socket before it reuses a connection for a
// request it must not resend, and gets the same result: every POST
// succeeds, each is sent once.
func TestH1PostAfterServerClosedIdle(t *testing.T) {
	for _, mode := range []string{"nethttp", "h1"} {
		var accepted, posts atomic.Int64
		url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
			accepted.Add(1)
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			io.Copy(io.Discard, req.Body)
			posts.Add(1)
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok") // keep-alive, then close
		})
		var c *http.Client
		if mode == "h1" {
			var tr *h1Transport
			c, tr = h1Client()
			defer tr.pool.abort()
		} else {
			c = &http.Client{Transport: &http.Transport{DisableCompression: true}}
		}
		for i := 0; i < 3; i++ {
			req, _ := http.NewRequest("POST", url, strings.NewReader("a=1"))
			if code, body := getBody(t, c, req); code != 200 || body != "ok" {
				t.Fatalf("%s request %d: %d %q", mode, i, code, body)
			}
			time.Sleep(50 * time.Millisecond) // the server's FIN arrives
		}
		if a, p := accepted.Load(), posts.Load(); a != 3 || p != 3 {
			t.Errorf("%s: %d connections and %d POSTs, want 3 and 3", mode, a, p)
		}
	}
}

// A POST written on a reused connection that then fails before a response
// is not sent again, by either client: the server may have acted on it.
// A GET in the same situation is retried once, by both.
func TestH1PostNotResentOnceWritten(t *testing.T) {
	for _, method := range []string{"POST", "GET"} {
		for _, mode := range []string{"nethttp", "h1"} {
			var seen atomic.Int64
			url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
				for n := 0; ; n++ {
					req, err := http.ReadRequest(br)
					if err != nil {
						return
					}
					io.Copy(io.Discard, req.Body)
					seen.Add(1)
					if n == 1 {
						return // read the second request, close without answering
					}
					io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
				}
			})
			var c *http.Client
			if mode == "h1" {
				var tr *h1Transport
				c, tr = h1Client()
				defer tr.pool.abort()
			} else {
				c = &http.Client{Transport: &http.Transport{DisableCompression: true}}
			}
			newReq := func() *http.Request {
				var body io.Reader
				if method == "POST" {
					body = strings.NewReader("a=1")
				}
				req, _ := http.NewRequest(method, url, body)
				return req
			}
			getBody(t, c, newReq())
			resp, err := c.Do(newReq())
			if resp != nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			switch method {
			case "POST":
				if err == nil || seen.Load() != 2 {
					t.Errorf("%s POST: err %v, server saw %d requests; want an error and 2", mode, err, seen.Load())
				}
			case "GET":
				if err != nil || seen.Load() != 3 {
					t.Errorf("%s GET: err %v, server saw %d requests; want a retry (3)", mode, err, seen.Load())
				}
			}
		}
	}
}

// failingConn fails its first Write after arm with nothing written, the
// way a connection reset before the request goes out does.
type failingConn struct {
	net.Conn
	arm *atomic.Bool
}

func (c *failingConn) Write(p []byte) (int, error) {
	if c.arm.CompareAndSwap(true, false) {
		return 0, &net.OpError{Op: "write", Net: "tcp", Err: io.ErrClosedPipe}
	}
	return c.Conn.Write(p)
}

// net/http resends any request, a POST too, when nothing of it reached a
// reused connection (nothingWrittenError). h1 does the same, once.
func TestH1PostRetriedWhenNothingWritten(t *testing.T) {
	var accepted, posts atomic.Int64
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		accepted.Add(1)
		for {
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			io.Copy(io.Discard, req.Body)
			posts.Add(1)
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		}
	})
	c, tr := h1Client()
	defer tr.pool.abort()
	var arm atomic.Bool
	dial := tr.pool.dial
	tr.pool.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &failingConn{Conn: conn, arm: &arm}, nil
	}
	req, _ := http.NewRequest("POST", url, strings.NewReader("a=1"))
	getBody(t, c, req)
	arm.Store(true)
	req, _ = http.NewRequest("POST", url, strings.NewReader("a=2"))
	if code, body := getBody(t, c, req); code != 200 || body != "ok" {
		t.Fatalf("retried POST: %d %q", code, body)
	}
	if a, p := accepted.Load(), posts.Load(); a != 2 || p != 2 {
		t.Fatalf("%d connections and %d POSTs, want 2 and 2", a, p)
	}
}
