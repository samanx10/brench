package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"
)

// FuzzServeFraming drives the stdio loop with arbitrary bytes. tools/call
// lines are dropped first (they would start real benchmarks); everything else
// reaches the server as-is. Every byte the server writes must be a
// well-formed JSON-RPC 2.0 message, one per line, and it never answers more
// messages than it was sent.
func FuzzServeFraming(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"))
	f.Add([]byte(`{"jsonrpc":"2.0","id":"x","method":"ping"}` + "\r\n" + `[{"jsonrpc":"2.0","id":1,"method":"ping"}]` + "\n"))
	f.Add([]byte(`{"jsonrpc":"1.0","id":3,"method":"ping"}` + "\n" + `{"id":4,"result":{}}` + "\n" + `{not json` + "\n"))
	f.Add([]byte(`{"jsonrpc":"2.0","id":{"a":[1,2]},"method":"nope"}` + "\n" + `{"jsonrpc":"2.0","id":null,"method":"ping"}`))
	f.Add([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}}` + "\n" + `{"jsonrpc":"2.0","id":5,"method":"initialize","params":[]}`))
	f.Add([]byte("\n\n   \n\x00too-long\n"))
	f.Fuzz(func(t *testing.T, in []byte) {
		var kept [][]byte
		for _, line := range bytes.Split(in, []byte("\n")) {
			var r request
			if json.Unmarshal(bytes.TrimSpace(line), &r) == nil && r.Method == "tools/call" {
				continue
			}
			kept = append(kept, line)
		}
		input := bytes.Join(kept, []byte("\n"))
		sent := 0
		for _, line := range kept {
			if len(bytes.TrimSpace(line)) > 0 {
				sent++
			}
		}

		var out bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := New(Options{}).Serve(ctx, bytes.NewReader(input), &out); err != nil {
			t.Fatalf("Serve: %v", err)
		}
		replies := 0
		for _, line := range bytes.Split(bytes.TrimSuffix(out.Bytes(), []byte("\n")), []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var m map[string]json.RawMessage
			if err := json.Unmarshal(line, &m); err != nil {
				t.Fatalf("server wrote invalid JSON %q: %v", line, err)
			}
			if string(m["jsonrpc"]) != `"2.0"` {
				t.Fatalf("message without jsonrpc 2.0: %s", line)
			}
			_, isNote := m["method"]
			_, hasID := m["id"]
			_, hasRes := m["result"]
			_, hasErr := m["error"]
			switch {
			case isNote:
				if hasID || hasRes || hasErr {
					t.Fatalf("malformed notification: %s", line)
				}
			case !hasID || hasRes == hasErr:
				t.Fatalf("a response needs an id and exactly one of result/error: %s", line)
			default:
				replies++
				if hasErr {
					var e rpcError
					if json.Unmarshal(m["error"], &e) != nil || e.Code == 0 || e.Message == "" {
						t.Fatalf("error without code/message: %s", line)
					}
				}
			}
		}
		if replies > sent {
			t.Fatalf("%d replies to %d messages", replies, sent)
		}
	})
}

// TestTooLongMarkerCannotBeForged: an oversized line gets the size error, and
// a client line spelling out the old internal marker is just bad JSON.
func TestTooLongMarkerCannotBeForged(t *testing.T) {
	big := append(bytes.Repeat([]byte("x"), maxMessageBytes+10), '\n')
	in := append(big, []byte("\x00too-long\n")...)
	var out bytes.Buffer
	if err := New(Options{}).Serve(context.Background(), bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2 || !bytes.Contains(lines[0], []byte("exceeds 8 MiB")) || !bytes.Contains(lines[1], []byte("parse error")) {
		t.Fatalf("replies:\n%s", out.Bytes())
	}
}
