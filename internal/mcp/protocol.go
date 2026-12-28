// Package mcp is brench's Model Context Protocol server: JSON-RPC 2.0 over
// stdio, newline-delimited, protocol revision 2025-06-18. It lets coding agents
// (Claude Code, Claude Desktop, Cursor, Codex, ...) run benchmarks, read
// history and get plain-English readings of reports.
//
// Stdout carries protocol messages only. Everything else (logs, engine
// warnings) goes to the log writer, which the CLI points at stderr.
//
// The protocol layer is hand-written on the standard library; there are no
// third-party dependencies.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
)

// ProtocolVersion is the MCP revision this server implements.
const ProtocolVersion = "2025-06-18"

// supportedVersions lists revisions we can speak. If a client asks for one of
// these we echo it; otherwise we answer with ProtocolVersion and let the
// client decide (MCP lifecycle rules).
var supportedVersions = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

// maxMessageBytes caps one incoming line so a broken client cannot exhaust memory.
const maxMessageBytes = 8 << 20

// JSON-RPC 2.0 error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (r request) isNotification() bool { return len(r.ID) == 0 || string(r.ID) == "null" }

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

func errInvalidParams(format string, args ...any) *rpcError {
	return &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf(format, args...)}
}

// conn is one client session: a reader, a serialized writer and the set of
// in-flight requests that a notifications/cancelled can stop.
type conn struct {
	srv *Server
	out io.Writer

	wmu sync.Mutex

	mu       sync.Mutex
	inflight map[string]context.CancelFunc
	// cancelled holds in-flight ids the client cancelled: MCP says the
	// receiver should not respond to them
	cancelled map[string]bool
	wg        sync.WaitGroup
}

func (c *conn) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		c.srv.log.Error("mcp: marshal message", "err", err)
		return
	}
	b = append(b, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.out.Write(b); err != nil {
		c.srv.log.Error("mcp: write message", "err", err)
	}
}

func (c *conn) reply(id json.RawMessage, result any) {
	c.write(response{JSONRPC: "2.0", ID: id, Result: result})
}

func (c *conn) fail(id json.RawMessage, e *rpcError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	c.write(response{JSONRPC: "2.0", ID: id, Error: e})
}

func (c *conn) notify(method string, params any) {
	c.write(notification{JSONRPC: "2.0", Method: method, Params: params})
}

// Serve reads newline-delimited JSON-RPC messages from in and writes replies
// to out until in reaches EOF or ctx is cancelled. Long tool calls run
// concurrently so ping and cancellation keep working during a benchmark.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &conn{srv: s, out: out, inflight: map[string]context.CancelFunc{}, cancelled: map[string]bool{}}
	defer c.wg.Wait()

	lines := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		br := bufio.NewReaderSize(in, 64<<10)
		for {
			line, err := readLine(br)
			if len(bytes.TrimSpace(line)) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				readErr <- err
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			// stdin closed: let in-flight calls finish and reply (deferred
			// wg.Wait), so `printf ... | brench mcp` works in scripts.
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case line := <-lines:
			c.handle(ctx, line)
		}
	}
}

var errLineTooLong = errors.New("message exceeds 8 MiB")

// tooLongLine marks a line that was dropped for size. It is recognised by
// identity, not content, so no client bytes can imitate it.
var tooLongLine = make([]byte, 1)

func isTooLong(line []byte) bool { return len(line) == 1 && &line[0] == &tooLongLine[0] }

func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > maxMessageBytes {
			// Skip the rest of this line.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			return tooLongLine, err
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, err
	}
}

func (c *conn) handle(ctx context.Context, line []byte) {
	if isTooLong(line) {
		c.fail(nil, &rpcError{Code: codeInvalidRequest, Message: errLineTooLong.Error()})
		return
	}
	line = bytes.TrimSpace(line)
	if len(line) > 0 && line[0] == '[' {
		// JSON-RPC batching was removed from MCP in 2025-06-18.
		c.fail(nil, &rpcError{Code: codeInvalidRequest, Message: "batch requests are not supported (MCP 2025-06-18)"})
		return
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		c.fail(nil, &rpcError{Code: codeParseError, Message: "parse error: " + jsonProblem(err)})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		if req.Method == "" && !req.isNotification() {
			// A response from the client (we never send requests): ignore.
			var probe map[string]json.RawMessage
			_ = json.Unmarshal(line, &probe)
			if _, ok := probe["result"]; ok {
				return
			}
			if _, ok := probe["error"]; ok {
				return
			}
		}
		c.fail(req.ID, &rpcError{Code: codeInvalidRequest, Message: `invalid request: need "jsonrpc":"2.0" and a method`})
		return
	}

	if req.isNotification() {
		c.handleNotification(req)
		return
	}

	switch req.Method {
	case "tools/call":
		// Run concurrently so a long benchmark does not block ping/cancel.
		callCtx, cancel := context.WithCancel(ctx)
		key := string(req.ID)
		c.mu.Lock()
		c.inflight[key] = cancel
		c.mu.Unlock()
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			defer func() {
				c.mu.Lock()
				delete(c.inflight, key)
				delete(c.cancelled, key)
				c.mu.Unlock()
				cancel()
			}()
			defer func() {
				if p := recover(); p != nil {
					c.srv.log.Error("mcp: tool panic", "panic", p)
					c.fail(req.ID, &rpcError{Code: codeInternalError, Message: fmt.Sprint("internal error: ", p)})
				}
			}()
			res, rerr := c.srv.callTool(callCtx, c, req.Params)
			c.mu.Lock()
			dropped := c.cancelled[key]
			c.mu.Unlock()
			if dropped {
				// MCP 2025-06-18 cancellation: no response for a cancelled
				// request; run_benchmark has saved what ran to history
				c.srv.log.Info("mcp: cancelled request finished, not answered", "id", key)
				return
			}
			if rerr != nil {
				c.fail(req.ID, rerr)
				return
			}
			c.reply(req.ID, res)
		}()
	default:
		res, rerr := c.srv.dispatch(req)
		if rerr != nil {
			c.fail(req.ID, rerr)
			return
		}
		c.reply(req.ID, res)
	}
}

func (c *conn) handleNotification(req request) {
	switch req.Method {
	case "notifications/initialized":
		c.srv.log.Debug("mcp: client initialized")
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
			Reason    string          `json:"reason"`
		}
		if json.Unmarshal(req.Params, &p) == nil {
			c.mu.Lock()
			cancel := c.inflight[string(p.RequestID)]
			if cancel != nil {
				c.cancelled[string(p.RequestID)] = true
			}
			c.mu.Unlock()
			if cancel != nil {
				c.srv.log.Info("mcp: request cancelled", "id", string(p.RequestID), "reason", p.Reason)
				cancel()
			}
		}
	default:
		// Unknown notifications are ignored, as JSON-RPC requires.
	}
}

func (s *Server) dispatch(req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
			ClientInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		}
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &p); err != nil {
				return nil, errInvalidParams("initialize: params %s", jsonProblem(err))
			}
		}
		version := ProtocolVersion
		if supportedVersions[p.ProtocolVersion] {
			version = p.ProtocolVersion
		}
		s.log.Info("mcp: initialize", "client", p.ClientInfo.Name, "clientVersion", p.ClientInfo.Version, "protocol", version)
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "brench",
				"title":   "brench: honest HTTP benchmarks",
				"version": s.opts.Version,
			},
			"instructions": serverInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.toolList()}, nil
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + req.Method}
}

const serverInstructions = `brench measures HTTP latency and throughput honestly: percentiles come from an HDR histogram over every request, constant-rate runs count queueing delay (coordinated omission), warmup is excluded.
Use run_benchmark to measure one URL, then explain_result to get a plain-English reading. Prefer a fixed requestsPerSecond (open load) over workers-only (closed load) when the question is "what latency would users see". Only benchmark systems the user owns or may test. Private/loopback targets need allowPrivate:true and a server started with --allow-private.`

// silentLogger discards everything; used when Options.Log is nil.
func silentLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// jsonProblem words a decode error for a client without Go type names:
// "must be a JSON object", `"id" must be a string, not a number`.
func jsonProblem(err error) string {
	var te *json.UnmarshalTypeError
	var se *json.SyntaxError
	switch {
	case errors.As(err, &te):
		want := jsonKind(te.Type)
		if te.Field == "" {
			return fmt.Sprintf("must be %s, not %s", want, article(te.Value))
		}
		return fmt.Sprintf("%q must be %s, not %s", te.Field, want, article(te.Value))
	case errors.As(err, &se):
		return "not valid JSON"
	}
	return strings.TrimPrefix(err.Error(), "json: ")
}

// jsonKind names the JSON value a Go type decodes from.
func jsonKind(t reflect.Type) string {
	if t == nil {
		return "another type"
	}
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "an array"
	case reflect.Map, reflect.Struct:
		return "a JSON object"
	case reflect.Pointer:
		return jsonKind(t.Elem())
	}
	return "another type"
}

// article puts "a"/"an" before a JSON kind as encoding/json names it
// ("string", "number", "array", "object", "bool").
func article(v string) string {
	switch v {
	case "":
		return "this value"
	case "array", "object":
		return "an " + v
	case "bool":
		return "true or false"
	}
	if strings.HasPrefix(v, "number") { // "number 1.5"
		return "a number"
	}
	return "a " + v
}
