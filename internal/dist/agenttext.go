package dist

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samanx10/brench/internal/loadtest"
	"github.com/samanx10/brench/internal/models"
)

// An agent is another machine: what it sends is held to the run it was
// given before the controller prints, exports or merges it. Check counts
// and data use (live with livechecks1, and in the final partial result)
// keep only the checks and data sources of the agent's own config, under
// the controller's names, with counts that cannot go below zero; free text
// (a data note, column names, an error) loses control characters, so an
// agent cannot move the cursor, recolour or rewrite the controller's
// terminal, and is cut to a bounded length.

// maxAgentText bounds one text field an agent sends.
const maxAgentText = 512

// maxAgentError bounds an agent's error message.
const maxAgentError = 4096

// maxAgentColumns bounds the column names of one data report.
const maxAgentColumns = 256

// agentText is s without control or invalid characters, at most n bytes
// (cut on a character boundary).
func agentText(s string, n int) string {
	clean := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	if len(clean) <= n {
		return clean
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(clean[cut]) {
		cut--
	}
	return clean[:cut]
}

// checkShape is what an agent may report for its config (loadtest.RunShape).
type checkShape struct {
	checks map[checkKey]int // index into names
	names  []models.CheckStat
	data   []models.DataReport
	steps  []string // the scenario's step names; empty for a single URL
}

type checkKey struct{ step, name string }

// newCheckShape is the shape of c; empty (nothing accepted) when c does not
// prepare, which a validated config always does.
func newCheckShape(c models.TestConfig) *checkShape {
	sh, err := loadtest.RunShape(c)
	if err != nil {
		return &checkShape{steps: []string{}}
	}
	s := &checkShape{checks: make(map[checkKey]int, len(sh.Checks)), names: sh.Checks, data: sh.Data, steps: sh.Steps}
	if s.steps == nil {
		s.steps = []string{}
	}
	for i, k := range sh.Checks {
		if _, ok := s.checks[checkKey{k.Step, k.Name}]; !ok {
			s.checks[checkKey{k.Step, k.Name}] = i
		}
	}
	return s
}

// holdChecks keeps the entries of in that name one of the config's checks
// (each once, in the config's order), with negative counts as zero. nil
// stays nil (a progress without checks keeps the last ones).
func (s *checkShape) holdChecks(in []models.CheckStat) []models.CheckStat {
	if in == nil || s == nil {
		return nil
	}
	out := make([]models.CheckStat, 0, min(len(in), len(s.names)))
	seen := make(map[int]bool, len(s.names))
	for _, c := range in {
		i, ok := s.checks[checkKey{c.Step, c.Name}]
		if !ok || seen[i] {
			continue
		}
		seen[i] = true
		k := s.names[i]
		out = append(out, models.CheckStat{Step: k.Step, Name: k.Name, Passes: max(c.Passes, 0), Fails: max(c.Fails, 0),
			Cut: min(max(c.Cut, 0), max(c.Fails, 0)), TemplateErrors: min(max(c.TemplateErrors, 0), max(c.Fails, 0))})
	}
	return out
}

// holdData keeps one report per data source of the config, by position:
// the step, source name and mode are the config's, counts cannot go below
// zero, the note and column names are agentText. Extra entries are
// dropped.
func (s *checkShape) holdData(in []models.DataReport) []models.DataReport {
	if in == nil || s == nil {
		return nil
	}
	out := make([]models.DataReport, 0, min(len(in), len(s.data)))
	for i, d := range in {
		if i >= len(s.data) {
			break
		}
		w := s.data[i]
		r := models.DataReport{Step: w.Step, Source: w.Source, Mode: w.Mode, Rows: max(d.Rows, 0), Used: max(d.Used, 0),
			Exhausted: d.Exhausted, Note: agentText(d.Note, maxAgentText)}
		for j, col := range d.Columns {
			if j >= maxAgentColumns {
				break
			}
			r.Columns = append(r.Columns, agentText(col, maxAgentText))
		}
		out = append(out, r)
	}
	return out
}

// maxAgentKinds bounds the distinct error kinds (and status codes) one
// agent's progress or result may hold, run-wide and per step: they become
// report rows and metric label values. Kinds past the bound count under
// agentOtherKinds (which is one of the 64), like the engine's own bound.
const maxAgentKinds = 64

// agentOtherKinds is where an agent's error kinds over the bound are
// counted.
const agentOtherKinds = "network error: other kinds (too many distinct errors)"

// maxAgentShort bounds short labels: a version, a phase, a status, an
// executor, a stream kind, OS and arch.
const maxAgentShort = 64

// holdErrors returns kinds with clean keys (agentText; two keys that clean
// to the same text are added together), counts at least zero, and at most
// maxAgentKinds keys, the rest summed under agentOtherKinds.
func holdErrors(kinds map[string]int64) map[string]int64 {
	if kinds == nil {
		return nil
	}
	keys := make([]string, 0, len(kinds))
	for k := range kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys) // which kinds keep their name does not depend on map order
	out := make(map[string]int64, min(len(kinds), maxAgentKinds))
	named := 0 // keys other than agentOtherKinds; one slot stays for it
	for _, k := range keys {
		n := max(kinds[k], 0)
		c := agentText(k, maxAgentText)
		if c == "" {
			c = agentOtherKinds
		}
		if _, ok := out[c]; !ok && c != agentOtherKinds {
			if named >= maxAgentKinds-1 {
				c = agentOtherKinds
			} else {
				named++
			}
		}
		out[c] += n
	}
	return out
}

// holdCodes keeps status codes 0-999 (HTTP statuses, gRPC codes, 0 for no
// status), at most maxAgentKinds of them, counts at least zero. Other keys
// are not a status: their counts are dropped.
func holdCodes(codes map[int]int64) map[int]int64 {
	if codes == nil {
		return nil
	}
	keys := make([]int, 0, len(codes))
	for k := range codes {
		if k >= 0 && k <= 999 {
			keys = append(keys, k)
		}
	}
	sort.Ints(keys)
	out := make(map[int]int64, min(len(keys), maxAgentKinds))
	for _, k := range keys {
		if len(out) >= maxAgentKinds {
			break
		}
		out[k] = max(codes[k], 0)
	}
	return out
}

// holdPhase keeps the engine phases an agent reports; anything else is "".
func holdPhase(p string) string {
	switch p {
	case "warmup", "measure":
		return p
	}
	return ""
}

// holdProgress cleans an agent's progress message in place, before the
// controller keeps it (checks and data: liveState.apply).
func holdProgress(p *Progress) {
	p.Phase = holdPhase(p.Phase)
	p.Errors = holdErrors(p.Errors)
	p.StatusCodes = holdCodes(p.StatusCodes)
	if p.Stream != nil {
		p.Stream.Kind = agentText(p.Stream.Kind, maxAgentShort)
	}
}

// holdPartial cleans an agent's result in place (checks and data with
// liveState.holdChecks/holdData): every text field is agentText, error
// kinds and status codes are bounded (holdErrors, holdCodes), steps are at
// most the config's (by position, under the controller's names when known)
// and samples at most the engine's own sample size.
func holdPartial(p *loadtest.Partial, shape *checkShape) {
	p.Status = agentText(p.Status, maxAgentShort)
	p.Error = agentText(p.Error, maxAgentError)
	p.Executor = agentText(p.Executor, maxAgentShort)
	p.Errors = holdErrors(p.Errors)
	p.StatusCodes = holdCodes(p.StatusCodes)
	if shape != nil && len(p.Steps) > len(shape.steps) {
		p.Steps = p.Steps[:len(shape.steps)]
	}
	for i := range p.Steps {
		st := &p.Steps[i]
		if shape != nil && i < len(shape.steps) {
			st.Name = shape.steps[i]
		} else {
			st.Name = agentText(st.Name, maxAgentText)
		}
		st.Errors = holdErrors(st.Errors)
		st.StatusCodes = holdCodes(st.StatusCodes)
	}
	if len(p.Samples) > loadtest.MaxSamples {
		p.Samples = p.Samples[:loadtest.MaxSamples]
	}
	for i := range p.Samples {
		p.Samples[i].Step = agentText(p.Samples[i].Step, maxAgentText)
		p.Samples[i].Error = agentText(p.Samples[i].Error, maxAgentText)
	}
	p.Exemplars = holdExemplars(p.Exemplars, shape)
	if p.Stream != nil {
		p.Stream.Kind = agentText(p.Stream.Kind, maxAgentShort)
	}
	if e := p.Environment; e != nil {
		env := *e // the agent's own copy, cleaned
		for _, f := range []*string{&env.BrenchVersion, &env.GoVersion, &env.OS, &env.Arch, &env.Protocol} {
			*f = agentText(*f, maxAgentShort)
		}
		env.Agents = nil // an agent describes itself only
		p.Environment = &env
	}
}

// maxAgentExemplars bounds an agent's exemplars: its slowest and failed.
const maxAgentExemplars = 2 * 10

// holdExemplars keeps well-formed exemplars: a trace id of 32 and a span
// id of 16 lowercase hex digits, a known kind, a step name of the config
// (else none), a clean error, a status from -1 (none) to 999.
func holdExemplars(in []models.Exemplar, shape *checkShape) []models.Exemplar {
	if len(in) == 0 {
		return nil
	}
	var out []models.Exemplar
	for _, ex := range in {
		if len(out) == maxAgentExemplars {
			break
		}
		if !isHex(ex.TraceID, 32) || !isHex(ex.SpanID, 16) || (ex.Kind != models.ExemplarSlowest && ex.Kind != models.ExemplarFailed) ||
			ex.Status < -1 || ex.Status > 999 || ex.LatencyMs < 0 {
			continue
		}
		if ex.Step != "" {
			known := false
			if shape != nil {
				for _, s := range shape.steps {
					known = known || s == ex.Step
				}
			}
			if !known {
				ex.Step = ""
			}
		}
		ex.Error = agentText(ex.Error, maxAgentText)
		out = append(out, ex)
	}
	return out
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
