package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// brench init writes the tls, http and connection sections as comments;
// uncommented they load with the strict config reader.
func TestInitCommentsClientOptions(t *testing.T) {
	noLookup(t, nil)
	dir := t.TempDir()
	for _, mode := range [][]string{{"https://api.example.com/health"}, {"ws://127.0.0.1:18090/ws/echo", "--message", "hi"}} {
		a, _, errb, _ := testApp(t)
		path := filepath.Join(dir, "init.yaml")
		_ = os.Remove(path)
		if code := a.Main(append([]string{"init", "-o", path}, mode...)); code != ExitOK {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
		b, _ := os.ReadFile(path)
		text := string(b)
		for _, want := range []string{"# tls:", "#   caFile: ca.pem", "# connection:", "--seed N"} {
			if !strings.Contains(text, want) {
				t.Errorf("%v: init lacks %q", mode, want)
			}
		}
		if strings.HasPrefix(mode[0], "ws://") && strings.Contains(text, "# http:") {
			t.Error("ws config offers http.version, which ws does not use")
		}
		// Uncomment the blocks (keep the caFile out: there is no file).
		var lines []string
		in := false
		for _, l := range strings.Split(text, "\n") {
			switch {
			case l == "# tls:" || l == "# http:" || l == "# connection:":
				in = true
				l = strings.TrimPrefix(l, "# ")
			case in && strings.HasPrefix(l, "#   "):
				l = "  " + strings.TrimPrefix(strings.TrimPrefix(l, "#   "), "# ")
				if strings.Contains(l, "caFile") || strings.Contains(l, "insecure") {
					continue
				}
			default:
				in = false
			}
			lines = append(lines, l)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfigFile(path)
		if err != nil {
			t.Fatalf("%v: uncommented config: %v\n%s", mode, err, strings.Join(lines, "\n"))
		}
		if cfg.TLS == nil || cfg.TLS.MinVersion != "1.3" || cfg.Connection == nil || cfg.Connection.ConnectTimeoutMs != 2000 || len(cfg.Connection.Resolve) != 1 {
			t.Errorf("%v: tls %+v connection %+v", mode, cfg.TLS, cfg.Connection)
		}
	}
}
