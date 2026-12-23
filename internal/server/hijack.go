package server

import (
	"bufio"
	"errors"
	"net"
	"net/http"
)

// Hijack lets the WebSocket upgrade pass through the logging middleware.
// Without it every /ws/tests/{id} upgrade failed with 500 and the UI never
// received live snapshots.
func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := rw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("server: underlying ResponseWriter does not support hijacking")
	}
	return h.Hijack()
}

// Unwrap exposes the original writer to http.NewResponseController.
func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }
