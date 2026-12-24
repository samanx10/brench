package dist

import (
	"bufio"
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tlsAgent starts a TLS TCP agent on addr and returns its address and cert
// fingerprint. It is stopped when the test ends.
func tlsAgent(t *testing.T, addr string, opts ListenOptions) (string, string) {
	t.Helper()
	if opts.Cert == nil && !opts.Insecure {
		cert, err := NewAgentCert()
		if err != nil {
			t.Fatal(err)
		}
		opts.Cert = &cert
	}
	opts.Addr = addr
	if opts.Token == "" {
		opts.Token = "s3cret"
	}
	opts.Limits = testLimits(true)
	ready := make(chan net.Addr, 1)
	opts.Ready = func(a net.Addr) { ready <- a }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ListenAndServe(ctx, opts) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case a := <-ready:
		fp := ""
		if opts.Cert != nil {
			fp = CertFingerprint(*opts.Cert)
		}
		return a.String(), fp
	case err := <-done:
		t.Fatalf("agent did not start: %v", err)
	}
	return "", ""
}

func TestTLSAgentWithGoodPinRuns(t *testing.T) {
	srv, _ := target(t)
	addr, fp := tlsAgent(t, "127.0.0.1:18303", ListenOptions{})
	// The pin in the agent spec, upper case with openssl-style colons.
	hexfp := strings.TrimPrefix(fp, FingerprintPrefix)
	var colons []string
	for i := 0; i < len(hexfp); i += 2 {
		colons = append(colons, strings.ToUpper(hexfp[i:i+2]))
	}
	specs, err := ParseAgents(addr + "#SHA256:" + strings.Join(colons, ":"))
	if err != nil {
		t.Fatal(err)
	}
	if specs[0].Fingerprint != fp {
		t.Fatalf("parsed pin %q, want %q", specs[0].Fingerprint, fp)
	}
	// A wrong global pin is overridden by the spec's own pin.
	ep, err := Connect(context.Background(), specs[0], "", nil, DialOptions{Pins: []string{FingerprintPrefix + strings.Repeat("0", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "tls1", cfg, []Endpoint{ep}, Options{Token: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Final.Metrics.TotalRequests == 0 || res.Partial {
		t.Fatalf("total %d partial %v", res.Final.Metrics.TotalRequests, res.Partial)
	}
}

func TestTLSAgentWrongPinFailsBeforeTheToken(t *testing.T) {
	addr, fp := tlsAgent(t, "127.0.0.1:18304", ListenOptions{})
	other, _ := NewAgentCert()
	wrong := CertFingerprint(other)
	_, err := DialTCP(context.Background(), addr, DialOptions{Pins: []string{wrong}})
	var pe *PinError
	if !errors.As(err, &pe) {
		t.Fatalf("want a PinError, got %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"mismatch", fp, wrong, "token was not sent"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
	// No pin at all: refused, and the error names the presented fingerprint.
	_, err = DialTCP(context.Background(), addr, DialOptions{})
	if !errors.As(err, &pe) || pe.Got != fp || !strings.Contains(err.Error(), "--agent-fingerprint "+fp) {
		t.Fatalf("unpinned: %v", err)
	}
	// The agent is unharmed and serves a correctly pinned controller next.
	ep, err := DialTCP(context.Background(), addr, DialOptions{Pins: []string{fp}})
	if err != nil {
		t.Fatal(err)
	}
	ep.RW.Close()
}

func TestTLSControllerAgainstPlaintextAgent(t *testing.T) {
	addr, _ := tlsAgent(t, "127.0.0.1:18305", ListenOptions{Insecure: true})
	_, err := DialTCP(context.Background(), addr, DialOptions{Pins: []string{FingerprintPrefix + strings.Repeat("a", 64)}, Timeout: 3 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "TLS handshake") || !strings.Contains(err.Error(), "--agent-insecure") {
		t.Fatalf("err %v", err)
	}
	// Explicit plaintext works and still needs the token.
	srv, _ := target(t)
	ep, err := DialTCP(context.Background(), addr, DialOptions{Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	if _, err := Run(context.Background(), "plain", cfg, []Endpoint{ep}, Options{Token: "s3cret"}); err != nil {
		t.Fatal(err)
	}
}

func TestPlaintextControllerAgainstTLSAgent(t *testing.T) {
	addr, _ := tlsAgent(t, "127.0.0.1:18316", ListenOptions{})
	start := time.Now()
	_, err := DialTCP(context.Background(), addr, DialOptions{Insecure: true, Timeout: time.Second})
	if err == nil || !strings.Contains(err.Error(), "probably uses TLS") || !strings.Contains(err.Error(), "--agent-fingerprint") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestListenNeedsCertOrInsecure(t *testing.T) {
	err := ListenAndServe(context.Background(), ListenOptions{Addr: "127.0.0.1:18306", AgentOptions: AgentOptions{Token: "x"}})
	if err == nil || !strings.Contains(err.Error(), "TLS certificate") {
		t.Fatalf("err %v", err)
	}
}

func TestAgentHandshakeTimeoutAndPreAuthLimit(t *testing.T) {
	addr, _ := tlsAgent(t, "127.0.0.1:18307", ListenOptions{Insecure: true, AgentOptions: AgentOptions{HandshakeTimeout: 300 * time.Millisecond}})
	// A peer that says nothing is dropped after the handshake timeout.
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(nc)
	if _, err := r.ReadString('\n'); err != nil { // hello
		t.Fatal(err)
	}
	start := time.Now()
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := r.ReadString('\n'); err == nil {
		t.Fatal("silent peer was not disconnected")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("disconnected after %v, want about 300 ms", d)
	}
	nc.Close()

	// An oversized line before authentication is refused.
	nc, err = net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	r = bufio.NewReader(nc)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = nc.Write([]byte(`{"v":2,"type":"auth","token":"` + strings.Repeat("x", 200<<10) + "\"}\n"))
	}()
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, _ := r.ReadString('\n')
	if strings.Contains(line, `"ready"`) {
		t.Fatalf("oversized auth accepted: %q", line)
	}
}

func TestProtocolVersionMismatch(t *testing.T) {
	// A v1 agent: the controller refuses it with a clear message.
	ctrl, agent := net.Pipe()
	go func() {
		_, _ = agent.Write([]byte(`{"v":1,"type":"hello","agent":"0.1.0"}` + "\n"))
		_, _ = bufio.NewReader(agent).ReadString('\n')
		agent.Close()
	}()
	srv, _ := target(t)
	cfg := baseConfig(srv.URL)
	cfg.DurationSeconds = 1
	res, err := Run(context.Background(), "v1", cfg, []Endpoint{{Name: "old", RW: ctrl}}, Options{})
	if err == nil {
		t.Fatal("a v1 agent must be refused")
	}
	got := res.Agents[0].Error
	for _, want := range []string{"protocol mismatch", "v1", "brench 0.1.0", "v2", "same brench version"} {
		if !strings.Contains(got, want) {
			t.Errorf("agent error %q does not mention %q", got, want)
		}
	}

	// A v1 controller: the agent answers with an error naming both versions.
	c2, a2 := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), a2, AgentOptions{Token: "t", Limits: testLimits(true)}) }()
	r := bufio.NewReader(c2)
	if _, err := r.ReadString('\n'); err != nil { // hello
		t.Fatal(err)
	}
	go func() { _, _ = c2.Write([]byte(`{"v":1,"type":"auth","token":"t"}` + "\n")) }()
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, `"error"`) || !strings.Contains(line, "protocol mismatch") || !strings.Contains(line, "v1") {
		t.Fatalf("agent reply %q (%v)", line, err)
	}
	var ve *VersionError
	if err := <-done; !errors.As(err, &ve) || ve.Got != 1 || ve.Want != ProtocolVersion {
		t.Fatalf("agent returned %v", err)
	}
	c2.Close()
}

func TestFingerprintsAndPinnedSpecs(t *testing.T) {
	good := strings.Repeat("ab", 32)
	for _, in := range []string{"sha256:" + good, "SHA256:" + strings.ToUpper(good), good} {
		if fp, err := NormalizeFingerprint(in); err != nil || fp != "sha256:"+good {
			t.Errorf("%q -> %q, %v", in, fp, err)
		}
	}
	for _, bad := range []string{"", "sha256:abc", "sha256:" + strings.Repeat("zz", 32), "md5:" + good} {
		if _, err := NormalizeFingerprint(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
	if _, err := ParseAgents("ssh://box#sha256:" + good); err == nil {
		t.Fatal("a pin on an ssh agent must fail")
	}
	if _, err := ParseAgents("box:1#sha256:nope"); err == nil {
		t.Fatal("a bad pin must fail")
	}
}

func TestLoadOrCreateCertKeepsTheFingerprint(t *testing.T) {
	dir := t.TempDir()
	cf, kf := filepath.Join(dir, "a", "agent.crt"), filepath.Join(dir, "a", "agent.key")
	c1, created, err := LoadOrCreateCert(cf, kf)
	if err != nil || !created {
		t.Fatalf("create: %v %v", created, err)
	}
	c2, created, err := LoadOrCreateCert(cf, kf)
	if err != nil || created {
		t.Fatalf("load: %v %v", created, err)
	}
	if CertFingerprint(c1) != CertFingerprint(c2) || !strings.HasPrefix(CertFingerprint(c1), FingerprintPrefix) {
		t.Fatalf("fingerprints %s %s", CertFingerprint(c1), CertFingerprint(c2))
	}
	if _, _, err := LoadOrCreateCert(cf, filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("only one of the two files must fail")
	}
}
