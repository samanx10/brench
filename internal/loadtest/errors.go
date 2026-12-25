package loadtest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"os"
	"strings"
)

func isSuccess(code int) bool { return code >= 200 && code < 400 }

// errPrivateAddress is returned by the dialer when a target resolves to a
// private address and private targets are not allowed.
var errPrivateAddress = errors.New("dial to a private address blocked (allow private targets to test it)")

// categorizeError maps a request error to a short, stable category. Messages
// never carry addresses or ports: errors are stored in reports, and local
// addresses are personal data.
func categorizeError(err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	var unknownCA x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidCert x509.CertificateInvalidError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "timeout"
	case isConnRefused(err):
		return "connection refused"
	case isConnReset(err):
		return "connection reset"
	case errors.As(err, &dnsErr):
		return "DNS failure"
	case errors.As(err, &certErr) || errors.As(err, &recordErr) || errors.As(err, &unknownCA) ||
		errors.As(err, &hostErr) || errors.As(err, &invalidCert):
		return "TLS failure"
	case errors.Is(err, errPrivateAddress):
		return "blocked: private address"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "network error: connection closed by server"
	}
	msg := withoutServerBytes(innermost(err).Error())
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return "network error: " + msg
}

// withoutServerBytes drops the quoted text an error repeats from the server
// (net/http's `malformed HTTP status code "2x17"`): it can be anything the
// server sent, and a value that changes per response made one error kind per
// request in the report.
func withoutServerBytes(msg string) string {
	i := strings.IndexByte(msg, '"')
	j := strings.LastIndexByte(msg, '"')
	if i < 0 || j <= i {
		return msg
	}
	return msg[:i] + `"…"` + msg[j+1:]
}

// innermost unwraps to the root cause. *url.Error and *net.OpError wrap the
// syscall error with the method, URL and local/remote addresses; the root
// cause has none of those.
func innermost(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}
