package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestSplitDistFlags(t *testing.T) {
	d, rest, err := splitDistFlags([]string{"http://x", "--agents", "a:1,b:2", "-c", "4", "--agent-token=t", "--agent-cmd", "/opt/brench agent --stdio"})
	if err != nil {
		t.Fatal(err)
	}
	if d.agents != "a:1,b:2" || d.token != "t" || d.cmd != "/opt/brench agent --stdio" {
		t.Fatalf("%+v", d)
	}
	if !reflect.DeepEqual(rest, []string{"http://x", "-c", "4"}) {
		t.Fatalf("rest %q", rest)
	}
	d, rest, err = splitDistFlags([]string{"--agent-insecure", "http://x", "--agent-fingerprint", "sha256:ab", "--agent-insecure=false"})
	if err != nil || d.insecure || d.fingerprint != "sha256:ab" || !reflect.DeepEqual(rest, []string{"http://x"}) {
		t.Fatalf("%+v %q %v", d, rest, err)
	}
	if _, _, err := splitDistFlags([]string{"--agent-insecure=maybe"}); err == nil {
		t.Fatal("bad bool should fail")
	}
	if _, _, err := splitDistFlags([]string{"--agents"}); err == nil {
		t.Fatal("missing value should fail")
	}
}

func TestAgentCommandUsage(t *testing.T) {
	cases := map[string][]string{
		"neither":       {"agent"},
		"both":          {"agent", "--stdio", "--listen", "127.0.0.1:18318"},
		"no token":      {"agent", "--listen", "127.0.0.1:18318"},
		"public listen": {"agent", "--listen", "0.0.0.0:18318", "--token", "x"},
		"bad flag":      {"agent", "--nope"},
		"half tls":      {"agent", "--listen", "127.0.0.1:18318", "--token", "x", "--tls-cert", "a.crt"},
		"tls+insecure":  {"agent", "--listen", "127.0.0.1:18318", "--token", "x", "--tls-cert", "a.crt", "--tls-key", "a.key", "--insecure"},
		"bad pin":       {"run", "http://127.0.0.1:1/", "--agents", "127.0.0.1:18318", "--agent-fingerprint", "nope"},
		"pin+insecure":  {"run", "http://127.0.0.1:1/", "--agents", "127.0.0.1:18318#sha256:" + strings.Repeat("a", 64), "--agent-insecure"},
	}
	for name, args := range cases {
		app, _, _, _ := testApp(t)
		if code := app.Main(args); code != ExitUsage {
			t.Errorf("%s: exit %d, want %d", name, code, ExitUsage)
		}
	}
}

func TestAgentHelp(t *testing.T) {
	app, out, _, _ := testApp(t)
	if code := app.Main([]string{"help", "agent"}); code != ExitOK || !bytes.Contains(out.Bytes(), []byte("--listen-public")) {
		t.Fatalf("exit %d: %s", code, out)
	}
	app, out, _, _ = testApp(t)
	if code := app.Main([]string{"help", "run"}); code != ExitOK || !bytes.Contains(out.Bytes(), []byte("--agents LIST")) {
		t.Fatalf("exit %d: %s", code, out)
	}
}
