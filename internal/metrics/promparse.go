package metrics

import (
	"bufio"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ParseProm parses and checks Prometheus text exposition output, the way a
// strict scraper would: every family has one HELP and one TYPE line before
// its samples, a family's samples are contiguous, sample names belong to
// their family (name_bucket, _sum and _count for histograms), label syntax
// and escapes are valid, and every histogram series has le bounds in
// increasing order ending in +Inf with non-decreasing counts and a +Inf
// bucket equal to _count. It returns every sample keyed by
// `name{label="value",...}` with labels sorted, and each family's type.
//
// brench's own tests use it to validate /metrics and textfile output.
func ParseProm(text string) (samples map[string]float64, types map[string]string, err error) {
	samples, types = map[string]float64{}, map[string]string{}
	helps := map[string]bool{}
	done := map[string]bool{} // families whose samples have ended
	cur := ""
	type hkey struct{ fam, labels string }
	type bucket struct {
		le    float64
		count float64
	}
	buckets := map[hkey][]bucket{}
	counts := map[hkey]float64{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	line := 0
	fail := func(format string, a ...any) (map[string]float64, map[string]string, error) {
		return nil, nil, fmt.Errorf("line %d: %s", line, fmt.Sprintf(format, a...))
	}
	for sc.Scan() {
		line++
		l := sc.Text()
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "#") {
			f := strings.SplitN(l, " ", 4)
			if len(f) < 3 || (f[1] != "HELP" && f[1] != "TYPE") {
				continue // a comment
			}
			name := f[2]
			if !metricName.MatchString(name) {
				return fail("bad metric name %q", name)
			}
			if done[name] || (cur != "" && cur != name && samplesOf(samples, name)) {
				return fail("%s for %s after its samples", f[1], name)
			}
			if f[1] == "HELP" {
				if helps[name] {
					return fail("second HELP for %s", name)
				}
				helps[name] = true
			} else {
				if _, ok := types[name]; ok {
					return fail("second TYPE for %s", name)
				}
				if len(f) < 4 {
					return fail("TYPE without a type")
				}
				switch f[3] {
				case "counter", "gauge", "histogram", "summary", "untyped":
				default:
					return fail("unknown type %q", f[3])
				}
				types[name] = f[3]
			}
			if cur != name && cur != "" {
				done[cur] = true
			}
			cur = name
			continue
		}
		name, labels, value, err := parseSample(l)
		if err != nil {
			return fail("%v", err)
		}
		fam := name
		if types[cur] == "histogram" {
			for _, suf := range []string{"_bucket", "_sum", "_count"} {
				if strings.TrimSuffix(name, suf) == cur && strings.HasSuffix(name, suf) {
					fam = cur
				}
			}
		}
		if fam != cur {
			return fail("sample %s outside its family (current family %s)", name, cur)
		}
		if _, ok := types[fam]; !ok || !helps[fam] {
			return fail("sample %s without HELP and TYPE", name)
		}
		if types[fam] == "counter" && (value < 0 || math.IsNaN(value)) {
			return fail("counter %s is %v", name, value)
		}
		var le string
		var rest []string
		for _, kv := range labels {
			if kv[0] == "le" && strings.HasSuffix(name, "_bucket") {
				le = kv[1]
				continue
			}
			rest = append(rest, kv[0]+"=\""+kv[1]+"\"")
		}
		sort.Strings(rest)
		all := append(append([]string(nil), rest...), labelPair("le", le)...)
		sort.Strings(all)
		key := name + "{" + strings.Join(all, ",") + "}"
		if _, dup := samples[key]; dup {
			return fail("duplicate series %s", key)
		}
		samples[key] = value
		if types[fam] == "histogram" {
			hk := hkey{fam, strings.Join(rest, ",")}
			switch {
			case strings.HasSuffix(name, "_bucket"):
				if le == "" {
					return fail("%s without le", name)
				}
				b, err := parseValue(le)
				if err != nil {
					return fail("bad le %q", le)
				}
				bs := buckets[hk]
				if n := len(bs); n > 0 {
					if b <= bs[n-1].le {
						return fail("le %v not above %v", b, bs[n-1].le)
					}
					if value < bs[n-1].count {
						return fail("bucket le=%v holds %v, below le=%v's %v: not cumulative", b, value, bs[n-1].le, bs[n-1].count)
					}
				}
				buckets[hk] = append(bs, bucket{b, value})
			case strings.HasSuffix(name, "_count"):
				counts[hk] = value
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	for hk, bs := range buckets {
		if len(bs) == 0 || !math.IsInf(bs[len(bs)-1].le, 1) {
			return nil, nil, fmt.Errorf("%s{%s}: last bucket is not le=\"+Inf\"", hk.fam, hk.labels)
		}
		c, ok := counts[hk]
		if !ok {
			return nil, nil, fmt.Errorf("%s{%s}: no _count", hk.fam, hk.labels)
		}
		if c != bs[len(bs)-1].count {
			return nil, nil, fmt.Errorf("%s{%s}: +Inf bucket %v != _count %v", hk.fam, hk.labels, bs[len(bs)-1].count, c)
		}
	}
	return samples, types, nil
}

func labelPair(k, v string) []string {
	if v == "" {
		return nil
	}
	return []string{k + "=\"" + v + "\""}
}

func samplesOf(samples map[string]float64, fam string) bool {
	for k := range samples {
		if strings.HasPrefix(k, fam+"{") || strings.HasPrefix(k, fam+"_") {
			return true
		}
	}
	return false
}

var metricName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

func parseValue(s string) (float64, error) {
	switch s {
	case "+Inf":
		return math.Inf(1), nil
	case "-Inf":
		return math.Inf(-1), nil
	case "NaN":
		return math.NaN(), nil
	}
	return strconv.ParseFloat(s, 64)
}

// parseSample parses `name{a="b",c="d"} value` (no timestamp allowed: brench
// never writes one).
func parseSample(l string) (name string, labels [][2]string, value float64, err error) {
	i := strings.IndexAny(l, "{ ")
	if i <= 0 {
		return "", nil, 0, fmt.Errorf("bad sample %q", l)
	}
	name = l[:i]
	if !metricName.MatchString(name) {
		return "", nil, 0, fmt.Errorf("bad metric name %q", name)
	}
	rest := l[i:]
	if rest[0] == '{' {
		rest = rest[1:]
		seen := map[string]bool{}
		for {
			if strings.HasPrefix(rest, "}") {
				rest = rest[1:]
				break
			}
			eq := strings.Index(rest, `="`)
			if eq <= 0 {
				return "", nil, 0, fmt.Errorf("bad labels in %q", l)
			}
			k := rest[:eq]
			if !labelName.MatchString(k) || seen[k] {
				return "", nil, 0, fmt.Errorf("bad or repeated label name %q", k)
			}
			seen[k] = true
			rest = rest[eq+2:]
			var v strings.Builder
			closed := false
			for j := 0; j < len(rest); j++ {
				c := rest[j]
				if c == '\\' && j+1 < len(rest) {
					switch rest[j+1] {
					case '\\', '"':
						v.WriteByte(rest[j+1])
					case 'n':
						v.WriteByte('\n')
					default:
						return "", nil, 0, fmt.Errorf("bad escape in %q", l)
					}
					j++
					continue
				}
				if c == '"' {
					rest = rest[j+1:]
					closed = true
					break
				}
				if c == '\n' {
					return "", nil, 0, fmt.Errorf("newline in label value")
				}
				v.WriteByte(c)
			}
			if !closed {
				return "", nil, 0, fmt.Errorf("unterminated label value in %q", l)
			}
			labels = append(labels, [2]string{k, v.String()})
			rest = strings.TrimPrefix(rest, ",")
		}
	}
	if !strings.HasPrefix(rest, " ") {
		return "", nil, 0, fmt.Errorf("no value in %q", l)
	}
	f := strings.Fields(rest)
	if len(f) != 1 {
		return "", nil, 0, fmt.Errorf("want exactly one value (no timestamp) in %q", l)
	}
	value, err = parseValue(f[0])
	if err != nil {
		return "", nil, 0, fmt.Errorf("bad value in %q", l)
	}
	return name, labels, value, nil
}
