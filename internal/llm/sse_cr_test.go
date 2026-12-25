package llm

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// The SSE spec ends lines with CR, LF or CRLF; a CR-only stream came back
// as one event "a\r\rdata: b".
func TestSSELineEnds(t *testing.T) {
	for name, in := range map[string]string{
		"lf":    "data: a\n\ndata: b\n\n",
		"crlf":  "data: a\r\n\r\ndata: b\r\n\r\n",
		"cr":    "data: a\r\rdata: b\r\r",
		"mixed": "data: a\r\n\rdata: b\n\r\n",
	} {
		r := newSSEReader(strings.NewReader(in))
		var got []string
		for {
			d, err := r.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got = append(got, string(d))
		}
		if strings.Join(got, "|") != "a|b" {
			t.Errorf("%s: events %q", name, got)
		}
	}
	// A line is not held back for the byte after its CR.
	pr, pw := io.Pipe()
	r := newSSEReader(pr)
	go func() { _, _ = pw.Write([]byte("data: x\r\r")) }()
	if d, err := r.next(); err != nil || string(d) != "x" {
		t.Fatalf("got %q %v", d, err)
	}
	pw.Close()
}
