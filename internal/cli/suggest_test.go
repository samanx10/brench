package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every command answers an unknown flag with exit 2, the closest flag it
// knows (including flags another parser handles for it: vs, gate and
// --agents) and where to read more.
func TestUnknownFlagSuggestions(t *testing.T) {
	dir := t.TempDir()
	base := writeGateFile(t, dir, "base.json", 10, 5)
	cases := []struct {
		args []string
		want string
		help string
	}{
		{[]string{"http://127.0.0.1:1/", "--concurency", "5"}, "unknown flag --concurency (did you mean --concurrency?)", "brench help run"},
		{[]string{"run", "http://127.0.0.1:1/", "--durtion", "5s"}, "did you mean --duration?", "brench help run"},
		{[]string{"run", "http://127.0.0.1:1/", "--agnets", "a:1"}, "did you mean --agents?", "brench help run"},
		{[]string{"vs", "http://a/", "http://b/", "--roudns", "4"}, "did you mean --rounds?", "brench help vs"},
		{[]string{"vs", "http://a/", "http://b/", "--labl-a", "x"}, "did you mean --label-a?", "brench help vs"},
		{[]string{"gate", "--baseline", base, "--max-regresion", "10%", "http://127.0.0.1:1/"}, "did you mean --max-regression?", "brench help gate"},
		{[]string{"gate", "--baseline", base, "--curent", base}, "did you mean --current?", "brench help gate"}, //nolint:misspell // the typo is the test input
		{[]string{"gate", "--baseline-target", "http://a/", "--metircs", "p50", "http://b/"}, "did you mean --metrics?", "brench help gate"},
		{[]string{"report", base, "--shre-dir", dir}, "did you mean --share-dir?", "brench help report"},
		{[]string{"llm", "--base-url", "http://127.0.0.1:1/v1", "--modle", "m"}, "did you mean --model?", "brench help llm"}, //nolint:misspell // the typo is the test input
		{[]string{"doctor", "--jsn"}, "did you mean --json?", "brench help doctor"},
		{[]string{"agent", "--listn", "127.0.0.1:1"}, "did you mean --listen?", "brench help agent"},
		{[]string{"run", "http://127.0.0.1:1/", "--agent-fingerprnt", "sha256:x"}, "did you mean --agent-fingerprint?", "brench help run"},
		{[]string{"run", "http://127.0.0.1:1/", "--agent-insecur"}, "did you mean --agent-insecure?", "brench help run"},
		{[]string{"agent", "--listen", "127.0.0.1:1", "--tls-crt", "c.pem"}, "did you mean --tls-cert?", "brench help agent"},
		{[]string{"agent", "--listen", "127.0.0.1:1", "--tls-ky", "k.pem"}, "did you mean --tls-key?", "brench help agent"},
		{[]string{"agent", "--listen", "127.0.0.1:1", "--insecre"}, "did you mean --insecure?", "brench help agent"},
		{[]string{"http://127.0.0.1:1/", "--max-dial-per-sec", "10"}, "did you mean --max-dials-per-sec?", "brench help run"},
		{[]string{"serve", "--prot", "1"}, "did you mean --port?", "brench help serve"},
		{[]string{"mcp", "--alow-private"}, "did you mean --allow-private?", "brench help mcp"},
		{[]string{"ws", "ws://127.0.0.1:1/", "--mesage", "x"}, "did you mean --message?", "brench help ws"},
		{[]string{"grpc", "127.0.0.1:1", "--method", "a.B/C", "--protset", "x"}, "did you mean --protoset?", "brench help grpc"},
		{[]string{"grpc", "127.0.0.1:1", "--method", "a.B/C", "--plaintxt"}, "did you mean --plaintext?", "brench help grpc"},
		{[]string{"http://127.0.0.1:1/", "--bogus"}, "unknown flag --bogus\n", "brench help run"},
	}
	for _, c := range cases {
		a, _, errb := gateApp()
		code := a.Main(c.args)
		if code != ExitUsage || !strings.Contains(errb.String(), c.want) || !strings.Contains(errb.String(), c.help) {
			t.Errorf("%v: exit %d\n%s", c.args, code, errb)
		}
	}
}

func TestUnknownCommandSuggestion(t *testing.T) {
	for in, want := range map[string]string{"rnu": "brench run", "gaet": "brench gate", "reprot": "brench report", "doctr": "brench doctor"} {
		a, _, errb := gateApp()
		if code := a.Main([]string{in}); code != ExitUsage || !strings.Contains(errb.String(), "Did you mean '"+want+"'?") {
			t.Errorf("%s: exit %d %s", in, code, errb)
		}
	}
	a, _, errb := gateApp()
	if a.Main([]string{"example.com"}); !strings.Contains(errb.String(), "brench https://example.com") {
		t.Errorf("host without scheme: %s", errb)
	}
}

// Bad values and files say what is wrong and what to type.
func TestErrorMessagesSayWhatToDo(t *testing.T) {
	dir := t.TempDir()
	notJSON := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notJSON, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "nope.json")
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"http://127.0.0.1:1/", "-c", "abc"}, []string{`invalid value "abc" for -c: want a whole number`}},
		{[]string{"http://127.0.0.1:1/", "-d", "soon"}, []string{`invalid value "soon" for -d`, "10s"}},
		{[]string{"http://127.0.0.1:1/", "--duration"}, []string{"flag --duration needs a value: a duration"}},
		{[]string{"vs", "http://a/", "http://b/", "--rounds", "many"}, []string{`invalid value "many" for --rounds: want a whole number`}},
		{[]string{"vs", "http://a/", "http://b/", "--round"}, []string{"flag --round needs a value: a duration"}},
		{[]string{"report", missing}, []string{"input " + missing + " does not exist: check the path"}},
		{[]string{"report", dir}, []string{"is a directory"}},
		{[]string{"report", notJSON}, []string{"not a brench JSON report", "brench run --json"}},
		{[]string{"report"}, []string{"missing input file", "--json result.json"}},
		{[]string{"gate", "--baseline", missing, "--current", missing}, []string{"baseline " + missing + " does not exist"}},
		{[]string{"gate", "--baseline", notJSON, "--current", notJSON}, []string{"baseline " + notJSON, "brench gate --save-baseline"}},
		{[]string{"gate", "http://127.0.0.1:1/"}, []string{"need a baseline", "--baseline-target URL"}},
		{[]string{"llm", "--model", "m"}, []string{"no server given: pass --base-url"}},
		{[]string{"llm", "--base-url", "http://127.0.0.1:1/v1", "--allow-private"}, []string{"no model given: pass --model"}},
		{[]string{"llm", "--base-url", "http://127.0.0.1:1/v1", "--model", "m", "-c", "1,x"}, []string{`invalid -c value "x"`, "-c 1,4,16"}},
		{[]string{"llm", "--base-url", "http://127.0.0.1:1/v1", "--model", "m", "--api-key-env", "NOPE_KEY"}, []string{"NOPE_KEY", "export NOPE_KEY="}},
		{[]string{"llm", "--base-url", "http://127.0.0.1:1/v1", "--model", "m", "--prompt-file", missing}, []string{"--prompt-file " + missing + " does not exist"}},
	}
	for _, c := range cases {
		a, _, errb := gateApp()
		code := a.Main(c.args)
		if code != ExitUsage {
			t.Errorf("%v: exit %d, want 2\n%s", c.args, code, errb)
		}
		for _, w := range c.want {
			if !strings.Contains(errb.String(), w) {
				t.Errorf("%v: missing %q in\n%s", c.args, w, errb)
			}
		}
		if strings.Contains(errb.String(), "The system cannot") || strings.Contains(errb.String(), "strconv.") {
			t.Errorf("%v: raw OS/Go error text leaked:\n%s", c.args, errb)
		}
	}
}
