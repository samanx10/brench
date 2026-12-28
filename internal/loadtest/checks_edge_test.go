package loadtest

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/samanx10/brench/internal/models"
)

// edgeBody is what /PATH answers for the response-check edge cases.
func edgeHandler(w http.ResponseWriter, r *http.Request) {
	doc := `{"data": {"id": 7, "msg": "welcome"}, "pad": "` + strings.Repeat("abc", 200) + `"}`
	switch r.URL.Path {
	case "/gzip":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		_, _ = zw.Write([]byte(doc))
		_ = zw.Close()
		_, _ = w.Write(b.Bytes())
	case "/deflate":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "deflate")
		var b bytes.Buffer
		zw, _ := flate.NewWriter(&b, flate.DefaultCompression)
		_, _ = zw.Write([]byte(doc))
		_ = zw.Close()
		_, _ = w.Write(b.Bytes())
	case "/bom":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(append([]byte("\xef\xbb\xbf"), doc...))
	case "/empty":
		w.WriteHeader(http.StatusNoContent)
	case "/latin1":
		w.Header().Set("Content-Type", "text/plain; charset=iso-8859-1")
		_, _ = w.Write([]byte("caf\xe9 welcome \xff\xfe"))
	case "/chunked":
		w.Header().Set("Content-Type", "application/json")
		f := w.(http.Flusher)
		for _, part := range []string{`{"data": `, `{"id": 7, `, `"msg": "welcome"}}`} {
			_, _ = fmt.Fprint(w, part)
			f.Flush()
		}
	case "/sse":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keep-alive\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"+
			"event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"data\":{\"id\":7,\"msg\":\"welcome\"}}}\n\n")
	case "/sse-last":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"n\": 1}\r\n\r\ndata: {\"data\":\r\ndata: {\"id\": 7}}\r\n\r\ndata: [DONE]\r\n\r\n")
	case "/echo":
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"q": %q}`, r.URL.Query().Get("q"))
	case "/multi":
		w.Header().Add("X-Tag", "a")
		w.Header().Add("X-Tag", "b")
		fmt.Fprint(w, "ok")
	default:
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, doc)
	}
}

// TestChecksOnEdgeBodies runs real requests (h1 and net/http) against
// bodies that are compressed, chunked, empty, not UTF-8, prefixed by a BOM
// or an event stream, and counts each check's passes.
func TestChecksOnEdgeBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(edgeHandler))
	defer srv.Close()
	no := false
	cases := []struct {
		name    string
		path    string
		headers map[string]string
		check   models.Check
		pass    bool
	}{
		{"gzip json", "/gzip", map[string]string{"Accept-Encoding": "gzip"}, models.Check{JSON: "data.id", Equals: ptrText("7")}, true},
		{"gzip contains", "/gzip", map[string]string{"Accept-Encoding": "gzip"}, models.Check{Contains: "welcome"}, true},
		{"gzip notContains", "/gzip", map[string]string{"Accept-Encoding": "gzip"}, models.Check{NotContains: "welcome"}, false},
		{"deflate json", "/deflate", map[string]string{"Accept-Encoding": "deflate"}, models.Check{JSON: "data.msg", Equals: ptrText("welcome")}, true},
		{"bom json", "/bom", nil, models.Check{JSON: "data.id", Equals: ptrText("7")}, true},
		{"empty contains", "/empty", nil, models.Check{Contains: "x"}, false},
		{"empty notContains", "/empty", nil, models.Check{NotContains: "x"}, true},
		{"empty json exists", "/empty", nil, models.Check{JSON: "a"}, false},
		{"empty json absent", "/empty", nil, models.Check{JSON: "a", Exists: &no}, true},
		{"latin1 contains", "/latin1", nil, models.Check{Contains: "welcome"}, true},
		{"latin1 matches byte", "/latin1", nil, models.Check{Matches: `caf. welcome`}, true}, // Go regexps read the stray byte as U+FFFD
		{"chunked json", "/chunked", nil, models.Check{JSON: "data.msg", Equals: ptrText("welcome")}, true},
		{"sse json result", "/sse", nil, models.Check{JSON: "result.data.id", Equals: ptrText("7")}, true},
		{"sse json method absent", "/sse", nil, models.Check{JSON: "method", Exists: &no}, true},
		{"sse last json event", "/sse-last", nil, models.Check{JSON: "data.id", Equals: ptrText("7")}, true},
		{"missing header", "/", nil, models.Check{Header: "X-Nope"}, false},
		{"missing header absent", "/", nil, models.Check{Header: "X-Nope", Exists: &no}, true},
		{"missing header contains", "/", nil, models.Check{Header: "X-Nope", Contains: "a"}, false},
		{"repeated header", "/multi", nil, models.Check{Header: "X-Tag", Equals: ptrText("a, b")}, true},
		{"notMatches body", "/", nil, models.Check{NotMatches: `"error"`}, true},
		{"notMatches body fails", "/", nil, models.Check{NotMatches: `welc[o]me`}, false},
		{"notMatches json", "/", nil, models.Check{JSON: "data.msg", NotMatches: `^err`}, true},
		{"notMatches header", "/", nil, models.Check{Header: "Content-Type", NotMatches: `html`}, true},
		{"notMatches header fails", "/", nil, models.Check{Header: "Content-Type", NotMatches: `json`}, false},
	}
	for _, client := range []string{"h1", "nethttp"} {
		t.Run(client, func(t *testing.T) {
			if client == "nethttp" {
				t.Setenv("BRENCH_HTTP_CLIENT", "nethttp")
			}
			for _, c := range cases {
				cfg := models.TestConfig{URL: srv.URL + c.path, DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
					Headers: c.headers, Check: []models.Check{c.check}}
				fr := runData(t, cfg, 3, nil)
				if len(fr.Checks) != 1 {
					t.Fatalf("%s: checks %+v", c.name, fr.Checks)
				}
				got := fr.Checks[0]
				want := int64(0)
				if c.pass {
					want = 3
				}
				if got.Passes != want || got.Passes+got.Fails != 3 {
					t.Errorf("%s (%s): %d passed, %d failed; want %d passed", c.name, got.Name, got.Passes, got.Fails, want)
				}
			}
		})
	}
}

// TestExtractFromCompressedAndSSEBodies: extract reads what checks read.
func TestExtractFromCompressedAndSSEBodies(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			mu.Lock()
			got = append(got, r.URL.Query().Get("id"))
			mu.Unlock()
			return
		}
		edgeHandler(w, r)
	}))
	defer srv.Close()
	for _, from := range []string{"/gzip", "/sse"} {
		got = nil
		path := "data.id"
		if from == "/sse" {
			path = "result.data.id"
		}
		cfg := models.TestConfig{DurationSeconds: 20, Workers: 1, TimeoutSeconds: 5,
			Headers: map[string]string{"Accept-Encoding": "gzip"},
			Scenario: &models.Scenario{Mode: models.ScenarioSequence, Steps: []models.Step{
				{Name: "get", URL: srv.URL + from, Extract: map[string]string{"id": path}},
				{Name: "next", URL: srv.URL + "/next?id={{.Vars.id}}"},
			}}}
		runData(t, cfg, 4, nil)
		mu.Lock()
		if len(got) == 0 || got[0] != "7" {
			t.Errorf("%s: next got ids %q, want 7", from, got)
		}
		mu.Unlock()
	}
}

func TestDecodeContentBounds(t *testing.T) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, _ = zw.Write(bytes.Repeat([]byte("a"), 1<<20)) // 1 MiB of 'a' is ~1 KiB gzipped
	_ = zw.Close()
	h := http.Header{"Content-Encoding": {"gzip"}}
	if out := decodeContent(h, b.Bytes(), 4096); len(out) != 4096 {
		t.Fatalf("a gzip bomb decoded to %d bytes, want the 4096 limit", len(out))
	}
	if out := decodeContent(http.Header{"Content-Encoding": {"br"}}, []byte("raw"), 10); string(out) != "raw" {
		t.Fatalf("br: %q", out)
	}
	if out := decodeContent(h, []byte("not gzip"), 10); string(out) != "not gzip" {
		t.Fatalf("bad gzip: %q", out)
	}
}

// TestProbeChecksReadCompressedBody: --once (Engine.Probe) decodes the
// body for its checks and extract, and still reports the bytes received.
func TestProbeChecksReadCompressedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(edgeHandler))
	defer srv.Close()
	cfg := models.TestConfig{URL: srv.URL + "/gzip", Workers: 1, DurationSeconds: 1, TimeoutSeconds: 5,
		Headers: map[string]string{"Accept-Encoding": "gzip"},
		Check:   []models.Check{{JSON: "data.id", Equals: ptrText("7")}, {Contains: "welcome"}}}
	e := NewEngine("probe", cfg, testLimits())
	steps, err := e.Probe(context.Background())
	if err != nil || len(steps) != 1 {
		t.Fatalf("%v %+v", err, steps)
	}
	for _, c := range steps[0].Checks {
		if !c.Passed {
			t.Errorf("%s failed on a gzip body", c.Name)
		}
	}
	if steps[0].ResponseSize >= 600 {
		t.Errorf("ResponseSize %d: want the compressed size", steps[0].ResponseSize)
	}
}

func TestDecodeJSONEventStreams(t *testing.T) {
	for _, c := range []struct {
		body, path, want string
	}{
		{"data: {\"a\": 1}\n\ndata: {\"a\": 2}\n\n", "a", "2"},
		{"event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"x\":\"y\"}}\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"note\"}\n\n", "result.x", "y"},
		{"data: {\"a\":\r\ndata: [1, 2]}\r\n\r\ndata: [DONE]\r\n", "a.1", "2"},
		{": ping\rdata:{\"a\": \"no space\"}\r\r", "a", "no space"},
		{"data: {\"a\": \"no blank line at the end\"}", "a", "no blank line at the end"},
		{"\xef\xbb\xbf{\"a\": \"bom\"}", "a", "bom"},
	} {
		v, ok := decodeJSON([]byte(c.body))
		if !ok {
			t.Errorf("%q: not decoded", c.body)
			continue
		}
		got, found := lookupPath(v, strings.Split(c.path, "."))
		if !found || jsonString(got) != c.want {
			t.Errorf("%q: %s = %v, want %s", c.body, c.path, got, c.want)
		}
	}
	for _, bad := range []string{"", "data: not json\n\n", "<html>data: {}</html>", ": only a comment\n\n"} {
		if _, ok := decodeJSON([]byte(bad)); ok {
			t.Errorf("%q decoded", bad)
		}
	}
}
