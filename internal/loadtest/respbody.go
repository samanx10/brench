package loadtest

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// What checks and extract read of a response body. The engine never asks
// for compression (DisableCompression: the bytes measured are the bytes the
// server sends), but a run that sets Accept-Encoding itself gets them
// compressed: a kept body is then decoded for checks and extract only, and
// a text/event-stream answer (MCP, LLM servers) gives its JSON from one of
// its events.

// decodeContent returns body decoded by its Content-Encoding (gzip,
// deflate), read up to limit bytes; anything else, or a body that does not
// decode, is returned as it came, so a check on it fails visibly.
func decodeContent(h http.Header, body []byte, limit int64) []byte {
	out, _ := decodeContentCut(h, body, limit)
	return out
}

// decodeContentCut is decodeContent that also says whether the decoded
// body was longer than limit (and so holds only its first limit bytes).
func decodeContentCut(h http.Header, body []byte, limit int64) ([]byte, bool) {
	enc := strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding")))
	if enc == "" || enc == "identity" || len(body) == 0 {
		return body, false
	}
	var r io.Reader
	switch enc {
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return body, false
		}
		r = zr
	case "deflate":
		// RFC 9110 deflate is zlib-wrapped; some servers send raw deflate.
		if zr, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
			r = zr
		} else {
			r = flate.NewReader(bytes.NewReader(body))
		}
	default:
		return body, false
	}
	var out bytes.Buffer
	n, err := out.ReadFrom(io.LimitReader(r, limit+1))
	if err != nil && out.Len() == 0 {
		return body, false
	}
	if n > limit {
		out.Truncate(int(limit))
		return out.Bytes(), true
	}
	return out.Bytes(), false
}

var utf8BOM = []byte("\xef\xbb\xbf")

// decodeJSON decodes a response body, keeping numbers as written so that an
// extracted id of 12345678901234 renders unchanged in the next request. A
// leading UTF-8 byte order mark is skipped. A body that is not JSON but an
// event stream (text/event-stream) gives the JSON of one event: the last
// one that is a JSON-RPC response (it has an id and a result or an error),
// else the last whose data is JSON.
func decodeJSON(body []byte) (any, bool) {
	body = bytes.TrimPrefix(body, utf8BOM)
	if v, ok := decodeJSONValue(body); ok {
		return v, true
	}
	if !looksLikeSSE(body) {
		return nil, false
	}
	var last, rpc any
	haveLast, haveRPC := false, false
	for _, data := range sseData(body) {
		v, ok := decodeJSONValue(data)
		if !ok {
			continue
		}
		last, haveLast = v, true
		if m, isObj := v.(map[string]any); isObj {
			_, hasID := m["id"]
			_, hasResult := m["result"]
			_, hasErr := m["error"]
			if hasID && (hasResult || hasErr) {
				rpc, haveRPC = v, true
			}
		}
	}
	if haveRPC {
		return rpc, true
	}
	return last, haveLast
}

func decodeJSONValue(b []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// looksLikeSSE: the body starts with an event-stream field or comment.
func looksLikeSSE(b []byte) bool {
	b = bytes.TrimLeft(b, "\r\n")
	for _, p := range []string{"data:", "event:", "id:", "retry:", ":"} {
		if bytes.HasPrefix(b, []byte(p)) {
			return true
		}
	}
	return false
}

// sseData splits an event stream into the data of each event: the data
// lines of an event joined with "\n" (one space after "data:" dropped),
// comments and other fields ignored, CRLF, CR or LF line ends.
func sseData(b []byte) [][]byte {
	var out [][]byte
	var cur []byte
	has := false
	flush := func() {
		if has {
			out = append(out, cur)
		}
		cur, has = nil, false
	}
	for len(b) > 0 {
		i := bytes.IndexAny(b, "\r\n")
		var line []byte
		if i < 0 {
			line, b = b, nil
		} else {
			line = b[:i]
			if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
			b = b[i+1:]
		}
		if len(line) == 0 {
			flush()
			continue
		}
		v, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue
		}
		v = bytes.TrimPrefix(v, []byte(" "))
		if has {
			cur = append(append(cur, '\n'), v...)
		} else {
			cur, has = append([]byte(nil), v...), true
		}
	}
	flush()
	return out
}
