package dist

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TCP agents speak the protocol inside TLS 1.3. There is no CA: the agent
// presents a self-signed certificate and prints its SHA-256 fingerprint, and
// the controller pins that fingerprint. The token is sent only after the TLS
// handshake has verified the pin, so it never travels in clear text and never
// reaches a machine that merely took over the agent's address.

// FingerprintPrefix starts every fingerprint brench prints and accepts.
const FingerprintPrefix = "sha256:"

// Fingerprint is "sha256:" + the lowercase hex SHA-256 of a certificate's DER
// bytes (the same digest as `openssl x509 -noout -fingerprint -sha256`).
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return FingerprintPrefix + hex.EncodeToString(sum[:])
}

// NormalizeFingerprint accepts "sha256:HEX", "SHA256:HEX" or bare HEX, with or
// without colons (openssl style), and returns the canonical form.
func NormalizeFingerprint(s string) (string, error) {
	v := strings.TrimSpace(s)
	if i := strings.IndexByte(v, ':'); i == 6 && strings.EqualFold(v[:7], FingerprintPrefix) {
		v = v[7:]
	}
	v = strings.ToLower(strings.ReplaceAll(v, ":", ""))
	if len(v) != 64 {
		return "", fmt.Errorf("bad fingerprint %q: want sha256: followed by 64 hex digits (brench agent prints it at start)", s)
	}
	if _, err := hex.DecodeString(v); err != nil {
		return "", fmt.Errorf("bad fingerprint %q: not hex", s)
	}
	return FingerprintPrefix + v, nil
}

// NewAgentCert makes a fresh self-signed ECDSA P-256 certificate. It names no
// host (the controller pins the fingerprint, not a name), so nothing about
// the machine leaks in the handshake.
func NewAgentCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	der, err := selfSign(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func selfSign(key *ecdsa.PrivateKey) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "brench agent"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	return x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
}

// LoadOrCreateCert loads a PEM certificate and key, or, when neither file
// exists, creates a self-signed pair there (key mode 0600) so the agent keeps
// the same fingerprint across restarts. created reports a new pair.
func LoadOrCreateCert(certFile, keyFile string) (cert tls.Certificate, created bool, err error) {
	_, cerr := os.Stat(certFile)
	_, kerr := os.Stat(keyFile)
	switch {
	case cerr == nil && kerr == nil:
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return cert, false, fmt.Errorf("load agent certificate: %w", err)
		}
		return cert, false, nil
	case errors.Is(cerr, os.ErrNotExist) && errors.Is(kerr, os.ErrNotExist):
	default:
		return cert, false, fmt.Errorf("need both %s and %s, or neither (to create them)", certFile, keyFile)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return cert, false, err
	}
	der, err := selfSign(key)
	if err != nil {
		return cert, false, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return cert, false, err
	}
	for _, f := range []string{certFile, keyFile} {
		if d := filepath.Dir(f); d != "." {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return cert, false, err
			}
		}
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return cert, false, err
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return cert, false, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, true, nil
}

// CertFingerprint is the fingerprint of cert's leaf.
func CertFingerprint(cert tls.Certificate) string {
	if len(cert.Certificate) == 0 {
		return ""
	}
	return Fingerprint(cert.Certificate[0])
}

func serverTLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
}

// PinError is a TLS agent whose certificate matches no pinned fingerprint.
type PinError struct {
	Got  string   // fingerprint the agent presented
	Want []string // pinned fingerprints
}

func (e *PinError) Error() string {
	if len(e.Want) == 0 {
		return fmt.Sprintf("agent certificate is not pinned: it presented %s; if that is the fingerprint 'brench agent' printed at start, pass --agent-fingerprint %s (or host:port#%s)", e.Got, e.Got, e.Got)
	}
	return fmt.Sprintf("agent certificate fingerprint mismatch: it presented %s, expected %s; the token was not sent. Someone else may be listening on that address, or the agent was restarted with a new certificate (check what it printed)", e.Got, strings.Join(e.Want, " or "))
}

// clientTLS verifies the agent by fingerprint only (there is no CA and no
// host name to check): the handshake fails unless the leaf matches a pin.
func clientTLS(pins []string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // replaced by the pin check below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("agent sent no certificate")
			}
			got := Fingerprint(cs.PeerCertificates[0].Raw)
			for _, p := range pins {
				if p == got {
					return nil
				}
			}
			return &PinError{Got: got, Want: pins}
		},
	}
}
