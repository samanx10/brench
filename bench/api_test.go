package bench

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateAPI = flag.Bool("update", false, "rewrite testdata/api.txt with the current exported API")

// apiPackages are the packages under the semver promise (doc.go).
var apiPackages = []struct{ name, dir string }{
	{"bench", "."},
	{"bench/brenchtest", "brenchtest"},
}

// TestAPI keeps the exported API of bench and bench/brenchtest in step with
// testdata/api.txt, one line per exported name, field and method (types as
// written, parameter names left out). A line that disappears is a removed
// or changed name: that breaks the semver promise and needs a new major
// version. A new line is an addition: record it with
//
//	go test ./bench -run TestAPI -update
func TestAPI(t *testing.T) {
	var got []string
	for _, p := range apiPackages {
		lines, err := apiLines(p.name, p.dir)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, lines...)
	}
	golden := filepath.Join("testdata", "api.txt")
	if *updateAPI {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v: write it with go test ./bench -run TestAPI -update", err)
	}
	want := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	have := map[string]bool{}
	for _, l := range got {
		have[l] = true
	}
	had := map[string]bool{}
	for _, l := range want {
		had[l] = true
	}
	var removed, added []string
	for _, l := range want {
		if !have[l] {
			removed = append(removed, l)
		}
	}
	for _, l := range got {
		if !had[l] {
			added = append(added, l)
		}
	}
	if len(removed) > 0 {
		t.Errorf("exported API removed or changed (this breaks the semver promise in doc.go; keep the old form, add a new name instead):\n  %s", strings.Join(removed, "\n  "))
	}
	if len(added) > 0 {
		t.Errorf("exported API added; if that is meant, record it with go test ./bench -run TestAPI -update:\n  %s", strings.Join(added, "\n  "))
	}
}

// apiLines lists the exported API of the package in dir, sorted.
func apiLines(pkg, dir string) ([]string, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, 0)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	var out []string
	add := func(format string, a ...any) { out = append(out, "pkg "+pkg+", "+fmt.Sprintf(format, a...)) }
	expr := func(e ast.Expr) string {
		var b bytes.Buffer
		_ = printer.Fprint(&b, fset, e)
		return b.String()
	}
	{
		for _, f := range files {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					sig := strings.TrimPrefix(funcType(d.Type, expr), "func")
					if d.Recv == nil {
						add("func %s%s", d.Name.Name, sig)
						continue
					}
					recv := expr(d.Recv.List[0].Type)
					if !ast.IsExported(strings.TrimLeft(recv, "*")) {
						continue
					}
					add("method (%s) %s%s", recv, d.Name.Name, sig)
				case *ast.GenDecl:
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.TypeSpec:
							if !s.Name.IsExported() {
								continue
							}
							typeLines(s, expr, add)
						case *ast.ValueSpec:
							for i, n := range s.Names {
								if !n.IsExported() {
									continue
								}
								line := strings.ToLower(d.Tok.String()) + " " + n.Name
								if s.Type != nil {
									line += " " + expr(s.Type)
								}
								if d.Tok == token.CONST && i < len(s.Values) {
									line += " = " + expr(s.Values[i])
								}
								add("%s", line)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// typeLines lists a type and, for a struct or an interface, each exported
// field or method.
func typeLines(s *ast.TypeSpec, expr func(ast.Expr) string, add func(string, ...any)) {
	eq := " "
	if s.Assign.IsValid() {
		eq = " = "
	}
	switch t := s.Type.(type) {
	case *ast.StructType:
		add("type %s struct", s.Name.Name)
		for _, f := range t.Fields.List {
			typ := expr(f.Type)
			if len(f.Names) == 0 {
				if ast.IsExported(strings.TrimLeft(typ[strings.LastIndex(typ, ".")+1:], "*")) {
					add("type %s struct, embedded %s", s.Name.Name, typ)
				}
				continue
			}
			for _, n := range f.Names {
				if n.IsExported() {
					add("type %s struct, %s %s", s.Name.Name, n.Name, typ)
				}
			}
		}
	case *ast.InterfaceType:
		add("type %s interface", s.Name.Name)
		for _, m := range t.Methods.List {
			for _, n := range m.Names {
				if ft, ok := m.Type.(*ast.FuncType); ok {
					add("type %s interface, %s%s", s.Name.Name, n.Name, strings.TrimPrefix(funcType(ft, expr), "func"))
				}
			}
			if len(m.Names) == 0 {
				add("type %s interface, embedded %s", s.Name.Name, expr(m.Type))
			}
		}
	case *ast.FuncType:
		add("type %s%s%s", s.Name.Name, eq, funcType(t, expr))
	default:
		add("type %s%s%s", s.Name.Name, eq, expr(s.Type))
	}
}

// funcType prints a function type without parameter names.
func funcType(ft *ast.FuncType, expr func(ast.Expr) string) string {
	list := func(fl *ast.FieldList) []string {
		if fl == nil {
			return nil
		}
		var out []string
		for _, f := range fl.List {
			n := max(1, len(f.Names))
			for range n {
				out = append(out, expr(f.Type))
			}
		}
		return out
	}
	s := "func(" + strings.Join(list(ft.Params), ", ") + ")"
	switch res := list(ft.Results); len(res) {
	case 0:
	case 1:
		s += " " + res[0]
	default:
		s += " (" + strings.Join(res, ", ") + ")"
	}
	return s
}
