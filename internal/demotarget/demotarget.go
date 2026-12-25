// Package demotarget is a tiny HTTP server built into the brench binary, so
// `brench quickstart` can show a real benchmark without the user starting a
// server first. It has the same routes as scripts/target (the server brench
// is verified against) and listens on loopback only.
//
//	/                       200, 12-byte body, no delay
//	/sleep?ms=N             sleeps N ms, then 200
//	/stall?every=S&for=MS   instant, except that for MS ms out of every S
//	                        seconds every request is held until the stall
//	                        ends (like a GC pause or a database lock)
//	/status?code=N          responds with status N
//	/json                   {"id": <n>, "token": "t-<n>"}
//	/ws/echo, /ws/subscribe WebSocket routes from internal/prototarget
package demotarget

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/samanx10/brench/internal/prototarget"
)

var helloBody = []byte("hello brench") // 12 bytes, like scripts/target

// Handler returns the demo routes. Stalls are aligned to start.
func Handler(start time.Time) http.Handler {
	var jsonSeq atomic.Int64
	mux := http.NewServeMux()
	mux.Handle("/ws/", prototarget.WSHandler(start))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write(helloBody)
	})
	mux.HandleFunc("/sleep", func(w http.ResponseWriter, r *http.Request) {
		ms := intParam(r, "ms", 0, 0, 60_000)
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Write(helloBody)
	})
	mux.HandleFunc("/stall", func(w http.ResponseWriter, r *http.Request) {
		every := time.Duration(intParam(r, "every", 2, 1, 3600)) * time.Second
		stall := time.Duration(intParam(r, "for", 500, 0, 3_600_000)) * time.Millisecond
		if phase := time.Since(start) % every; phase < stall {
			select {
			case <-time.After(stall - phase):
			case <-r.Context().Done():
				return
			}
		}
		w.Write(helloBody)
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(intParam(r, "code", 200, 100, 599))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		n := jsonSeq.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id": %d, "token": "t-%d"}`, n, n)
	})
	return mux
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return max(lo, min(hi, v))
}

// Server is a running demo target.
type Server struct {
	// URL is the base address, e.g. http://127.0.0.1:52011 (no trailing slash).
	URL string
	srv *http.Server
	ln  net.Listener
}

// Start listens on addr, which must be a loopback address ("127.0.0.1:0"
// picks a free port), and serves Handler until Close.
func Start(addr string) (*Server, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("the demo target only listens on loopback addresses, not %q", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{
		URL: "http://" + ln.Addr().String(),
		srv: &http.Server{Handler: Handler(time.Now()), ReadHeaderTimeout: 5 * time.Second},
		ln:  ln,
	}
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = err // the benchmark reports connection errors itself
		}
	}()
	return s, nil
}

// Close stops the server, giving open requests up to two seconds.
func (s *Server) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.srv.Shutdown(ctx); err != nil {
		return s.srv.Close()
	}
	return nil
}
