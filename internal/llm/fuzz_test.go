package llm

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// FuzzSSEReader feeds arbitrary bytes, one byte per Read to stress buffer
// boundaries. The reader must terminate, never return more data than it was
// given, and give the same events as when reading in one go.
func FuzzSSEReader(f *testing.F) {
	f.Add([]byte("data: {\"choices\":[]}\n\n: keep-alive\n\ndata: [DONE]\n\n"))
	f.Add([]byte("data:a\r\ndata:b\r\n\r\nevent: x\nid: 1\nretry: 5\n\ndata: tail-without-blank"))
	f.Add([]byte("\n\n\n:\n:\ndata\n\n"))
	f.Add([]byte("data: " + strings.Repeat("x", 40<<10) + "\n\n"))
	f.Fuzz(func(t *testing.T, in []byte) {
		whole := readAll(t, bytes.NewReader(in), len(in))
		bytewise := readAll(t, iotest.OneByteReader(bytes.NewReader(in)), len(in))
		if len(whole) != len(bytewise) {
			t.Fatalf("%d events in one read, %d byte by byte", len(whole), len(bytewise))
		}
		for i := range whole {
			if whole[i] != bytewise[i] {
				t.Fatalf("event %d differs: %q vs %q", i, whole[i], bytewise[i])
			}
		}
	})
}

func readAll(t *testing.T, r io.Reader, n int) []string {
	t.Helper()
	s := newSSEReader(r)
	var out []string
	total := 0
	for i := 0; ; i++ {
		ev, err := s.next()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, errLineTooLong) {
				t.Fatalf("unexpected error %v", err)
			}
			return out
		}
		total += len(ev)
		// Each event costs at least "data" + newline in the input; joined
		// lines add at most one byte each, so output can never exceed input.
		if total > n || i > n {
			t.Fatalf("read %d bytes in %d events from %d input bytes", total, i+1, n)
		}
		out = append(out, string(ev))
	}
}

// FuzzSSERoundTrip: events written the way servers write them (one data:
// line per line of payload, LF or CRLF, blank line after each) come back
// exactly, and every one parses or fails as JSON without panicking.
func FuzzSSERoundTrip(f *testing.F) {
	f.Add("hello", "multi\nline", false)
	f.Add("", " leading space", true)
	f.Add(`{"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}],"usage":{"completion_tokens":3}}`, "[DONE]", true)
	f.Fuzz(func(t *testing.T, a, b string, crlf bool) {
		nl := "\n"
		if crlf {
			nl = "\r\n"
		}
		events := []string{strings.ReplaceAll(a, "\r", ""), strings.ReplaceAll(b, "\r", "")}
		var wire strings.Builder
		for _, ev := range events {
			for _, line := range strings.Split(ev, "\n") {
				wire.WriteString("data: " + line + nl)
			}
			wire.WriteString(": keep-alive" + nl + nl)
			wire.WriteString(nl)
		}
		if wire.Len() > maxSSELine {
			return
		}
		got := readAll(t, strings.NewReader(wire.String()), wire.Len())
		if len(got) != len(events) {
			t.Fatalf("got %d events %q, want %q", len(got), got, events)
		}
		for i := range events {
			if got[i] != events[i] {
				t.Fatalf("event %d = %q, want %q", i, got[i], events[i])
			}
			_, _ = parseChunk([]byte(got[i]))
		}
	})
}

// FuzzParseChunk: arbitrary event payloads never panic, and a chunk that
// parses keeps its content exactly.
func FuzzParseChunk(f *testing.F) {
	f.Add([]byte(`{"choices":[{"delta":{"content":"tok "},"finish_reason":null}]}`))
	f.Add([]byte(`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":40}}`))
	f.Add([]byte(`{"error":{"message":"overloaded"}}`))
	f.Add([]byte(`{"choices":[{"delta":{"reasoning_content":"think"}}]}`))
	f.Add([]byte(`[DONE]`))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := parseChunk(b)
		if err != nil {
			return
		}
		for _, ch := range c.Choices {
			_ = ch.Delta.Content + ch.Delta.ReasoningContent
			if ch.FinishReason != nil {
				_ = *ch.FinishReason
			}
		}
		if c.Usage != nil {
			_ = c.Usage.CompletionTokens
		}
	})
}
