package loadtest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/samanx10/brench/internal/flagx"
	"github.com/samanx10/brench/internal/models"
)

// Template checks run once, before any request is sent. A typo in a
// template used to render as "<no value>" for the whole run (text/template's
// default for a missing map key), and an unclosed {{ was sent as written:
// both hit the wrong URL with nothing to say so. Now each is a plain error
// that names the place and the fix.

// looksLikeAction matches the start of something meant as a template
// action: {{ followed by a field (.Data.x), a variable, a keyword or one of
// brench's functions. JSON with literal braces ({{"a": 1}}) does not match.
var looksLikeAction = regexp.MustCompile(`\{\{-?\s*(\.|\$|(if|else|end|range|with|define|template|block|or|and|not|len|index|print|printf|println|eq|ne|lt|le|gt|ge|html|js|urlquery|slice|call|randInt|randString|uuid|randItem|fake|randAlpha|randHex|randFloat|upper|lower|relpath|timestamp|now|localNow|pathescape|queryescape|raw)\b)`)

// compileChecked is compileTemplate for a request's URL, a header or the
// body: text with {{ that does not parse is still sent as written (a JSON
// body may hold literal braces), unless it starts like a template action,
// which is almost always a typo such as a missing }}.
func compileChecked(where, s string) (*template.Template, error) {
	if !strings.Contains(s, "{{") {
		return nil, nil
	}
	t, err := template.New(where).Funcs(templateFuncs).Parse(s)
	if err == nil {
		if err := checkTimeArgs(t.Root); err != nil {
			return nil, fmt.Errorf("%s: %v", where, err)
		}
		return t, nil
	}
	if looksLikeAction.MatchString(s) {
		return nil, fmt.Errorf("%s has a template that does not parse (%s): close every {{ with }}, or write {{\"{{\"}} for literal braces", where, templateErrText(err))
	}
	return nil, nil
}

// templateErrText trims text/template's "template: name:1: " prefix.
func templateErrText(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); strings.HasPrefix(s, "template: ") && i >= 0 {
		// "template: url:1: unclosed action" -> "unclosed action"
		parts := strings.SplitN(s, ": ", 3)
		if len(parts) == 3 {
			s = parts[2]
		}
	}
	return s
}

// tmplRef is one {{.Data.x}} or {{.Vars.x}} a template uses.
type tmplRef struct {
	root, name string // "Data", "x"
	guarded    bool   // inside or/and/not or an if/with condition
}

// fieldRefs lists the .Data.X and .Vars.X fields node uses, guarded or not.
func fieldRefs(node parse.Node, guarded bool, out *[]tmplRef) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, c := range n.Nodes {
			fieldRefs(c, guarded, out)
		}
	case *parse.ActionNode:
		fieldRefs(n.Pipe, guarded, out)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		for _, c := range n.Cmds {
			fieldRefs(c, guarded, out)
		}
	case *parse.CommandNode:
		g := guarded
		if len(n.Args) > 0 {
			if id, ok := n.Args[0].(*parse.IdentifierNode); ok {
				switch id.Ident {
				case "or", "and", "not":
					g = true
				}
			}
		}
		for _, a := range n.Args {
			fieldRefs(a, g, out)
		}
	case *parse.FieldNode:
		if len(n.Ident) >= 2 && (n.Ident[0] == "Data" || n.Ident[0] == "Vars") {
			*out = append(*out, tmplRef{root: n.Ident[0], name: n.Ident[1], guarded: guarded})
		}
	case *parse.ChainNode:
		fieldRefs(n.Node, guarded, out)
	case *parse.IfNode:
		fieldRefs(n.Pipe, true, out)
		fieldRefs(n.List, guarded, out)
		fieldRefs(n.ElseList, guarded, out)
	case *parse.WithNode:
		fieldRefs(n.Pipe, true, out)
		fieldRefs(n.List, guarded, out)
		fieldRefs(n.ElseList, guarded, out)
	case *parse.RangeNode:
		fieldRefs(n.Pipe, guarded, out)
		fieldRefs(n.List, guarded, out)
		fieldRefs(n.ElseList, guarded, out)
	}
}

// labelledTemplates are a step's request templates with where they sit.
func (st *preparedStep) labelledTemplates() []struct {
	where string
	t     *template.Template
} {
	type lt = struct {
		where string
		t     *template.Template
	}
	var out []lt
	if st.urlTmpl != nil {
		out = append(out, lt{"the URL", st.urlTmpl})
	}
	keys := make([]string, 0, len(st.headerTmpls))
	for k := range st.headerTmpls {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, lt{"header " + k, st.headerTmpls[k]})
	}
	if st.hostTmpl != nil {
		out = append(out, lt{"header Host", st.hostTmpl})
	}
	if st.bodyTmpl != nil {
		out = append(out, lt{"the body", st.bodyTmpl})
	}
	for i := range st.checks {
		c := &st.checks[i]
		for _, x := range []struct {
			key string
			t   *template.Template
		}{{"contains", c.containsTmpl}, {"notContains", c.notTmpl}, {"equals", c.equalsTmpl}} {
			if x.t != nil {
				out = append(out, lt{fmt.Sprintf("check %q %s", c.name, x.key), x.t})
			}
		}
	}
	return out
}

// checkTemplateRefs refuses a {{.Data.x}} with no data or no column x, and
// a {{.Vars.x}} that no step extracts. A guarded use of .Vars ({{or
// .Vars.x "default"}}, {{if .Vars.x}}) is allowed to be unset.
func (p *plan) checkTemplateRefs() error {
	produced := map[string]bool{}
	var names []string
	for i := range p.steps {
		for _, x := range p.steps[i].extract {
			if !produced[x.name] {
				produced[x.name] = true
				names = append(names, x.name)
			}
		}
	}
	sort.Strings(names)
	for i := range p.steps {
		st := &p.steps[i]
		at := ""
		if p.scenario {
			at = fmt.Sprintf("scenario step %d (%s): ", i, st.name)
		}
		cols, label := p.stepColumns(st)
		for _, lt := range st.labelledTemplates() {
			var refs []tmplRef
			fieldRefs(lt.t.Root, false, &refs)
			for _, r := range refs {
				use := fmt.Sprintf("{{.%s.%s}}", r.root, r.name)
				switch r.root {
				case "Data":
					if cols == nil {
						return fmt.Errorf("%s%s in %s: this run has no test data, so it would send \"<no value>\": add --data FILE (data: in a config file) with a %q column", at, use, lt.where, r.name)
					}
					if !cols[r.name] {
						return fmt.Errorf("%s%s in %s: %s has no column %q (columns: %s)%s", at, use, lt.where, label, r.name, strings.Join(sortedKeys(cols), ", "), didYouMean("Data", r.name, sortedKeys(cols)))
					}
				case "Vars":
					if r.guarded {
						continue
					}
					if produced[r.name] {
						// A check runs after its own response's extract.
						if strings.HasPrefix(lt.where, "check ") && st.extracts(r.name) {
							continue
						}
						if err := p.checkVarOrder(i, r.name); err != nil {
							return fmt.Errorf("%s%s in %s: %v", at, use, lt.where, err)
						}
						continue
					}
					if len(names) == 0 {
						return fmt.Errorf("%s%s in %s: no step extracts %q, so it would send \"<no value>\": add an extract rule to an earlier scenario step (extract: {%s: \"json:...\"}), or give a default with {{or .Vars.%s \"value\"}}", at, use, lt.where, r.name, r.name, r.name)
					}
					return fmt.Errorf("%s%s in %s: no step extracts %q (extracted: %s)%s", at, use, lt.where, r.name, strings.Join(names, ", "), didYouMean("Vars", r.name, names))
				}
			}
		}
	}
	return nil
}

// checkVarOrder refuses a {{.Vars.name}} in step i that some step extracts
// but never before step i runs, so every request of step i would send
// "<no value>": in sequence mode an iteration starts with only the once
// steps' values and runs the steps in order; a once step sees only the
// values of the once steps before it; in weighted mode a step waits for a
// value another step extracts, but not for one only it extracts.
func (p *plan) checkVarOrder(i int, name string) error {
	extracts := func(j int) bool {
		for _, x := range p.steps[j].extract {
			if x.name == name {
				return true
			}
		}
		return false
	}
	label := func(j int) string { return fmt.Sprintf("step %d (%s)", j, p.steps[j].name) }
	if p.steps[i].once {
		for _, j := range p.once {
			if j == i {
				break
			}
			if extracts(j) {
				return nil
			}
		}
		for j := range p.steps {
			if j != i && extracts(j) {
				return fmt.Errorf("no earlier step extracts %q (%s does, but once steps run first, in order), so it would send \"<no value>\": extract it in an earlier once step, or drop once: true here", name, label(j))
			}
		}
		return fmt.Errorf("only this step extracts %q, after its request, so it would send \"<no value>\": extract it in an earlier step", name)
	}
	for _, j := range p.once {
		if extracts(j) {
			return nil
		}
	}
	later := -1
	for j := range p.steps {
		if j == i || p.steps[j].once || !extracts(j) {
			continue
		}
		if !p.sequence || j < i {
			return nil
		}
		if later < 0 {
			later = j
		}
	}
	if later >= 0 {
		return fmt.Errorf("no earlier step extracts %q (%s does, after this one; sequence mode starts each iteration with no values), so it would send \"<no value>\": move that step before this one, or mark it once: true", name, label(later))
	}
	return fmt.Errorf("only this step extracts %q, after its request, so it would send \"<no value>\": extract it in an earlier step", name)
}

// extracts reports whether the step extracts a value named name.
func (st *preparedStep) extracts(name string) bool {
	for _, x := range st.extract {
		if x.name == name {
			return true
		}
	}
	return false
}

// stepColumns is the set of {{.Data}} columns a step sees (the run's data
// and its own) and how to name where they come from; nil without data.
func (p *plan) stepColumns(st *preparedStep) (map[string]bool, string) {
	var cols map[string]bool
	var labels []string
	for _, d := range []*dataSource{p.data, st.data} {
		if d == nil {
			continue
		}
		if cols == nil {
			cols = map[string]bool{}
		}
		for _, c := range d.set.cols {
			cols[c] = true
		}
		labels = append(labels, d.set.name)
	}
	label := strings.Join(labels, " and ")
	if label == "" || label == "inline" {
		label = "the test data"
	}
	return cols, label
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func didYouMean(root, name string, known []string) string {
	s := flagx.Suggest(name, known)
	if len(s) == 0 {
		return ""
	}
	return fmt.Sprintf("; did you mean {{.%s.%s}}?", root, s[0])
}

// CheckTemplates prepares cfg's requests with the loaded data files and
// reports a template that would not render what was meant: one that does
// not parse, a {{.Data.x}} with no such column (or no data at all), or a
// {{.Vars.x}} no step extracts. brench run calls it before the run starts,
// so the mistake is a usage error rather than a run that sends "<no value>".
func CheckTemplates(cfg models.TestConfig, sets DataSets) error {
	if cfg.Protocol != "" && cfg.Protocol != models.ProtocolHTTP {
		cfg.URL, cfg.Body = "http://proto.invalid/", ""
	}
	_, err := newPlanData(cfg, sets)
	return err
}

// checkTimeArgs refuses a written-out fake kind brench does not know
// ({{fake "emial"}}) and a written-out offset that timestamp, now or
// localNow cannot read ({{timestamp "soon"}}): at run time the request
// would be sent with the template text instead.
func checkTimeArgs(node parse.Node) error {
	var err error
	var walk func(parse.Node)
	walk = func(node parse.Node) {
		if err != nil || node == nil {
			return
		}
		switch n := node.(type) {
		case *parse.ListNode:
			if n == nil {
				return
			}
			for _, c := range n.Nodes {
				walk(c)
			}
		case *parse.ActionNode:
			walk(n.Pipe)
		case *parse.PipeNode:
			if n == nil {
				return
			}
			for _, c := range n.Cmds {
				walk(c)
			}
		case *parse.CommandNode:
			if len(n.Args) > 0 {
				if id, ok := n.Args[0].(*parse.IdentifierNode); ok {
					first := -1
					switch id.Ident {
					case "timestamp":
						first = 1
					case "now", "localNow":
						first = 2
					}
					if id.Ident == "fake" && len(n.Args) == 2 {
						if sn, ok := n.Args[1].(*parse.StringNode); ok {
							if _, known := fakeKinds[sn.Text]; !known {
								err = fmt.Errorf("{{%s}}: %v", n.String(), fakeKindError(sn.Text))
								return
							}
						}
					}
					if first > 0 {
						var offs []string
						for _, a := range n.Args[min(first, len(n.Args)):] {
							if sn, ok := a.(*parse.StringNode); ok {
								offs = append(offs, sn.Text)
							}
						}
						if len(offs) > 0 {
							if _, e := timeOffset(offs); e != nil {
								err = fmt.Errorf("{{%s}}: %v", n.String(), e)
								return
							}
						}
					}
				}
			}
			for _, a := range n.Args {
				walk(a)
			}
		case *parse.IfNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.WithNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.RangeNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		}
	}
	walk(node)
	return err
}
