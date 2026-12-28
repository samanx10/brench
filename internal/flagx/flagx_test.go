package flagx

import (
	"errors"
	"flag"
	"io"
	"reflect"
	"testing"
	"time"
)

func TestLevenshtein(t *testing.T) {
	for _, c := range []struct {
		a, b string
		d    int
	}{
		{"", "", 0}, {"abc", "", 3}, {"", "abc", 3}, {"kitten", "sitting", 3},
		{"duration", "durtion", 1}, {"concurency", "concurrency", 1},
		{"rounds", "roudns", 1}, // transposition counts as one edit
		{"json", "jsno", 1}, {"same", "same", 0}, {"héllo", "hello", 1},
	} {
		if got := Levenshtein(c.a, c.b); got != c.d {
			t.Errorf("Levenshtein(%q, %q) = %d, want %d", c.a, c.b, got, c.d)
		}
	}
}

func TestSuggest(t *testing.T) {
	known := []string{"concurrency", "c", "duration", "d", "rate", "rounds", "round", "json", "junit", "share-dir", "allow-private", "max-in-flight", "md", "markdown"}
	for in, want := range map[string][]string{
		"concurency":    {"concurrency"},
		"durtion":       {"duration"},
		"shre-dir":      {"share-dir"},
		"share_dir":     {"share-dir"}, // underscores and case are normalised
		"Allow-Private": {"allow-private"},
		"allowprivate":  {"allow-private"},
		"max-inflight":  {"max-in-flight"},
		"conc":          {"concurrency"}, // a prefix of a long flag
		"roudns":        {"rounds"},
		"jsn":           {"json"},
		"bogus":         nil,
		"x":             nil, // one letter never matches a long flag by distance
		"rat":           {"rate"},
	} {
		if got := Suggest(in, known); !reflect.DeepEqual(got, want) {
			t.Errorf("Suggest(%q) = %v, want %v", in, got, want)
		}
	}
	// --agent is one letter off --agents, and only a prefix of the others.
	if got := Suggest("agent", []string{"agent-cmd", "agent-fingerprint", "agents"}); !reflect.DeepEqual(got, []string{"agents"}) {
		t.Errorf("Suggest(agent) = %v, want [agents]", got)
	}
	// Ties give both, best first.
	if got := Suggest("roun", []string{"round", "rounds"}); !reflect.DeepEqual(got, []string{"round", "rounds"}) {
		t.Errorf("tie: %v", got)
	}
}

func newFS() *flag.FlagSet {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Int("concurrency", 10, "")
	fs.Int("c", 10, "")
	fs.Duration("timeout", time.Second, "")
	fs.Float64("alpha", 0.05, "")
	fs.Bool("quiet", false, "")
	fs.String("json", "", "")
	return fs
}

func explain(args ...string) string {
	fs := newFS()
	return Explain(fs.Parse(args), fs, "baseline-target").Error()
}

func TestExplain(t *testing.T) {
	for args, want := range map[string]string{
		"--concurency=5":   "unknown flag --concurency (did you mean --concurrency?)",
		"--baseline-targt": "unknown flag --baseline-targt (did you mean --baseline-target?)", // extra names
		"--bogus":          "unknown flag --bogus",
		"-z":               "unknown flag -z",
		"-c=abc":           `invalid value "abc" for -c: want a whole number, for example 10`,
		"--alpha=x":        `invalid value "x" for --alpha: want a number, for example 0.05`,
		"--timeout=10":     `invalid value "10" for --timeout: want a duration, for example 10s or 2m`,
		"--quiet=maybe":    `invalid value "maybe" for --quiet: want true or false`,
		"--json":           "flag --json needs a value",
		"--concurrency":    "flag --concurrency needs a value: a whole number, for example 10",
	} {
		if got := explain(args); got != want {
			t.Errorf("%s:\n got %q\nwant %q", args, got, want)
		}
	}
	var u *UnknownFlagError
	fs := newFS()
	if err := Explain(fs.Parse([]string{"--quite"}), fs); !errors.As(err, &u) || u.Name != "quite" || u.Suggestions[0] != "quiet" {
		t.Fatalf("typed error: %#v", err)
	}
	if err := Explain(flag.ErrHelp, fs); err != flag.ErrHelp {
		t.Fatalf("ErrHelp changed: %v", err)
	}
	if Explain(nil, fs) != nil {
		t.Fatal("nil changed")
	}
	other := errors.New("something else")
	if Explain(other, fs) != other {
		t.Fatal("unrecognised errors pass through")
	}
	if got := (&UnknownFlagError{Name: "roun", Suggestions: []string{"round", "rounds"}}).Error(); got != "unknown flag --roun (did you mean --round or --rounds?)" {
		t.Fatalf("two suggestions: %s", got)
	}
}

// A flag known to another command is not suggested for itself: "unknown
// flag --agents (did you mean --agents?)".
func TestSuggestSkipsTheNameItself(t *testing.T) {
	if got := Suggest("agents", []string{"agents", "agent-cmd", "rate"}); len(got) != 0 && got[0] == "agents" {
		t.Fatalf("Suggest(agents) = %v", got)
	}
	if got := Unknown("agents", []string{"agents"}).Error(); got != "unknown flag --agents" {
		t.Fatalf("Unknown = %q", got)
	}
}
