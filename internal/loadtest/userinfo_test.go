package loadtest

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// The direct HTTP/1.1 path sent pre-formatted bytes without the Basic auth
// net/http derives from URL userinfo: every request to
// http://user:pass@host/ got a 401 on h1 and a 200 on net/http.
func TestURLUserinfoSendsBasicAuthOnBothClients(t *testing.T) {
	var withAuth, total atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		if u, p, ok := r.BasicAuth(); ok && u == "alice" && p == "s3cret" {
			withAuth.Add(1)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	defer func(v bool) { useH1 = v }(useH1)
	u := "http://alice:s3cret@" + srv.Listener.Addr().String() + "/"
	for _, h1 := range []bool{false, true} {
		useH1 = h1
		withAuth.Store(0)
		total.Store(0)
		fr := runEngine(t, models.TestConfig{URL: u, Workers: 1, DurationSeconds: 1, TimeoutSeconds: 2})
		if total.Load() == 0 || withAuth.Load() != total.Load() {
			t.Errorf("h1=%v: %d of %d requests carried the URL's basic auth; status %v", h1, withAuth.Load(), total.Load(), fr.StatusCodes)
		}
	}
	// An explicit Authorization header wins over the userinfo, as in net/http.
	st, err := prepareStep("GET", u, map[string]string{"Authorization": "Bearer x"}, nil, "", "")
	if err != nil || st.header.Get("Authorization") != "Bearer x" || st.url != "http://"+srv.Listener.Addr().String()+"/" {
		t.Fatalf("step %q %q err %v", st.url, st.header.Get("Authorization"), err)
	}
}

// brench run -u/--basic-auth sets the Authorization header; with credentials
// also in the URL, the flag wins on both clients and the URL's login is never
// sent, also when transport options are set (which force net/http).
func TestBasicAuthFlagWinsOverURLUserinfoOnBothClients(t *testing.T) {
	var flagAuth, total atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		total.Add(1)
		if u, p, ok := r.BasicAuth(); ok && u == "bob" && p == "flagpw" {
			flagAuth.Add(1)
		}
	}))
	defer srv.Close()
	defer func(v bool) { useH1 = v }(useH1)
	u := "http://alice:s3cret@" + srv.Listener.Addr().String() + "/"
	hdr := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("bob:flagpw"))}
	for _, mode := range []struct {
		h1   bool
		opts bool
	}{{false, false}, {true, false}, {true, true}} {
		useH1 = mode.h1
		flagAuth.Store(0)
		total.Store(0)
		cfg := models.TestConfig{URL: u, Headers: hdr, Workers: 1, DurationSeconds: 1, TimeoutSeconds: 2}
		runWithOptions(t, cfg, func(e *Engine) {
			if mode.opts {
				e.SetTransportOptions(TransportOptions{DisableKeepAlives: true})
			}
		})
		if total.Load() == 0 || flagAuth.Load() != total.Load() {
			t.Errorf("h1=%v opts=%v: %d of %d requests carried the flag's credentials", mode.h1, mode.opts, flagAuth.Load(), total.Load())
		}
	}
}
