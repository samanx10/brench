// Package flagx turns the standard flag package's terse parse errors into
// messages that say what is wrong and what to type instead, including
// "did you mean --x?" for unknown flags.
package flagx

import (
	"errors"
	"flag"
	"fmt"
	"sort"
	"strings"
)

// UnknownFlagError is an unknown flag with the closest known names.
type UnknownFlagError struct {
	Name        string   // as typed, without dashes
	Suggestions []string // known flag names without dashes, best first
}

func (e *UnknownFlagError) Error() string {
	msg := "unknown flag " + Dash(e.Name)
	switch len(e.Suggestions) {
	case 0:
	case 1:
		msg += fmt.Sprintf(" (did you mean %s?)", Dash(e.Suggestions[0]))
	default:
		ds := make([]string, len(e.Suggestions))
		for i, s := range e.Suggestions {
			ds[i] = Dash(s)
		}
		msg += fmt.Sprintf(" (did you mean %s or %s?)", strings.Join(ds[:len(ds)-1], ", "), ds[len(ds)-1])
	}
	return msg
}

// Dash renders a flag name the way the help text writes it: -c, --duration.
func Dash(name string) string {
	if len([]rune(name)) == 1 {
		return "-" + name
	}
	return "--" + name
}

// Names lists every flag defined on fs.
func Names(fs *flag.FlagSet) []string {
	var out []string
	fs.VisitAll(func(f *flag.Flag) { out = append(out, f.Name) })
	return out
}

// Explain rewrites an error returned by fs.Parse. Unknown flags get
// suggestions from fs's flags plus extra (names of flags another parser
// handles for the same command); missing and invalid values name the flag
// with its dashes and say what kind of value it takes. flag.ErrHelp and nil
// are returned unchanged, as is any error it does not recognise.
func Explain(err error, fs *flag.FlagSet, extra ...string) error {
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		return Unknown(strings.TrimLeft(name, "-"), append(Names(fs), extra...))
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: "); ok {
		name = strings.TrimLeft(name, "-")
		return fmt.Errorf("flag %s needs a value%s", Dash(name), kindHint(fs, name, ": %s"))
	}
	// invalid value "x" for flag -c: parse error
	// invalid boolean value "x" for -q: parse error
	for _, pre := range []string{"invalid value ", "invalid boolean value "} {
		rest, ok := strings.CutPrefix(msg, pre)
		if !ok {
			continue
		}
		val, after, ok := cutQuoted(rest)
		if !ok {
			break
		}
		after = strings.TrimPrefix(strings.TrimPrefix(after, " for flag "), " for ")
		name, reason, _ := strings.Cut(after, ": ")
		name = strings.TrimLeft(name, "-")
		if f := fs.Lookup(name); f != nil && isGenericReason(reason) {
			reason = "want " + kind(f)
		}
		return fmt.Errorf("invalid value %s for %s: %s", val, Dash(name), reason)
	}
	return err
}

// Unknown builds an UnknownFlagError for name against the known names.
func Unknown(name string, known []string) *UnknownFlagError {
	return &UnknownFlagError{Name: name, Suggestions: Suggest(name, known)}
}

// Suggest returns up to two known names close to name: an exact match
// ignoring case and dashes/underscores, names with name as a prefix (a
// shortened flag), or names within a small edit distance (a typo).
func Suggest(name string, known []string) []string {
	norm := func(s string) string {
		return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(s))
	}
	n := norm(name)
	if n == "" {
		return nil
	}
	type cand struct {
		name      string
		dist, lev int // lev: the plain edit distance, to break ties
	}
	seen := map[string]bool{}
	var cs []cand
	for _, k := range known {
		// one-letter flags are too easy to "match"; the name as typed is not
		// a suggestion for itself (it is known to another command)
		if seen[k] || len([]rune(k)) < 2 || k == name {
			continue
		}
		seen[k] = true
		kn := norm(k)
		lev := Levenshtein(n, kn)
		d := lev
		switch {
		case kn == n:
			d = 0
		case len(n) >= 3 && strings.HasPrefix(kn, n):
			d = 1
		}
		limit := max(1, len(n)/3)
		if d <= limit {
			cs = append(cs, cand{k, d, lev})
		}
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].dist != cs[j].dist {
			return cs[i].dist < cs[j].dist
		}
		// --agent: --agents (one letter off) before --agent-cmd (a prefix)
		if cs[i].lev != cs[j].lev {
			return cs[i].lev < cs[j].lev
		}
		return cs[i].name < cs[j].name
	})
	var out []string
	for _, c := range cs {
		if len(out) == 2 || (len(out) > 0 && (c.dist > cs[0].dist || c.lev > cs[0].lev+1)) {
			break
		}
		out = append(out, c.name)
	}
	return out
}

// Levenshtein is the edit distance between a and b (insertions, deletions,
// substitutions; adjacent transpositions count as one edit).
func Levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

func cutQuoted(s string) (quoted, rest string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", false
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			return s[:i+1], s[i+1:], true
		}
	}
	return "", "", false
}

func isGenericReason(r string) bool {
	return r == "" || r == "parse error" || r == "value out of range" || strings.HasPrefix(r, "strconv.")
}

func kindHint(fs *flag.FlagSet, name, format string) string {
	if f := fs.Lookup(name); f != nil && kind(f) != "a value" {
		return fmt.Sprintf(format, kind(f))
	}
	return ""
}

// Kinder is implemented by custom flag values that can say what they take.
type Kinder interface{ Kind() string }

// kind describes the value a flag takes, from its default value's type.
func kind(f *flag.Flag) string {
	if k, ok := f.Value.(Kinder); ok {
		return k.Kind()
	}
	type boolFlag interface{ IsBoolFlag() bool }
	if b, ok := f.Value.(boolFlag); ok && b.IsBoolFlag() {
		return "true or false"
	}
	switch fmt.Sprintf("%T", f.Value) {
	case "*flag.intValue", "*flag.int64Value", "*flag.uintValue", "*flag.uint64Value":
		return "a whole number, for example 10"
	case "*flag.float64Value":
		return "a number, for example 0.05"
	case "*flag.durationValue":
		return "a duration, for example 10s or 2m"
	}
	return "a value"
}
