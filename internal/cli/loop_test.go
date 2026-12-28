package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/store"
)

// loopApp is a test App whose default history is a temp file.
func loopApp(t *testing.T, env map[string]string) (*App, *bytes.Buffer, *bytes.Buffer, string) {
	t.Helper()
	a, out, errb, _ := testApp(t)
	hist := filepath.Join(t.TempDir(), "runs.json")
	// DISPLAY is set so --open reaches the (stubbed) opener on a headless
	// Linux runner too; a test that wants no display passes DISPLAY "".
	e := map[string]string{"STORE_PATH": hist, "DISPLAY": ":0"}
	for k, v := range env {
		e[k] = v
	}
	a.getenv = func(k string) string { return e[k] }
	return a, out, errb, hist
}

func TestRedactArgs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want []string
		redacted []string
		stdin    bool
	}{
		{"plain run kept", []string{"run", "http://127.0.0.1:8080/", "-c", "5", "--rate=200", "-H", "Accept: x"},
			[]string{"run", "http://127.0.0.1:8080/", "-c", "5", "--rate=200", "-H", "Accept: x"}, nil, false},
		{"secrets", []string{"run", "https://u:pw@api.example.com/?token=abc", "--bearer", "tok", "-H", "Authorization: Bearer x", "-u=me:pw", "-b", `{"a":1}`},
			[]string{"run", "https://redacted@api.example.com/?token=redacted", "--bearer", redactedValue, "-H", "Authorization: " + redactedValue, "-u=" + redactedValue, "-b", redactedValue},
			[]string{"URL", "--bearer", "-H Authorization", "-u", "-b"}, false},
		{"body file kept, -k is no value", []string{"https://x.example/", "-k", "-b", "@body.json", "--name", "n"},
			[]string{"https://x.example/", "-k", "-b", "@body.json", "--name", "n"}, nil, false},
		{"stdin config", []string{"run", "-f", "-"}, []string{"run", "-f", "-"}, nil, true},
		{"ws message", []string{"ws", "ws://127.0.0.1:1/", "--message", "hi", "--binary", "-c", "2"},
			[]string{"ws", "ws://127.0.0.1:1/", "--message", redactedValue, "--binary", "-c", "2"}, []string{"--message"}, false},
		{"grpc data", []string{"grpc", "127.0.0.1:1", "--data={}"}, []string{"grpc", "127.0.0.1:1", "--data=" + redactedValue}, []string{"--data"}, false},
		{"run data is a file", []string{"run", "http://h/", "--data", "rows.csv"}, []string{"run", "http://h/", "--data", "rows.csv"}, nil, false},
		{"curl", []string{"curl", "-d", "5s", "--", "curl", "https://h/", "-H", "Cookie: a=b", "-d", "x=1", "-d", "@f.json", "-H", "Accept: y"},
			[]string{"curl", "-d", "5s", "--", "curl", "https://h/", "-H", "Cookie: " + redactedValue, "-d", redactedValue, "-d", "@f.json", "-H", "Accept: y"},
			[]string{"-H Cookie", "-d"}, false},
		{"curl attached short values", []string{"curl", "--", "curl", "https://h/", "-HAuthorization: Bearer x", "-uuser:pw", "-sSbsid=1", "-dpw=1", "-d@f.json", "-HAccept: y", "-XPOST", "-sSL"},
			[]string{"curl", "--", "curl", "https://h/", "-HAuthorization: " + redactedValue, "-u" + redactedValue, "-sSb" + redactedValue, "-d" + redactedValue, "-d@f.json", "-HAccept: y", "-XPOST", "-sSL"},
			[]string{"-H Authorization", "-u", "-b", "-d"}, false},
		{"curl bundled short then value", []string{"curl", "--", "curl", "https://h/", "-sSu", "user:pw"},
			[]string{"curl", "--", "curl", "https://h/", "-sSu", redactedValue}, []string{"-u"}, false},
		{"curl one string", []string{"curl", "curl https://h/ -H 'Authorization: x'"}, []string{"curl", redactedValue}, []string{"curl command"}, false},
		{"curl stdin", []string{"curl", "-"}, []string{"curl", "-"}, nil, true},
		{"request items", []string{"POST", ":8080/login", "Authorization:Bearer x", "X-Trace:abc", "name=ada", "password=pw", "api_key:=123", "token==t1", "page==2", "avatar=@me.png", `a\:token=v`},
			[]string{"POST", ":8080/login", "Authorization:" + redactedValue, "X-Trace:abc", "name=ada", "password=" + redactedValue, "api_key:=" + redactedValue, "token==" + redactedValue, "page==2", "avatar=@me.png", `a\:token=` + redactedValue},
			[]string{"request item Authorization", "request item password", "request item api_key", "request item token", "request item a:token"}, false},
		{"request item URL shorthand and nested secrets", []string{"POST", ":8080/login?token=t1&page=2", "name=ada", "private_key=PK", "access_key=AK", `creds:={"user":"ann","password":"pw"}`, `tags:=["a","b"]`, "note=ann@example.com"},
			[]string{"POST", ":8080/login?token=redacted&page=2", "name=ada", "private_key=" + redactedValue, "access_key=" + redactedValue, "creds:=" + redactedValue, `tags:=["a","b"]`, "note=ann@example.com"},
			[]string{"URL", "request item private_key", "request item access_key", "request item creds"}, false},
		{"bare URL shorthand", []string{":8080/?api_key=k"}, []string{":8080/?api_key=redacted"}, []string{"URL"}, false},
		{"loop flags", []string{"run", "http://h/", "--watch", "--exec", "go run .", "--no-save"},
			[]string{"run", "http://h/", "--watch", "--exec", "go run .", "--no-save"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, red, stdin := redactArgs(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("args = %q\nwant  %q", got, tc.want)
			}
			if !reflect.DeepEqual(red, tc.redacted) {
				t.Errorf("redacted = %q, want %q", red, tc.redacted)
			}
			if stdin != tc.stdin {
				t.Errorf("stdin = %v", stdin)
			}
		})
	}
}

func TestAgainArgs(t *testing.T) {
	saved := func(args ...string) runMeta {
		red, names, _ := redactArgs(args)
		return runMeta{Args: red, Redacted: names}
	}
	for _, tc := range []struct {
		name      string
		meta      runMeta
		overrides []string
		want      []string
		err       string
	}{
		{"overrides go last", saved("run", "http://h/", "--rate", "100", "-c", "4"), []string{"--rate", "200"},
			[]string{"run", "http://h/", "-c", "4", "--rate", "200"}, ""},
		// an again of an again does not pile up "-q -d 1s -q -d 1s"
		{"overridden flags replace the saved ones", saved("grpc", "127.0.0.1:1", "--method", "s/M", "--plaintext", "-d", "1s", "--allow-private", "-q", "--workers=3"), []string{"-q", "-d", "2s", "-c", "5"},
			[]string{"grpc", "127.0.0.1:1", "--method", "s/M", "--plaintext", "--allow-private", "-q", "-d", "2s", "-c", "5"}, ""},
		{"repeatable flags add up", saved("run", "http://h/", "--check", "status=200", "-o", "json"), []string{"--check", "max-ms=9", "-o", "md"},
			[]string{"run", "http://h/", "--check", "status=200", "--check", "max-ms=9", "-o", "md"}, ""},
		{"curl words are not brench flags", saved("curl", "-d", "2s", "curl", "http://h/", "-X", "PUT"), []string{"-d", "5s", "-X", "GET"},
			[]string{"curl", "-d", "5s", "-X", "GET", "curl", "http://h/", "-X", "PUT"}, ""},
		{"before --", saved("run", "-c", "2", "--", "http://h/"), []string{"-d", "3s"},
			[]string{"run", "-c", "2", "-d", "3s", "--", "http://h/"}, ""},
		{"secret missing", saved("run", "http://h/", "--bearer", "t"), nil, nil, `--bearer "$TOKEN"`},
		{"secret given again", saved("run", "http://h/", "--bearer", "t", "-c", "2"), []string{"--bearer", "new"},
			[]string{"run", "http://h/", "-c", "2", "--bearer", "new"}, ""},
		{"alias counts", saved("run", "http://h/", "-u", "a:b"), []string{"--basic-auth=c:d"},
			[]string{"run", "http://h/", "--basic-auth=c:d"}, ""},
		{"header given again", saved("run", "http://h/", "-H", "X-Api-Key: k", "-H", "Accept: a"), []string{"-H", "x-api-key: k2"},
			[]string{"run", "http://h/", "-H", "Accept: a", "-H", "x-api-key: k2"}, ""},
		{"header missing", saved("run", "http://h/", "-H", "Authorization: k"), []string{"-H", "Accept: b"}, nil, `-H "Authorization: ..."`},
		{"body via file", saved("run", "http://h/", "-b", "{}"), []string{"--body-file", "b.json"},
			[]string{"run", "http://h/", "--body-file", "b.json"}, ""},
		{"url secret", saved("run", "http://u:p@h/"), nil, nil, "run the full command again"},
		{"request item secret", saved("POST", ":8080/", "Authorization:Bearer x", "n=1"), []string{"-H", "Authorization: y"}, nil, "run the full command again"},
		{"request items kept", saved("POST", ":8080/", "n=1", "q==2"), []string{"-c", "2"},
			[]string{"POST", ":8080/", "n=1", "q==2", "-c", "2"}, ""},
		{"curl secret", saved("curl", "--", "curl", "http://h/", "-H", "Authorization: x"), []string{"--bearer", "y"}, nil, "run the full command again"},
		{"curl overrides before the command", saved("curl", "-c", "2", "curl", "http://h/"), []string{"--rate", "5"},
			[]string{"curl", "-c", "2", "--rate", "5", "curl", "http://h/"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := againArgs(tc.meta, tc.overrides)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestTakeLoopFlags(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name  string
		args  []string
		vs    bool
		rest  []string
		check func(loopOptions) bool
		err   string
	}{
		{"none", []string{"http://h/", "-c", "2"}, false, []string{"http://h/", "-c", "2"}, nil, ""},
		{"watch bare", []string{"--watch", "http://h/"}, false, []string{"http://h/"}, func(o loopOptions) bool { return o.watch && len(o.watchPaths) == 0 }, ""},
		{"watch paths", []string{"http://h/", "--watch", dir, "-c", "1"}, false, []string{"http://h/", "-c", "1"}, func(o loopOptions) bool { return len(o.watchPaths) == 1 && o.watchPaths[0] == dir }, ""},
		{"watch=list", []string{"--watch=a,b", "http://h/"}, false, []string{"http://h/"}, func(o loopOptions) bool { return len(o.watchPaths) == 2 }, ""},
		{"no-save", []string{"--no-save", "http://h/"}, false, []string{"http://h/"}, func(o loopOptions) bool { return o.noSave }, ""},
		{"exec", []string{"--exec", "go run .", "--wait-for=127.0.0.1:1", "--exec-timeout", "5s", "http://h/"}, false, []string{"http://h/"},
			func(o loopOptions) bool {
				return o.exec == "go run ." && o.waitFor == "127.0.0.1:1" && o.execTimeout == 5*time.Second
			}, ""},
		{"after -- untouched", []string{"-c", "1", "--", "--watch"}, false, []string{"-c", "1", "--", "--watch"}, func(o loopOptions) bool { return !o.watch }, ""},
		{"wait-for alone", []string{"--wait-for", "h:1"}, false, nil, nil, "--wait-for needs --exec"},
		{"exec-a in run", []string{"--exec-a", "x"}, false, nil, nil, "for brench vs"},
		{"exec-a without b", []string{"--exec-a", "x"}, true, nil, nil, "go together"},
		{"exec and exec-a", []string{"--exec", "x", "--exec-a", "y", "--exec-b", "z"}, true, nil, nil, "not both"},
		{"bad timeout", []string{"--exec", "x", "--exec-timeout", "soon"}, false, nil, nil, "--exec-timeout"},
		{"empty exec", []string{"--exec", " "}, false, nil, nil, "needs a command"},
		{"missing value", []string{"--exec"}, false, nil, nil, "needs a value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, rest, err := takeLoopFlags(tc.args, tc.vs, nil)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(rest, tc.rest) {
				t.Errorf("rest = %q, want %q", rest, tc.rest)
			}
			if tc.check != nil && !tc.check(o) {
				t.Errorf("options: %+v", o)
			}
		})
	}
}

// A run is added to the default history with its command line; --no-save
// and BRENCH_NO_SAVE leave it out; the saved copy has no raw samples.
func TestRunLogSavesEveryRun(t *testing.T) {
	srv := target(t)
	a, _, errb, hist := loopApp(t, nil)
	if code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "-q", "--bearer", "s3cret"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	entries, err := loadRunLog(hist)
	if err != nil || len(entries) != 1 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	e := entries[0]
	if len(e.Run.Samples) != 0 {
		t.Error("the run log kept raw samples")
	}
	if e.Meta.Args[0] != "run" || e.Meta.Dir == "" || !reflect.DeepEqual(e.Meta.Redacted, []string{"--bearer"}) {
		t.Errorf("meta = %+v", e.Meta)
	}
	raw, _ := os.ReadFile(hist)
	cmds, _ := os.ReadFile(metaPath(hist))
	if bytes.Contains(raw, []byte("s3cret")) || bytes.Contains(cmds, []byte("s3cret")) {
		t.Fatal("a secret reached the run log")
	}
	for _, tc := range []struct {
		env  map[string]string
		flag []string
	}{{nil, []string{"--no-save"}}, {map[string]string{"BRENCH_NO_SAVE": "1"}, nil}} {
		b, _, errb, hist := loopApp(t, tc.env)
		args := append([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "-q"}, tc.flag...)
		if code := b.Main(args); code != ExitOK {
			t.Fatalf("exit %d: %s", code, errb)
		}
		if _, err := os.Stat(hist); err == nil {
			t.Errorf("%v %v: the run was saved", tc.env, tc.flag)
		}
	}
}

// writeLog writes runs (newest last) with command lines into a history.
func writeLog(t *testing.T, path string, runs ...models.FinalResult) {
	t.Helper()
	st, err := store.NewFileStore(path, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if err := st.Save(r); err != nil {
			t.Fatal(err)
		}
		m := runMeta{Args: []string{"run", r.Test.Config.URL, "-d", "10s"}, Dir: t.TempDir()}
		if err := store.NewSidecar(metaPath(path)).Put(r.Test.ID, m, nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryListShowRmAndLast(t *testing.T) {
	a, out, errb, hist := loopApp(t, nil)
	writeLog(t, hist, trendRun("cli-1000000001", 0, 10, 10), trendRun("cli-1000000002", 1, 12, 10))
	if code := a.Main([]string{"history"}); code != ExitOK || !strings.Contains(out.String(), "Runs (2 of 2") || !strings.Contains(out.String(), "00000002") {
		t.Fatalf("list (%d): %s %s", code, out, errb)
	}
	out.Reset()
	if code := a.Main([]string{"history", "list", "-o", "json"}); code != ExitOK {
		t.Fatal(errb)
	}
	var list struct {
		Total int `json:"total"`
		Runs  []struct {
			ShortID string   `json:"shortId"`
			Command []string `json:"command"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || list.Total != 2 || list.Runs[0].ShortID != "00000002" || len(list.Runs[0].Command) == 0 {
		t.Fatalf("json list: %v %s", err, out)
	}
	out.Reset()
	if code := a.Main([]string{"last", "--no-color"}); code != ExitOK || !strings.Contains(out.String(), "run 00000002") || !strings.Contains(out.String(), "brench again 00000002") {
		t.Fatalf("last (%d): %s %s", code, out, errb)
	}
	out.Reset()
	if code := a.Main([]string{"history", "show", "00000001", "-o", "json"}); code != ExitOK || !strings.Contains(out.String(), `"cli-1000000001"`) {
		t.Fatalf("show: %s %s", out, errb)
	}
	out.Reset()
	if code := a.Main([]string{"history", "show", "~1", "-q"}); code != ExitOK || !strings.HasPrefix(out.String(), "brench: ") {
		t.Fatalf("show ~1 -q: %s %s", out, errb)
	}
	out.Reset()
	if code := a.Main([]string{"last", "-o", "html"}); code != ExitOK || !strings.Contains(out.String(), "<html") {
		t.Fatalf("last html: %d %s", code, errb)
	}
	errb.Reset()
	if code := a.Main([]string{"last", "--open"}); code != ExitOK || !strings.Contains(errb.String(), "could not open a browser") {
		t.Fatalf("last --open: %d %s", code, errb)
	}
	errb.Reset()
	if code := a.Main([]string{"history", "show", "nope"}); code != ExitUsage || !strings.Contains(errb.String(), `no such run "nope"`) {
		t.Fatalf("show nope: %d %s", code, errb)
	}
	out.Reset()
	if code := a.Main([]string{"history", "rm", "00000001"}); code != ExitOK || !strings.Contains(out.String(), "removed run 00000001") {
		t.Fatalf("rm: %d %s %s", code, out, errb)
	}
	entries, _ := loadRunLog(hist)
	if len(entries) != 1 {
		t.Fatalf("%d runs left", len(entries))
	}
}

func TestLastWithoutHistory(t *testing.T) {
	a, _, errb, _ := loopApp(t, nil)
	if code := a.Main([]string{"last"}); code != ExitUsage || !strings.Contains(errb.String(), "no runs saved yet") {
		t.Fatalf("%d %s", code, errb)
	}
}

func TestFindRun(t *testing.T) {
	var e []runLogEntry
	for _, id := range []string{"cli-1798000000123456", "cli-1798000000999999", "0f8a2c1e-aaaa-bbbb-cccc-000000000000"} {
		e = append(e, runLogEntry{Run: models.FinalResult{Test: models.Test{ID: id}}})
	}
	for ref, want := range map[string]int{"": 0, "last": 0, "~2": 2, "last~2": 2, "latest~1": 1, "last~0": 0, "00123456": 0, "0f8a": 2, "cli-1798000000999999": 1, "1798000000999": 1} {
		if got, err := findRun(e, ref); err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", ref, got, err, want)
		}
	}
	for _, ref := range []string{"~9", "~x", "last~9", "zzz", "1798"} {
		if _, err := findRun(e, ref); err == nil {
			t.Errorf("%q: no error", ref)
		}
	}
	// ~0 after bash or zsh expanded it into the current folder
	if _, err := findRun(e, t.TempDir()); err == nil || !strings.Contains(err.Error(), "your shell turned ~N into a folder; write last~N") {
		t.Errorf("expanded ~0: %v", err)
	}
}

func TestDiff(t *testing.T) {
	a, out, errb, hist := loopApp(t, nil)
	other := trendRun("cli-1000000003", 2, 50, 10)
	other.Test.Config.URL = "http://127.0.0.1:9/other"
	writeLog(t, hist, trendRun("cli-1000000001", 0, 10, 10), trendRun("cli-1000000002", 1, 20, 10), other)
	// default: the newest run (other target) has no earlier run of its target
	if code := a.Main([]string{"diff"}); code != ExitUsage || !strings.Contains(errb.String(), "no earlier run of") {
		t.Fatalf("diff: %d %s", code, errb)
	}
	if code := a.Main([]string{"diff", "00000001", "00000002", "--no-color"}); code != ExitOK {
		t.Fatalf("diff A B: %s", errb)
	}
	s := out.String()
	if !strings.Contains(s, "brench diff") || !strings.Contains(s, "p99") || !strings.Contains(s, "+100%") || !strings.Contains(s, "significant") {
		t.Fatalf("diff text:\n%s", s)
	}
	out.Reset()
	if code := a.Main([]string{"diff", "~2", "~1", "-o", "json"}); code != ExitOK {
		t.Fatal(errb)
	}
	var d struct {
		Kind       string                    `json:"kind"`
		A          diffSide                  `json:"a"`
		Comparison models.BaselineComparison `json:"comparison"`
	}
	if err := json.Unmarshal(out.Bytes(), &d); err != nil || d.Kind != "brench.diff" || d.A.ShortID != "00000001" || len(d.Comparison.Metrics) != 5 {
		t.Fatalf("json: %v %s", err, out)
	}
	out.Reset()
	if code := a.Main([]string{"diff", "00000001", "00000002", "-o", "md"}); code != ExitOK || !strings.Contains(out.String(), "| Metric | A | B |") {
		t.Fatalf("md: %s", out)
	}
	// a result file works as a side
	f := filepath.Join(t.TempDir(), "r.json")
	b, _ := json.Marshal(trendRun("file-run", 0, 10, 10))
	_ = os.WriteFile(f, b, 0o600)
	out.Reset()
	if code := a.Main([]string{"diff", f, "00000002"}); code != ExitOK {
		t.Fatalf("file side: %d %s", code, errb)
	}
	// with the other run gone, the default pair is the newest two of one target
	_ = a.Main([]string{"history", "rm", "00000003"})
	out.Reset()
	if code := a.Main([]string{"diff"}); code != ExitOK || !strings.Contains(out.String(), "00000001") {
		t.Fatalf("default pair: %d %s %s", code, out, errb)
	}
}

// brench again repeats the newest run with overrides and compares with it.
func TestAgainRepeatsAndCompares(t *testing.T) {
	srv := target(t)
	a, out, errb, hist := loopApp(t, nil)
	if code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "-q"}); code != ExitOK {
		t.Fatalf("first run: %s", errb)
	}
	out.Reset()
	errb.Reset()
	if code := a.Main([]string{"again", "-c", "2", "--json", "-"}); code != ExitOK {
		t.Fatalf("again: %d %s", code, errb)
	}
	if !strings.Contains(errb.String(), "again: brench run "+srv.URL) || !strings.Contains(errb.String(), "-c 2") {
		t.Errorf("again line: %s", errb)
	}
	var r models.FinalResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("json: %v", err)
	}
	if r.Baseline == nil || !strings.HasPrefix(r.Baseline.Source, "run ") || r.Test.Config.Workers != 2 {
		t.Fatalf("baseline = %+v, workers %d", r.Baseline, r.Test.Config.Workers)
	}
	entries, _ := loadRunLog(hist)
	if len(entries) != 2 || !strings.Contains(strings.Join(entries[0].Meta.Args, " "), "-c 2") {
		t.Fatalf("history: %d runs, newest command %q", len(entries), entries[0].Meta.Args)
	}
	// a secret the saved command did not keep must be given again
	errb.Reset()
	if code := a.Main([]string{"run", srv.URL, "-c", "1", "-d", "1s", "--allow-private", "-q", "--bearer", "x"}); code != ExitOK {
		t.Fatal(errb)
	}
	errb.Reset()
	if code := a.Main([]string{"again"}); code != ExitUsage || !strings.Contains(errb.String(), `brench again --bearer "$TOKEN"`) {
		t.Fatalf("again without the secret: %d %s", code, errb)
	}
}

func TestProjectBenchmarks(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	yaml := "url: " + srv.URL + "/\ndurationSeconds: 1\nworkers: 1\nheaders: {Accept: text/plain}\nbenchmarks:\n  home: {}\n  api:\n    url: " + srv.URL + "/api\n    requestsPerSecond: 20\n    headers: {X-Test: one}\n"
	p := filepath.Join(dir, "brench.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	pr, err := readProject(p)
	if err != nil || pr == nil || !reflect.DeepEqual(pr.names, []string{"home", "api"}) {
		t.Fatalf("project: %+v %v", pr, err)
	}
	cfg, err := pr.config("api", loadOptions{getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != srv.URL+"/api" || cfg.RequestsPerSecond != 20 || cfg.DurationSeconds != 1 || cfg.Name != "api" ||
		cfg.Headers["Accept"] != "text/plain" || cfg.Headers["X-Test"] != "one" {
		t.Fatalf("merged config: %+v", cfg)
	}
	a, out, errb, hist := loopApp(t, nil)
	if code := a.Main([]string{"run", "-f", p, "api", "--allow-private", "-q"}); code != ExitOK || !strings.Contains(out.String(), "api completed, ") {
		t.Fatalf("run api: %d %s %s", code, out, errb)
	}
	// The merged config is what ran (the request count itself depends on
	// how many of the 20 slots finish within the second on a busy machine).
	entries, _ := loadRunLog(hist)
	if len(entries) != 1 || entries[0].Meta.Benchmark != "api" ||
		entries[0].Run.Test.Config.RequestsPerSecond != 20 || entries[0].Run.Test.Config.URL != srv.URL+"/api" {
		t.Fatalf("history: %+v", entries)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "-f", p, "apu", "--allow-private"}, `Did you mean "api"?`},
		{[]string{"run", "-f", p, "--allow-private"}, "holds 2 benchmarks (home, api): name one"},
	} {
		errb.Reset()
		if code := a.Main(tc.args); code != ExitUsage || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%v: %d %s", tc.args, code, errb)
		}
	}
	out.Reset()
	if code := a.Main([]string{"ls", "-f", p, "--no-color"}); code != ExitOK {
		t.Fatal(errb)
	}
	if s := out.String(); !strings.Contains(s, "home") || !strings.Contains(s, "never run") || !strings.Contains(s, "20 req/s") || !strings.Contains(s, "p99 ") {
		t.Fatalf("ls:\n%s", s)
	}
	if !strings.Contains(out.String(), "Run one: brench run -f "+shellQuote(p)+" home") {
		t.Fatalf("ls -f should say how to run from that file:\n%s", out)
	}
	out.Reset()
	if code := a.Main([]string{"ls", "-f", p, "--names"}); code != ExitOK || out.String() != "home\napi\n" {
		t.Fatalf("names: %q", out)
	}

	// Another project with an "api" of its own shares the history: its ls
	// must not show this project's run.
	other := filepath.Join(t.TempDir(), "brench.yaml")
	if err := os.WriteFile(other, []byte("url: "+srv.URL+"/\nbenchmarks:\n  api:\n    url: "+srv.URL+"/api\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := a.Main([]string{"ls", "-f", other, "--no-color"}); code != ExitOK {
		t.Fatal(errb)
	}
	if s := out.String(); !strings.Contains(s, "never run") || strings.Contains(s, "p99 ") {
		t.Fatalf("ls of another project shows this one's run:\n%s", s)
	}
}

func TestProjectErrors(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"typo":  "benchmarks:\n  api:\n    worker: 2\n",
		"dup":   "benchmarks:\n  api: {}\n  api: {}\n",
		"empty": "benchmarks: {}\n",
		"name":  "benchmarks:\n  'a b': {}\n",
	} {
		p := filepath.Join(dir, name+".yaml")
		_ = os.WriteFile(p, []byte(body), 0o600)
		if _, err := readProject(p); err == nil {
			t.Errorf("%s: no error", name)
		} else if name == "typo" && !strings.Contains(err.Error(), `did you mean "workers"`) {
			t.Errorf("typo: %v", err)
		}
	}
	p := filepath.Join(dir, "plain.yaml")
	_ = os.WriteFile(p, []byte("url: http://x/\n"), 0o600)
	if pr, err := readProject(p); pr != nil || err != nil {
		t.Errorf("plain config: %v %v", pr, err)
	}
}

func TestNeedsShellAndArgv(t *testing.T) {
	for cmd, want := range map[string]bool{
		"go run ./cmd/api":           false,
		"./server --port 8080":       false,
		`"C:\Program Files\x\s.exe"`: false,
		"make build && ./server":     true,
		"PORT=8080 ./server":         true,
		"server > log.txt":           true,
		"echo $HOME":                 true,
	} {
		if got := needsShell(cmd); got != want {
			t.Errorf("needsShell(%q) = %v", cmd, got)
		}
	}
	argv, err := execArgv(`go run "./cmd/my api" -v`)
	if err != nil || !reflect.DeepEqual(argv, []string{"go", "run", "./cmd/my api", "-v"}) {
		t.Errorf("argv = %q, %v", argv, err)
	}
	if w, err := splitWindowsWords(`C:\bin\s.exe --dir "C:\a b"`); err != nil || !reflect.DeepEqual(w, []string{`C:\bin\s.exe`, "--dir", `C:\a b`}) {
		t.Errorf("windows words = %q, %v", w, err)
	}
	if _, err := splitWindowsWords(`"open`); err == nil {
		t.Error("unclosed quote: no error")
	}
}

func TestReadyTargets(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:8080/x": "127.0.0.1:8080", "https://localhost/": "localhost:443", "ws://[::1]:9/": "[::1]:9", "127.0.0.1:50051": "127.0.0.1:50051",
	} {
		if r, ok := readyFromTarget(in); !ok || r.addr != want {
			t.Errorf("%s -> %+v %v", in, r, ok)
		}
	}
	if _, ok := readyFromTarget("http://{{.Data.h}}/"); ok {
		t.Error("templated host accepted")
	}
	for _, bad := range []string{"nope", "ftp://x/", "http://"} {
		if _, err := parseReady(bad); err == nil {
			t.Errorf("parseReady(%q): no error", bad)
		}
	}
	for in, want := range map[string]bool{"http://127.0.0.1:1/": true, "http://localhost/": true, "http://[::1]:2/": true, "127.0.0.2:5": true, "http://example.com/": false, "http://10.0.0.1/": false} {
		if isLoopbackTarget(in) != want {
			t.Errorf("isLoopbackTarget(%s) != %v", in, want)
		}
	}
}

func TestOpenHeadless(t *testing.T) {
	a, _, errb, _ := loopApp(t, map[string]string{"CI": "true"})
	var opened []string
	old := openBrowser
	openBrowser = func(s string) error { opened = append(opened, s); return nil }
	t.Cleanup(func() { openBrowser = old })
	a.open("report.html")
	if len(opened) != 0 || !strings.Contains(errb.String(), "not opening a browser (this is a CI job)") {
		t.Fatalf("CI: opened %v, %s", opened, errb)
	}
	b, _, errb2, _ := loopApp(t, map[string]string{"DISPLAY": ":0"})
	b.open("http://127.0.0.1:1/")
	if len(opened) != 1 || opened[0] != "http://127.0.0.1:1/" || !strings.Contains(errb2.String(), "opened") {
		t.Fatalf("opened %v, %s", opened, errb2)
	}
	if got := openableURL("0.0.0.0", "8080"); got != "http://127.0.0.1:8080/" {
		t.Errorf("openableURL = %s", got)
	}
}

func TestDefaultStoreChoice(t *testing.T) {
	a, _, _, _ := loopApp(t, nil)
	if c := a.defaultStore(); !c.FromEnv {
		t.Errorf("STORE_PATH not used: %+v", c)
	}
	b, _, _, _ := testApp(t)
	dir := t.TempDir()
	old := userConfigDir
	userConfigDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { userConfigDir = old })
	if c := b.defaultStore(); c.Path != filepath.Join(dir, "brench", "runs.json") || c.Legacy {
		t.Errorf("default = %+v", c)
	}
	wd, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(wd) })
	work := t.TempDir()
	_ = os.Chdir(work)
	_ = os.MkdirAll("data", 0o755)
	_ = os.WriteFile(filepath.Join("data", "runs.json"), []byte("[]"), 0o600)
	c := b.defaultStore()
	if !c.Legacy || !strings.Contains(c.legacyNote(), "the old default history") {
		t.Errorf("legacy = %+v %q", c, c.legacyNote())
	}
}

func TestUnknownCommandHints(t *testing.T) {
	a, _, errb, _ := testApp(t)
	if code := a.Main([]string{"trend"}); code != ExitUsage || !strings.Contains(errb.String(), "Did you mean 'brench history trend'?") {
		t.Fatalf("%d %s", code, errb)
	}
}

func TestReportOpen(t *testing.T) {
	a, _, errb, hist := loopApp(t, nil)
	f := filepath.Join(t.TempDir(), "r.json")
	b, _ := json.Marshal(trendRun("cli-1000000042", 0, 10, 10))
	_ = os.WriteFile(f, b, 0o600)
	if code := a.Main([]string{"report", f, "--open"}); code != ExitOK || !strings.Contains(errb.String(), "could not open a browser") {
		t.Fatalf("%d %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(hist), "reports", "run-00000042.html")); err != nil {
		t.Fatalf("report not written: %v", err)
	}
}

func TestWithoutWatch(t *testing.T) {
	dir := t.TempDir()
	got := withoutWatch([]string{"run", "-f", "b.yaml", "--watch", dir, "-c", "2", "--watch=x,y", "--", "--watch"})
	want := []string{"run", "-f", "b.yaml", "-c", "2", "--", "--watch"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

// TestBareWordPrecedence pins the order brench WORD is read in: a known
// command, then a benchmark of ./brench.yaml, then the request-item / :port
// run forms, then "unknown command" with a did-you-mean.
func TestBareWordPrecedence(t *testing.T) {
	srv := target(t)
	dir := t.TempDir()
	yaml := "url: " + srv.URL + "/\nworkers: 1\nbenchmarks:\n  home: {}\n  ls: {}\n"
	if err := os.WriteFile(filepath.Join(dir, "brench.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{"a command wins over a benchmark of the same name", []string{"ls", "--names"}, ExitOK, "home\nls\n", ""},
		{"a benchmark", []string{"home", "-n", "2", "--allow-private", "-q"}, ExitOK, "home completed, 2 requests", ""},
		{"METHOD URL items", []string{"POST", srv.URL + "/x", "name=ada", "--print-curl"}, ExitOK, `--data-raw '{"name":"ada"}'`, ""},
		{":port shorthand", []string{":8080/health", "--print-curl"}, ExitOK, "curl http://localhost:8080/health", ""},
		{"a typo of a command", []string{"sevre"}, ExitUsage, "", "Did you mean 'brench serve'?"},
		{"a typo of a benchmark", []string{"hom"}, ExitUsage, "", "Did you mean 'brench home' (a benchmark of brench.yaml)?"},
		{"nothing close", []string{"zzzzzz"}, ExitUsage, "", `unknown command "zzzzzz"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out, errb, _ := loopApp(t, map[string]string{"BRENCH_NO_SAVE": "1"})
			code := a.Main(tc.args)
			if code != tc.code || !strings.Contains(out.String(), tc.stdout) || !strings.Contains(errb.String(), tc.stderr) {
				t.Fatalf("code %d (want %d)\nstdout: %s\nstderr: %s", code, tc.code, out, errb)
			}
		})
	}
}

func TestDiffFooterSaysConfidenceOnce(t *testing.T) {
	for _, tc := range []struct {
		conf  string
		notes []string
		want  string
	}{
		{"low", []string{"Low confidence: fewer than 5 windows."}, "Low confidence: fewer than 5 windows."},
		{"medium", []string{"Significance is tested over the per-second windows."}, "Medium confidence. Significance is tested over the per-second windows."},
		{"high", nil, "High confidence."},
	} {
		if got := diffFooter(tc.conf, tc.notes); got != tc.want {
			t.Errorf("diffFooter(%q) = %q, want %q", tc.conf, got, tc.want)
		}
	}
}

// A baseUrl with an unset ${env:NAME} listed relative urls as bare paths
// ("GET /items"), hiding that they go to the env's host.
func TestLsShowsUnsetBaseURL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "brench.yaml")
	if err := os.WriteFile(p, []byte("baseUrl: ${env:BRENCH_TEST_UNSET_BASE}\nbenchmarks:\n  items:\n    url: /items?x=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, out, errb, _ := loopApp(t, nil)
	if code := a.Main([]string{"ls", "-f", p, "--no-color"}); code != ExitOK {
		t.Fatal(errb)
	}
	if !strings.Contains(out.String(), "GET ${env:BRENCH_TEST_UNSET_BASE}/items?x=1") {
		t.Fatalf("ls hides the baseUrl:\n%s", out)
	}
}
