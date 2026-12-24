package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/dist"
	"github.com/samanx10/brench/internal/models"
)

// tlsTestAgent starts an in-process TLS agent with token "t" on addr and
// returns its address and certificate fingerprint.
func tlsTestAgent(t *testing.T, addr string) (string, string) {
	t.Helper()
	cert, err := dist.NewAgentCert()
	if err != nil {
		t.Fatal(err)
	}
	limits := models.DefaultLimits()
	limits.AllowPrivate = true
	ready := make(chan net.Addr, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- dist.ListenAndServe(ctx, dist.ListenOptions{Addr: addr, Cert: &cert,
			AgentOptions: dist.AgentOptions{Token: "t", Limits: limits,
				Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
			Ready: func(a net.Addr) { ready <- a }})
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case a := <-ready:
		return a.String(), dist.CertFingerprint(cert)
	case err := <-done:
		t.Fatalf("agent: %v", err)
	}
	return "", ""
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestDistRunWritesShareDirLikeASingleRun(t *testing.T) {
	srv := target(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:18308")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:18309")
	tmp := t.TempDir()
	distDir, singleDir := filepath.Join(tmp, "dist"), filepath.Join(tmp, "single")
	jsonPath, mdPath := filepath.Join(tmp, "out", "dist.json"), filepath.Join(tmp, "dist.md")

	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s",
		"--agents", a1 + "#" + fp1 + "," + a2, "--agent-fingerprint", fp2, "--agent-token", "t",
		"--share-dir", distDir, "--json", jsonPath, "--md", mdPath})
	if code != ExitOK {
		t.Fatalf("dist run exit %d\n%s\n%s", code, out, errb)
	}
	app, out, errb, _ = testApp(t)
	if code := app.Main([]string{"run", srv.URL, "--allow-private", "-c", "2", "-d", "1s", "--share-dir", singleDir}); code != ExitOK {
		t.Fatalf("single run exit %d\n%s\n%s", code, out, errb)
	}
	got, want := listFiles(t, distDir), listFiles(t, singleDir)
	if strings.Join(got, ",") != strings.Join(want, ",") || len(got) == 0 {
		t.Fatalf("share-dir files %v, single-process run writes %v", got, want)
	}
	// Agent addresses never reach a shared file.
	_, p1, _ := net.SplitHostPort(a1)
	_, p2, _ := net.SplitHostPort(a2)
	for _, f := range append(got, "../out/dist.json", "../dist.md") {
		b, err := os.ReadFile(filepath.Join(distDir, f))
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); strings.Contains(s, ":"+p1) || strings.Contains(s, ":"+p2) || strings.Contains(s, fp1) {
			t.Errorf("%s names an agent address or fingerprint", f)
		}
	}
	b, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var fr models.FinalResult
	if err := json.Unmarshal(b, &fr); err != nil {
		t.Fatal(err)
	}
	if fr.Environment == nil || len(fr.Environment.Agents) != 2 || fr.Metrics.TotalRequests == 0 || fr.Partial {
		t.Fatalf("json: env %+v total %d partial %v", fr.Environment, fr.Metrics.TotalRequests, fr.Partial)
	}
	md, _ := os.ReadFile(mdPath)
	if !strings.Contains(string(md), "Latency") && !strings.Contains(string(md), "latency") {
		t.Fatalf("markdown:\n%s", md)
	}
}

func TestDistRunWrongPinFailsClearly(t *testing.T) {
	srv := target(t)
	addr, fp := tlsTestAgent(t, "127.0.0.1:18310")
	other := "sha256:" + strings.Repeat("0", 64)
	app, out, errb, _ := testApp(t)
	code := app.Main([]string{"run", srv.URL, "--allow-private", "-c", "1", "-d", "1s", "--agents", addr + "#" + other, "--agent-token", "t"})
	if code != ExitRunFailed {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, ExitRunFailed, out, errb)
	}
	e := errb.String()
	for _, want := range []string{"fingerprint mismatch", fp, "token was not sent"} {
		if !strings.Contains(e, want) {
			t.Errorf("stderr missing %q\n%s", want, e)
		}
	}
	// Unpinned: refused with the fingerprint to pin.
	app, _, errb, _ = testApp(t)
	if code := app.Main([]string{"run", srv.URL, "--allow-private", "-c", "1", "-d", "1s", "--agents", addr, "--agent-token", "t"}); code != ExitRunFailed || !strings.Contains(errb.String(), "--agent-fingerprint "+fp) {
		t.Fatalf("unpinned: exit %d\n%s", code, errb)
	}
}

func TestDistRunLiveDashboard(t *testing.T) {
	srv := target(t)
	a1, fp1 := tlsTestAgent(t, "127.0.0.1:18311")
	a2, fp2 := tlsTestAgent(t, "127.0.0.1:18312")
	app, out, errb, _ := ttyApp(t, true, true, map[string]string{"COLUMNS": "100"})
	code := app.Main([]string{"run", srv.URL, "--allow-private", "--rate", "100", "-d", "2s",
		"--agents", a1 + "#" + fp1 + "," + a2 + "#" + fp2, "--agent-token", "t"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, out, errb)
	}
	e := errb.String()
	for _, want := range []string{"\x1b[?25l", "agents", "agent 1", "agent 2", "status", "clock", "2 agents", "corrected", "\x1b[?25h"} {
		if !strings.Contains(e, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if !strings.Contains(e, "measure") && !strings.Contains(e, "done") {
		t.Error("no agent ever showed measure or done")
	}
	if strings.Contains(e, "brench: measure") {
		t.Error("the plain progress line must not print under the dashboard")
	}
	assertContains(t, out.String(), "Latency")
}
