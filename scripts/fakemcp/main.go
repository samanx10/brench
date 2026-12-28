// Command fakemcp is a small fake MCP server on the Streamable HTTP
// transport, for testing and demonstrating brench import mcp. It speaks
// JSON-RPC 2.0 on POST /mcp, issues and checks Mcp-Session-Id (unless
// -stateless), checks MCP-Protocol-Version, and answers as JSON or, with
// -sse, as a text/event-stream. With -expire-after N a session ends after
// N tool calls: the next request with it gets 404, as a server that expires
// sessions answers. Its tools:
//
//	echo        {text}      returns the text (required argument)
//	add         {a, b}      returns a+b (required numbers)
//	slow        {ms}        sleeps ms (default -slow) and returns
//	fail        {}          returns a result with isError: true
//	delete_all  {}          does nothing, but is marked destructiveHint: true
//
//	go run ./scripts/fakemcp -addr 127.0.0.1:20475
//	go run . import mcp http://127.0.0.1:20475/mcp --allow-private -o mcp.yaml
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config shapes the server.
type Config struct {
	Stateless bool          // no Mcp-Session-Id
	SSE       bool          // answer requests as text/event-stream
	Slow      time.Duration // the slow tool's default sleep
	PageSize  int           // tools per tools/list page (0 = all on one page)
	// ExpireAfter ends a session after this many tools/call requests (0:
	// never): the next request with it gets 404.
	ExpireAfter int
}

// Versions are the protocol revisions the server accepts; the first is
// the one it picks for a client asking for something else.
var Versions = []string{"2025-06-18", "2025-03-26"}

// Stats counts what the server saw.
type Stats struct {
	Initialize int            // initialize requests answered
	Calls      map[string]int // tools/call per tool
	Sessions   int            // sessions open now
	Rejected   int            // requests refused (bad session, header or shape)
	Expired    int            // sessions ended by ExpireAfter
}

// Server is the fake.
type Server struct {
	cfg      Config
	mu       sync.Mutex
	sessions map[string]bool // id -> initialized notification seen
	used     map[string]int  // id -> tools/call requests (ExpireAfter)
	stats    Stats
}

// New returns a server.
func New(cfg Config) *Server {
	return &Server{cfg: cfg, sessions: map[string]bool{}, used: map[string]int{}, stats: Stats{Calls: map[string]int{}}}
}

// Stats returns a copy of the counters.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.Calls = make(map[string]int, len(s.stats.Calls))
	for k, v := range s.stats.Calls {
		st.Calls[k] = v
	}
	st.Sessions = len(s.sessions)
	return st
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

var tools = []tool{
	{"echo", "Returns the text it is given.", obj(map[string]any{"text": map[string]any{"type": "string"}}, "text"), map[string]any{"readOnlyHint": true}},
	{"add", "Adds two numbers.", obj(map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}, "a", "b"), map[string]any{"readOnlyHint": true}},
	{"slow", "Sleeps, then answers.", obj(map[string]any{"ms": map[string]any{"type": "integer"}}), map[string]any{"readOnlyHint": true}},
	{"fail", "Always reports a tool error (isError: true).", obj(map[string]any{}), map[string]any{"readOnlyHint": true}},
	{"delete_all", "Pretends to delete everything.", obj(map[string]any{}), map[string]any{"readOnlyHint": false, "destructiveHint": true}},
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// ServeHTTP handles /mcp.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPost:
		s.post(w, r)
	case http.MethodDelete:
		if s.cfg.Stateless {
			http.Error(w, "stateless: no sessions to end", http.StatusMethodNotAllowed)
			return
		}
		id := r.Header.Get("Mcp-Session-Id")
		s.mu.Lock()
		_, ok := s.sessions[id]
		delete(s.sessions, id)
		s.mu.Unlock()
		if !ok {
			http.Error(w, "unknown session", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		// No server-initiated stream on GET.
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "POST JSON-RPC messages to /mcp", http.StatusMethodNotAllowed)
	}
}

func (s *Server) reject(w http.ResponseWriter, status int, msg string) {
	s.mu.Lock()
	s.stats.Rejected++
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32600, "message": msg}})
}

func (s *Server) post(w http.ResponseWriter, r *http.Request) {
	accept := r.Header.Get("Accept")
	if !strings.Contains(accept, "application/json") || !strings.Contains(accept, "text/event-stream") {
		s.reject(w, http.StatusNotAcceptable, "Accept must list application/json and text/event-stream")
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		s.reject(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		s.reject(w, http.StatusBadRequest, "want one JSON-RPC 2.0 message with a method")
		return
	}
	if req.Method == "initialize" {
		s.initialize(w, req)
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !supported(v) {
		s.reject(w, http.StatusBadRequest, "unsupported MCP-Protocol-Version "+v)
		return
	}
	if !s.cfg.Stateless {
		id := r.Header.Get("Mcp-Session-Id")
		if id == "" {
			s.reject(w, http.StatusBadRequest, "missing Mcp-Session-Id")
			return
		}
		s.mu.Lock()
		_, ok := s.sessions[id]
		if ok && req.Method == "notifications/initialized" {
			s.sessions[id] = true
		}
		if ok && req.Method == "tools/call" && s.cfg.ExpireAfter > 0 {
			if s.used[id] >= s.cfg.ExpireAfter {
				delete(s.sessions, id)
				delete(s.used, id)
				s.stats.Expired++
				ok = false
			} else {
				s.used[id]++
			}
		}
		s.mu.Unlock()
		if !ok {
			s.reject(w, http.StatusNotFound, "unknown session")
			return
		}
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	}
	switch req.Method {
	case "tools/list":
		s.list(w, req)
	case "tools/call":
		s.call(w, req)
	case "ping":
		s.answer(w, req.ID, map[string]any{}, nil)
	default:
		s.answer(w, req.ID, nil, map[string]any{"code": -32601, "message": "method not found: " + req.Method})
	}
}

func supported(v string) bool {
	for _, x := range Versions {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) initialize(w http.ResponseWriter, req request) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(req.Params, &p)
	v := Versions[0]
	if supported(p.ProtocolVersion) {
		v = p.ProtocolVersion
	}
	s.mu.Lock()
	s.stats.Initialize++
	if !s.cfg.Stateless {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		s.sessions[id] = false
		w.Header().Set("Mcp-Session-Id", id)
	}
	s.mu.Unlock()
	s.answer(w, req.ID, map[string]any{
		"protocolVersion": v,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "fakemcp", "version": "1.0.0"},
	}, nil)
}

func (s *Server) list(w http.ResponseWriter, req request) {
	var p struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(req.Params, &p)
	start := 0
	if p.Cursor != "" {
		n, err := strconv.Atoi(p.Cursor)
		if err != nil || n < 0 || n > len(tools) {
			s.answer(w, req.ID, nil, map[string]any{"code": -32602, "message": "invalid cursor"})
			return
		}
		start = n
	}
	end := len(tools)
	if s.cfg.PageSize > 0 && start+s.cfg.PageSize < end {
		end = start + s.cfg.PageSize
	}
	res := map[string]any{"tools": tools[start:end]}
	if end < len(tools) {
		res["nextCursor"] = strconv.Itoa(end)
	}
	s.answer(w, req.ID, res, nil)
}

func text(s string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}}
}

func (s *Server) call(w http.ResponseWriter, req request) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.answer(w, req.ID, nil, map[string]any{"code": -32602, "message": "params must be {name, arguments}"})
		return
	}
	bad := func(msg string) { s.answer(w, req.ID, nil, map[string]any{"code": -32602, "message": msg}) }
	var res map[string]any
	switch p.Name {
	case "echo":
		t, ok := p.Arguments["text"].(string)
		if !ok {
			bad("echo needs text (a string)")
			return
		}
		res = text(t)
	case "add":
		a, ok1 := p.Arguments["a"].(float64)
		b, ok2 := p.Arguments["b"].(float64)
		if !ok1 || !ok2 {
			bad("add needs a and b (numbers)")
			return
		}
		res = text(strconv.FormatFloat(a+b, 'f', -1, 64))
	case "slow":
		d := s.cfg.Slow
		if ms, ok := p.Arguments["ms"].(float64); ok && ms >= 0 && ms <= 10_000 {
			d = time.Duration(ms) * time.Millisecond
		}
		time.Sleep(d)
		res = text("slept " + d.String())
	case "fail":
		res = text("this tool always fails")
		res["isError"] = true
	case "delete_all":
		res = text("deleted nothing (this is a fake)")
	default:
		bad("unknown tool: " + p.Name)
		return
	}
	s.mu.Lock()
	s.stats.Calls[p.Name]++
	s.mu.Unlock()
	s.answer(w, req.ID, res, nil)
}

// answer writes a JSON-RPC response, as JSON or as one SSE event.
func (s *Server) answer(w http.ResponseWriter, id json.RawMessage, result, rpcErr map[string]any) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		msg["error"] = rpcErr
	} else {
		msg["result"] = result
	}
	b, _ := json.Marshal(msg)
	if s.cfg.SSE {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:20475", "listen address")
	stateless := flag.Bool("stateless", false, "issue no Mcp-Session-Id")
	sse := flag.Bool("sse", false, "answer requests as text/event-stream")
	slow := flag.Duration("slow", 50*time.Millisecond, "the slow tool's default sleep")
	page := flag.Int("page-size", 0, "tools per tools/list page (0 = all)")
	expire := flag.Int("expire-after", 0, "end a session after N tool calls; the next request with it gets 404 (0 = never)")
	flag.Parse()
	s := New(Config{Stateless: *stateless, SSE: *sse, Slow: *slow, PageSize: *page, ExpireAfter: *expire})
	mode := "stateful"
	if *stateless {
		mode = "stateless"
	}
	if *sse {
		mode += ", SSE answers"
	}
	if *expire > 0 {
		mode += fmt.Sprintf(", sessions expire after %d tool calls", *expire)
	}
	fmt.Fprintf(os.Stderr, "fakemcp: http://%s/mcp (%s)\n", *addr, mode)
	srv := &http.Server{Addr: *addr, Handler: s, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
