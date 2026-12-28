// Package render turns brench results into shareable artifacts: SVG posters
// (1200x630 Open Graph card and 1080x1350 tall poster), shields-style badges,
// Markdown and a small self-contained HTML page for comparisons and LLM runs.
//
// Everything here is pure Go and deterministic: the same input always gives the
// same bytes (golden-file tested), nothing reads the clock, and the SVGs make no
// external requests (system font stacks only, no images, no links). Every string
// that comes from a user (names, labels, targets, verdicts, model names) is
// XML-escaped, and targets are shown without their query string or credentials.
package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/models"
	"github.com/samanx10/brench/internal/stats"
	"github.com/samanx10/brench/internal/textenc"
)

// Kind is the type of a brench JSON document.
type Kind string

const (
	KindRun        Kind = "run"        // models.FinalResult (brench run --json)
	KindComparison Kind = "comparison" // models.Comparison (brench vs --json)
	KindLLM        Kind = "llm"        // models.LLMRun (brench llm --json)
)

// Doc is a decoded brench document; exactly one of the pointers is set.
type Doc struct {
	Kind       Kind
	Run        *models.FinalResult
	Comparison *models.Comparison
	LLM        *models.LLMRun
}

// Decode detects whether data is a run, a comparison or an LLM run and decodes
// it. It also accepts the server's GET /api/tests/{id} wrapper ({"result": ...}).
func Decode(data []byte) (Doc, error) {
	data = bytes.TrimSpace(textenc.Decode(data))
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return Doc{}, fmt.Errorf("not a brench JSON report: %w", err)
	}
	if inner, ok := keys["result"]; ok && !has(keys, "test") && !has(keys, "levels") {
		if bytes.HasPrefix(bytes.TrimSpace(inner), []byte("{")) {
			return Decode(inner)
		}
	}
	switch {
	case has(keys, "a") && has(keys, "b") && has(keys, "metrics"):
		var c models.Comparison
		if err := json.Unmarshal(data, &c); err != nil {
			return Doc{}, fmt.Errorf("comparison JSON: %w", err)
		}
		return Doc{Kind: KindComparison, Comparison: &c}, nil
	case has(keys, "levels"):
		var l models.LLMRun
		if err := json.Unmarshal(data, &l); err != nil {
			return Doc{}, fmt.Errorf("llm JSON: %w", err)
		}
		return Doc{Kind: KindLLM, LLM: &l}, nil
	case has(keys, "test") || has(keys, "latency"):
		var r models.FinalResult
		if err := json.Unmarshal(data, &r); err != nil {
			return Doc{}, fmt.Errorf("run JSON: %w", err)
		}
		return Doc{Kind: KindRun, Run: &r}, nil
	case has(keys, "runs"):
		return Doc{}, errors.New("this looks like a gate baseline file (many runs); pass a single run, comparison or llm JSON")
	}
	return Doc{}, errors.New("unrecognised JSON: expected a brench run (--json), a vs comparison or an llm run")
}

func has(m map[string]json.RawMessage, k string) bool { _, ok := m[k]; return ok }

// Options controls poster rendering.
type Options struct {
	// Theme is "dark" (default) or "light".
	Theme string
}

// Themes lists the accepted Options.Theme values.
var Themes = []string{"dark", "light"}

// palette holds the colours of one theme. They match the HTML report and the
// web UI (warm paper light theme, graphite dark theme).
type palette struct {
	bg, surface, sunk, line, strong, grid string
	ink, muted, subtle                    string
	accent, p99, p50                      string
	sideA, sideB                          string
	pass, passBg, fail, failBg            string
	warn, warnBg                          string
}

var (
	darkPalette = palette{
		bg: "#16181d", surface: "#1d2026", sunk: "#191b20", line: "#30343c", strong: "#454a54", grid: "#272a31",
		ink: "#eceae5", muted: "#b4b8c2", subtle: "#8b909b",
		accent: "#93a8f0", p99: "#e77fb7", p50: "#8a8fa0",
		sideA: "#5b9cf2", sideB: "#f2884b",
		pass: "#7fd3a0", passBg: "#1d3326", fail: "#f08a7f", failBg: "#3a2220",
		warn: "#f0c674", warnBg: "#372d1b",
	}
	lightPalette = palette{
		bg: "#f7f5f0", surface: "#fdfcfa", sunk: "#efece6", line: "#dedad2", strong: "#c5c0b6", grid: "#e8e5de",
		ink: "#23262f", muted: "#575b66", subtle: "#7b7f89",
		accent: "#3651c9", p99: "#b5307a", p50: "#8a8fa0",
		sideA: "#2a6fdb", sideB: "#d9622b",
		pass: "#2e7d4f", passBg: "#e6f3ea", fail: "#b8322a", failBg: "#fbeceb",
		warn: "#8a5a12", warnBg: "#fbf2e1",
	}
)

func (o Options) palette() palette {
	if strings.EqualFold(o.Theme, "light") {
		return lightPalette
	}
	return darkPalette
}

// ValidTheme reports whether t is an accepted theme name ("" means dark).
func ValidTheme(t string) bool {
	return t == "" || strings.EqualFold(t, "dark") || strings.EqualFold(t, "light")
}

const (
	fontSans = `system-ui,-apple-system,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif`
	fontMono = `ui-monospace,'SF Mono','JetBrains Mono','Cascadia Mono',Menlo,Consolas,monospace`
)

// ---------- escaping and text ----------

// esc XML-escapes s for text and attribute values (also drops characters XML
// cannot carry).
func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r == '\'':
			b.WriteString("&#39;")
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case r < 0x20, r == 0xFFFE, r == 0xFFFF, r >= 0xD800 && r <= 0xDFFF, r == utf8.RuneError:
			// not representable in XML 1.0: drop
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// textWidth estimates the rendered width of s in px. Posters use system fonts we
// cannot measure, so this is a conservative per-character estimate used only to
// truncate and to place neighbouring elements.
func textWidth(s string, size float64, mono bool) float64 {
	if mono {
		return float64(utf8.RuneCountInString(s)) * size * 0.61
	}
	w := 0.0
	for _, r := range s {
		switch {
		case r == ' ' || r == '.' || r == ',' || r == ':' || r == ';' || r == '\'' || r == '|' || r == '!' || r == 'i' || r == 'l' || r == 'j' || r == 'I':
			w += 0.29
		case r == 'f' || r == 't' || r == 'r' || r == '(' || r == ')' || r == '/' || r == '-':
			w += 0.38
		case r == 'm' || r == 'w' || r == 'M' || r == 'W' || r == '@' || r == '%':
			w += 0.88
		case r >= 'A' && r <= 'Z':
			w += 0.68
		case r >= '0' && r <= '9':
			w += 0.58
		case r > 0x2E80:
			w += 1.0 // CJK and other wide scripts
		default:
			w += 0.56
		}
	}
	return w * size
}

// fit truncates s with an ellipsis so it fits maxW px.
func fit(s string, size, maxW float64, mono bool) string {
	if textWidth(s, size, mono) <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 1 {
		rs = rs[:len(rs)-1]
		t := strings.TrimRight(string(rs), " ") + "…"
		if textWidth(t, size, mono) <= maxW {
			return t
		}
	}
	return "…"
}

// wrap splits s into at most maxLines lines of maxW px; the last line is
// truncated with an ellipsis if needed.
func wrap(s string, size, maxW float64, maxLines int) []string {
	words := strings.Fields(s)
	var lines []string
	cur := ""
	for i, w := range words {
		next := w
		if cur != "" {
			next = cur + " " + w
		}
		if textWidth(next, size, false) <= maxW || cur == "" {
			cur = next
			continue
		}
		lines = append(lines, cur)
		cur = w
		if len(lines) == maxLines-1 {
			cur = strings.Join(words[i:], " ")
			break
		}
	}
	if cur != "" {
		lines = append(lines, fit(cur, size, maxW, false))
	}
	return lines
}

// displayTarget shows a URL without scheme, credentials, query or fragment, so
// tokens in query strings never end up on a poster.
func displayTarget(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		return raw
	}
	p := u.EscapedPath()
	if p == "/" {
		p = ""
	}
	return u.Host + p
}

// ---------- numbers ----------

func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// msParts splits a latency into number and unit with 3 significant digits (the
// HDR histogram precision), switching to seconds at 1 s.
func msParts(v float64) (string, string) {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0) || v < 0:
		return "–", ""
	case v == 0:
		return "0", "ms"
	case v < 1:
		return strconv.FormatFloat(v, 'f', 3, 64), "ms"
	case v < 10:
		return strconv.FormatFloat(v, 'f', 2, 64), "ms"
	case v < 100:
		return strconv.FormatFloat(v, 'f', 1, 64), "ms"
	case v < 1000:
		return strconv.FormatFloat(v, 'f', 0, 64), "ms"
	case v < 10000:
		return strconv.FormatFloat(v/1000, 'f', 2, 64), "s"
	case v < 100000:
		return strconv.FormatFloat(v/1000, 'f', 1, 64), "s"
	}
	return strconv.FormatFloat(v/1000, 'f', 0, 64), "s"
}

func fmtMs(v float64) string {
	n, u := msParts(v)
	if u == "" {
		return n
	}
	return n + " " + u
}

// fmtRate formats requests (or tokens) per second: 1 decimal below 100,
// thousands separators above.
func fmtRate(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "–"
	case v < 100:
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	return fmtInt(int64(math.Round(v)))
}

// fmtCompact gives a short rate for badges: 950, 4.98k, 12.3k, 1.2M.
func fmtCompact(v float64) string {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return "–"
	case v < 10:
		return strconv.FormatFloat(v, 'f', 1, 64)
	case v < 1000:
		return strconv.FormatFloat(v, 'f', 0, 64)
	case v < 10_000:
		return trimZeros(strconv.FormatFloat(v/1000, 'f', 2, 64)) + "k"
	case v < 100_000:
		return trimZeros(strconv.FormatFloat(v/1000, 'f', 1, 64)) + "k"
	case v < 1_000_000:
		return strconv.FormatFloat(v/1000, 'f', 0, 64) + "k"
	}
	return trimZeros(strconv.FormatFloat(v/1_000_000, 'f', 2, 64)) + "M"
}

func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

func fmtPct(v float64) string {
	switch {
	case v >= 99.995 && v < 100:
		return "99.99%"
	case v > 0 && v < 0.01:
		return "<0.01%"
	}
	return strconv.FormatFloat(v, 'f', 2, 64) + "%"
}

func fmtSeconds(v float64) string {
	switch {
	case v <= 0:
		return "0 s"
	case v == math.Trunc(v) && v < 120:
		return strconv.FormatFloat(v, 'f', 0, 64) + " s"
	case v < 10:
		return strconv.FormatFloat(v, 'f', 2, 64) + " s"
	case v < 120:
		return strconv.FormatFloat(v, 'f', 1, 64) + " s"
	case v < 7200:
		m := int(v) / 60
		s := int(math.Round(v)) % 60
		if s == 0 {
			return strconv.Itoa(m) + " min"
		}
		return fmt.Sprintf("%d min %d s", m, s)
	}
	return strconv.FormatFloat(v/3600, 'f', 1, 64) + " h"
}

// fmtFactor prints a ratio as "2.9×", "1.04×", "12×".
func fmtFactor(f float64) string {
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0) || f <= 0:
		return "–"
	case f >= 10:
		return strconv.FormatFloat(f, 'f', 0, 64) + "×"
	case f >= 1.095:
		return strconv.FormatFloat(f, 'f', 1, 64) + "×"
	}
	return strconv.FormatFloat(f, 'f', 2, 64) + "×"
}

// fmtP formats a p-value: "p = 0.053", "p < 0.001" (see stats.FormatP).
func fmtP(p float64) string {
	if math.IsNaN(p) {
		return "p n/a"
	}
	f := stats.FormatP(p)
	if strings.HasPrefix(f, "<") {
		return "p " + f
	}
	return "p = " + f
}

func fmtDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02")
}

func envLine(e *models.Environment) string {
	if e == nil {
		return ""
	}
	var parts []string
	v := e.BrenchVersion
	if v != "" {
		if len(v) > 24 {
			v = v[:24] + "…"
		}
		parts = append(parts, "brench "+v)
	}
	if e.OS != "" {
		parts = append(parts, e.OS+"/"+e.Arch)
	}
	if e.CPUs > 0 {
		parts = append(parts, strconv.Itoa(e.CPUs)+" CPU")
	}
	if e.GoVersion != "" {
		parts = append(parts, e.GoVersion)
	}
	return strings.Join(parts, " · ")
}

func f1(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }
