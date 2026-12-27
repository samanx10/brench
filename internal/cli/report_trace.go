package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/samanx10/brench/internal/insights"
	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// Terminal sections for Server-Timing and trace exemplars (Sprint 16).

// serverTiming prints what the target said about its own time.
func (p *printer) serverTiming(r models.FinalResult) {
	st := r.ServerTiming
	if st == nil || st.Responses == 0 {
		return
	}
	from := "sum of its metrics"
	if st.TotalFrom == "total" {
		from = "its total metric"
	}
	p.section("Server says", "from its Server-Timing header, p50 / p99")
	p.line("  %s%s / %s  %s  %s", padRight("server", 12), padLeft(fmtMs(st.Total.P50), 9), padRight(fmtMs(st.Total.P99), 9),
		padLeft("", 6), p.s.dim("its own time per response ("+from+")"))
	for _, m := range st.Metrics {
		if m.Name == "total" {
			continue
		}
		name := m.Name
		if width(name) > 12 {
			name = string([]rune(name)[:11]) + "…"
		}
		if m.Dur.Count == 0 {
			p.line("  %s%s  %s", padRight(name, 12), padLeft("", 30), p.s.dim(descText(m)))
			continue
		}
		hint := shareBar(m.SharePct, 10) + " " + fmtShare(m.SharePct) + " of server time"
		if d := descText(m); d != "" {
			hint += " · " + d
		}
		p.line("  %s%s / %s  %s  %s", padRight(name, 12), padLeft(fmtMs(m.Dur.P50), 9), padRight(fmtMs(m.Dur.P99), 9),
			padLeft("", 6), p.s.dim(hint))
	}
	note := fmt.Sprintf("%s of %s responses carried the header", fmtInt(st.Responses), fmtInt(r.Metrics.TotalRequests))
	if st.Dropped > 0 {
		note += fmt.Sprintf("; %s entries of names past the first 16 not shown", fmtInt(st.Dropped))
	}
	p.line("  %s", p.s.dim(note))
	if f, ok := insights.ServerTimingFinding(r); ok {
		p.prose(f.Title+".", nil)
	}
}

// fmtShare prints a share: 61%, 8.5%, 0.4%.
func fmtShare(v float64) string {
	switch {
	case v >= 10:
		return fmt.Sprintf("%.0f%%", v)
	case v >= 1:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + "%"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".") + "%"
}

func shareBar(pct float64, n int) string {
	full := int(pct/100*float64(n) + 0.5)
	full = min(max(full, 0), n)
	return strings.Repeat("█", full) + strings.Repeat("░", n-full)
}

// descText summarises a metric's desc counts: "hit 75% · miss 25%".
func descText(m models.ServerTimingMetric) string {
	if len(m.Desc) == 0 {
		return ""
	}
	type kv struct {
		k string
		v int64
	}
	var all []kv
	var total int64
	for k, v := range m.Desc {
		all = append(all, kv{k, v})
		total += v
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v > all[j].v || all[i].v == all[j].v && all[i].k < all[j].k })
	var parts []string
	for i, x := range all {
		if i == 3 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %s", x.k, fmtShare(float64(x.v)/float64(total)*100)))
	}
	return strings.Join(parts, " · ")
}

// exemplarsShown is how many exemplars the terminal lists.
const exemplarsShown = 5

// traces prints the slowest and failed requests' trace ids, as links when
// the run has a --trace-url and the terminal shows OSC 8 hyperlinks.
func (p *printer) traces(r models.FinalResult) {
	if len(r.Exemplars) == 0 {
		return
	}
	tmpl := r.Test.Config.TraceURL
	links := tmpl != "" && p.s.on && hyperlinks()
	hint := "trace ids of the slowest requests"
	if links {
		hint = "click an id to open its trace"
	}
	p.section("Traces", hint)
	var failed []models.Exemplar
	shown := 0
	for _, ex := range r.Exemplars {
		if ex.Kind == models.ExemplarFailed {
			failed = append(failed, ex)
			continue
		}
		if shown < exemplarsShown {
			p.exemplar(ex, tmpl, links)
			shown++
		}
	}
	if len(failed) > 0 {
		p.line("  %s", p.s.dim(fmt.Sprintf("failed (%d kept):", len(failed))))
		for i, ex := range failed {
			if i == 3 {
				break
			}
			p.exemplar(ex, tmpl, links)
		}
	}
	switch {
	case tmpl != "" && !links:
		p.line("  %s", p.s.dim("open: "+tmpl))
	case tmpl == "":
		p.line("  %s", p.s.dim("--trace-url 'https://<tracing UI>/trace/{trace_id}' turns these into links"))
	}
}

func (p *printer) exemplar(ex models.Exemplar, tmpl string, links bool) {
	id := ex.TraceID
	if links {
		id = osc8(loadtest.TraceLink(tmpl, ex.TraceID), id)
	}
	what := exemplarStatus(ex)
	if ex.Step != "" {
		what += " · " + ex.Step
	}
	what += fmt.Sprintf(" · at %.1fs", ex.T)
	p.line("  %s  %s  %s", padLeft(fmtMs(ex.LatencyMs), 9), id, p.s.dim(what))
}

func exemplarStatus(ex models.Exemplar) string {
	switch {
	case ex.Error != "":
		return ex.Error
	case ex.Status > 0:
		return fmt.Sprint(ex.Status)
	case ex.Status == 0:
		return "no response"
	}
	return "ok"
}

// osc8 wraps text in an OSC 8 hyperlink to url.
func osc8(url, text string) string {
	return "\x1b]8;;" + url + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}

// hyperlinks reports whether the terminal is likely to show OSC 8 links
// (terminals that do not, mostly ignore them; BRENCH_HYPERLINKS=0 turns
// them off, =1 on).
func hyperlinks() bool {
	switch os.Getenv("BRENCH_HYPERLINKS") {
	case "0", "false", "off":
		return false
	case "1", "true", "on":
		return true
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	// Windows Terminal, VS Code, iTerm2, WezTerm, kitty, GNOME (VTE),
	// Konsole, foot, Alacritty (0.11+) and Ghostty show them.
	for _, k := range []string{"WT_SESSION", "VTE_VERSION", "KONSOLE_VERSION", "WEZTERM_EXECUTABLE", "KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "ALACRITTY_WINDOW_ID"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	switch os.Getenv("TERM_PROGRAM") {
	case "vscode", "iTerm.app", "WezTerm", "ghostty", "Hyper", "Tabby":
		return true
	}
	return strings.HasPrefix(os.Getenv("TERM"), "xterm-kitty") || os.Getenv("TERM") == "foot"
}

// arrivalText names a non-uniform arrival process for the report header.
func arrivalText(cfg models.TestConfig) string {
	a, err := loadtest.ParseArrival(cfg.Arrival)
	switch {
	case err != nil || a == "":
		return ""
	case a == models.ArrivalPoisson:
		if cfg.ArrivalSeed != 0 {
			return fmt.Sprintf("poisson arrivals (seed %d)", cfg.ArrivalSeed)
		}
		return "poisson arrivals"
	}
	n := strings.TrimPrefix(a, models.ArrivalBurst+":")
	return "arrivals in bursts of " + n
}
