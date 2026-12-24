package cli

import (
	"bytes"
	"reflect"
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
	if _, _, err := splitDistFlags([]string{"--agents"}); err == nil {
		t.Fatal("missing value should fail")
	}
}

func TestAgentCommandUsage(t *testing.T) {
	cases := map[string][]string{
		"neither":       {"agent"},
		"both":          {"agent", "--stdio", "--listen", "127.0.0.1:18156"},
		"no token":      {"agent", "--listen", "127.0.0.1:18156"},
		"public listen": {"agent", "--listen", "0.0.0.0:18156", "--token", "x"},
		"bad flag":      {"agent", "--nope"},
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
