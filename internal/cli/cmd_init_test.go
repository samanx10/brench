package cli

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// noLookup keeps init tests off the network: every name fails to resolve
// except the ones a test sets.
func noLookup(t *testing.T, hosts map[string]string) {
	t.Helper()
	old := initLookup
	initLookup = func(h string) ([]net.IP, error) {
		if ip, ok := hosts[h]; ok {
			return []net.IP{net.ParseIP(ip)}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { initLookup = old })
}

func loadInitFile(t *testing.T, path string) models.TestConfig {
	t.Helper()
	ro := runOptions{configPath: path, allowPrivate: true, set: map[string]bool{}}
	full, limits, _, err := ro.testConfig(func(string) string { return "" })
	if err != nil {
		t.Fatalf("generated config does not load: %v", err)
	}
	if err := loadtest.ValidateConfig(full, limits); err != nil {
		t.Fatalf("generated config does not validate: %v", err)
	}
	return full
}

func TestInitNonInteractiveModes(t *testing.T) {
	noLookup(t, nil)
	dir := t.TempDir()
	cases := []struct {
		name  string
		args  []string
		check func(t *testing.T, c models.TestConfig, text, out string)
	}{
		{"quick", []string{"https://api.example.com/health"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if c.Workers != 10 || c.DurationSeconds != 10 || effectiveExecutor(c) != models.ExecutorClosed {
				t.Errorf("quick defaults: %+v", c)
			}
			if !strings.Contains(out, "brench run -f") || strings.Contains(out, "--allow-private") {
				t.Errorf("command: %s", out)
			}
			if !strings.Contains(out, "permission") {
				t.Errorf("no polite note about permission: %s", out)
			}
		}},
		{"max", []string{"https://api.example.com/", "--mode", "throughput", "-c", "80"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if c.Workers != 80 || c.RampUpSeconds == 0 || c.WarmupSeconds == 0 {
				t.Errorf("max: %+v", c)
			}
		}},
		{"rate", []string{"--mode", "rate", "https://api.example.com/items", "--rate", "250", "-d", "1m"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if c.RequestsPerSecond != 250 || c.DurationSeconds != 60 || effectiveExecutor(c) != models.ExecutorConstantRate {
				t.Errorf("rate: %+v", c)
			}
			if c.Assertions == nil || c.Assertions.MaxP99Ms == 0 || c.Assertions.MinRPS != 237 {
				t.Errorf("rate assertions: %+v", c.Assertions)
			}
		}},
		{"compare", []string{"https://old.example.com/", "-m", "compare", "--url-b", "https://new.example.com/?v=2"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if !strings.Contains(out, "brench vs https://old.example.com/ 'https://new.example.com/?v=2' -f") {
				t.Errorf("vs command: %s", out)
			}
		}},
		{"grpc", []string{"127.0.0.1:18550", "--grpc-method", "brench.target.Target/Echo", "--data", `{"message":"hi"}`, "--plaintext"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if c.Protocol != models.ProtocolGRPC || c.GRPC == nil || c.GRPC.Method != "brench.target.Target/Echo" || !c.GRPC.Plaintext || c.GRPC.Data != `{"message":"hi"}` {
				t.Errorf("grpc: %+v %+v", c, c.GRPC)
			}
			if !strings.Contains(out, "--allow-private") {
				t.Errorf("loopback target needs --allow-private on the command: %s", out)
			}
		}},
		{"ws", []string{"ws://127.0.0.1:18090/ws/echo", "--message", "hello"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if c.Protocol != models.ProtocolWebSocket || c.WebSocket == nil || c.WebSocket.Message != "hello" {
				t.Errorf("ws: %+v", c)
			}
		}},
		{"production", []string{"https://api.prod.example.com/", "-y"}, func(t *testing.T, c models.TestConfig, text, out string) {
			if !strings.Contains(out, "looks like production") {
				t.Errorf("no production note: %s", out)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, out, errb, _ := testApp(t)
			path := filepath.Join(dir, tc.name+".yaml")
			if code := a.Main(append([]string{"init", "-o", path}, tc.args...)); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(b)
			if !strings.HasPrefix(text, "# Made by `brench init`") || strings.Count(text, "#") < 10 {
				t.Errorf("config is not commented:\n%s", text)
			}
			cfg, err := LoadConfigFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Name == "" || cfg.Assertions == nil {
				t.Errorf("name and assertions expected: %+v", cfg)
			}
			tc.check(t, loadInitFile(t, path), text, out.String())
		})
	}
}

func TestInitRefusesAndExplains(t *testing.T) {
	noLookup(t, nil)
	dir := t.TempDir()
	existing := filepath.Join(dir, "brench.yaml")
	os.WriteFile(existing, []byte("keep"), 0o644)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{}, "which URL"},
		{[]string{"example.com"}, "did you mean https://example.com"},
		{[]string{"ftp://example.com/"}, "http:// or https://"},
		{[]string{"https://a.example/", "--mode", "fast"}, "unknown --mode"},
		{[]string{"https://a.example/", "--mode", "compare"}, "--url-b"},
		{[]string{"api.example.com:443", "--mode", "grpc"}, "--grpc-method"},
		{[]string{"https://a.example/", "--mode", "ws"}, "ws:// or wss://"},
		{[]string{"--mode", "har"}, "--har FILE"},
		{[]string{"https://a.example/", "-o", existing}, "--force"},
		{[]string{"https://a.example/", "https://b.example/"}, "--mode compare"},
	}
	for _, tc := range cases {
		a, _, errb, _ := testApp(t)
		args := append([]string{"init"}, tc.args...)
		if !strings.Contains(strings.Join(tc.args, " "), "-o") {
			args = append(args, "-o", filepath.Join(dir, "new.yaml"))
		}
		if code := a.Main(args); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", tc.args, code, ExitUsage)
		}
		if !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: error %q should contain %q", tc.args, errb.String(), tc.want)
		}
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep" {
		t.Error("init overwrote a file without --force")
	}
	if _, err := os.Stat(filepath.Join(dir, "new.yaml")); err == nil {
		t.Error("a refused init wrote a file")
	}
}

func TestInitStdout(t *testing.T) {
	noLookup(t, nil)
	a, out, errb, _ := testApp(t)
	if code := a.Main([]string{"init", "https://api.example.com/", "-o", "-", "--mode", "rate"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "requestsPerSecond: 100") || strings.Contains(out.String(), "Run it:\n  brench") {
		t.Fatalf("stdout should hold only the config:\n%s", out.String())
	}
	if !strings.Contains(errb.String(), "brench run -f brench.yaml") {
		t.Fatalf("next steps go to stderr: %s", errb.String())
	}
}

func TestInitInteractive(t *testing.T) {
	noLookup(t, map[string]string{"staging.internal": "10.0.0.5"})
	old := initStdinTTY
	initStdinTTY = func(io.Reader) bool { return true }
	defer func() { initStdinTTY = old }()
	dir := t.TempDir()
	path := filepath.Join(dir, "asked.yaml")
	a, out, errb, _ := testApp(t)
	// mode 3 (fixed rate), a URL without a scheme first (re-asked), then a
	// good one, 40 req/s, 20s, the output path.
	a.stdin = strings.NewReader("3\nstaging.internal/api\nhttp://staging.internal/api\n40\n20s\n" + path + "\n")
	if code := a.Main([]string{"init"}); code != ExitOK {
		t.Fatalf("exit %d: %s\n%s", code, errb.String(), out.String())
	}
	s := out.String()
	for _, want := range []string{"What do you want to test?", "has no scheme", "private network", "Requests per second", "--allow-private"} {
		if !strings.Contains(s, want) {
			t.Errorf("transcript lacks %q:\n%s", want, s)
		}
	}
	c := loadInitFile(t, path)
	if c.RequestsPerSecond != 40 || c.DurationSeconds != 20 || c.URL != "http://staging.internal/api" {
		t.Fatalf("answers not used: %+v", c)
	}

	// --ask forces the questions without a terminal (Git Bash, mintty).
	initStdinTTY = old
	a3, out3, errb3, _ := testApp(t)
	a3.stdin = strings.NewReader("1\nhttps://api.example.com/\n\n" + filepath.Join(dir, "ask.yaml") + "\n")
	if code := a3.Main([]string{"init", "--ask"}); code != ExitOK || !strings.Contains(out3.String(), "What do you want to test?") {
		t.Fatalf("--ask: exit %d %s\n%s", code, errb3.String(), out3.String())
	}
	if c := loadInitFile(t, filepath.Join(dir, "ask.yaml")); c.DurationSeconds != 10 {
		t.Fatalf("--ask defaults: %+v", c)
	}
	a4, _, errb4, _ := testApp(t)
	if code := a4.Main([]string{"init"}); code != ExitUsage || !strings.Contains(errb4.String(), "--ask") {
		t.Fatalf("no terminal hint: %d %q", code, errb4.String())
	}
	initStdinTTY = func(io.Reader) bool { return true }

	// Closed input never hangs: it fails with a hint.
	a2, _, errb2, _ := testApp(t)
	a2.stdin = strings.NewReader("")
	if code := a2.Main([]string{"init", "-o", filepath.Join(dir, "x.yaml")}); code != ExitUsage || !strings.Contains(errb2.String(), "--yes") {
		t.Fatalf("closed stdin: exit %d %q", code, errb2.String())
	}
}

func TestInitHAR(t *testing.T) {
	noLookup(t, nil)
	path := filepath.Join(t.TempDir(), "har.yaml")
	a, out, errb, _ := testApp(t)
	har := filepath.Join("..", "..", "examples", "har", "local-session.har")
	if code := a.Main([]string{"init", har, "-o", path, "-d", "5s"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	c := loadInitFile(t, path)
	if c.Scenario == nil || len(c.Scenario.Steps) != 3 || c.Scenario.Mode != models.ScenarioSequence {
		t.Fatalf("scenario: %+v", c.Scenario)
	}
	if s := out.String() + errb.String(); !strings.Contains(s, "-d 5s --allow-private") {
		t.Fatalf("run command should carry -d and --allow-private for a loopback recording:\n%s", s)
	}
}

// TestInitThenRun is the whole beginner path: init writes a file, run uses it.
func TestInitThenRun(t *testing.T) {
	noLookup(t, nil)
	srv := target(t)
	path := filepath.Join(t.TempDir(), "brench.yaml")
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"init", srv.URL + "/", "-o", path, "-c", "2", "-d", "1s", "-y"}); code != ExitOK {
		t.Fatalf("init exit %d: %s", code, errb.String())
	}
	b, out, errb, _ := testApp(t)
	if code := b.Main([]string{"run", "-f", path, "--allow-private", "--no-live"}); code != ExitOK {
		t.Fatalf("run exit %d: %s\n%s", code, errb.String(), out.String())
	}
	if !strings.Contains(out.String(), "Latency") {
		t.Fatalf("no report:\n%s", out.String())
	}
}
