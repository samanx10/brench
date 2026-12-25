package loadtest

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A server that writes past its Content-Length leaves bytes on the idle
// connection. net/http drops that connection; h1 reused it and failed the
// next GET with "malformed HTTP version".
func TestH1DropsIdleConnWithUnsolicitedBytes(t *testing.T) {
	url := rawServer(t, func(c net.Conn, br *bufio.Reader) {
		for {
			if _, err := http.ReadRequest(br); err != nil {
				return
			}
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nokJUNK")
		}
	})
	c, tr := h1Client()
	defer tr.pool.abort()
	for i := range 3 {
		req, _ := http.NewRequest("GET", url, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("GET %d: %v", i, err)
		}
		io.ReadAll(resp.Body)
		resp.Body.Close()
		time.Sleep(20 * time.Millisecond)
	}
}
