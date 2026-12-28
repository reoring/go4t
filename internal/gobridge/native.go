package gobridge

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/types"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/verify"
)

const NativeTestName = "TestGo4tNativeRaw"

// NativeTest builds only a test, not another implementation of either decision.
// The returned reference name replaces just the declaration's identifier in the
// original file. All imports, helpers and other declarations stay in that file.
func NativeTest(p *native.Plan, domain native.Domain, c native.Candidate, input, output string) (test []byte, reference string, err error) {
	g := generator{used: make(map[string]bool)}
	scope := p.Ref.Package.Scope()
	for _, name := range scope.Names() {
		g.used[name] = true
	}
	for i := range scope.NumChildren() {
		for _, name := range scope.Child(i).Names() {
			g.used[name] = true
		}
	}
	for _, name := range c.Cores {
		g.used[name] = true
	}
	for alias := range p.Imports {
		g.used[alias] = true
	}
	for alias := range p.ProbeImports {
		g.used[alias] = true
	}
	probe := len(p.Projection) != 0
	reference = g.fresh("RawReference")
	from := g.fresh("RawUpstream")
	b := &g.code
	fmt.Fprintf(b, "//go:build go1.22\n\npackage %s\n", p.Ref.Package.Name())
	b.WriteString(`import (
	_go4tJSON "encoding/json"
	_go4tOS "os"
	_go4tTest "testing"
	_go4tUTF8 "unicode/utf8"
`)
	aliases, err := nativeImports(p)
	if err != nil {
		return nil, "", err
	}
	for _, alias := range aliases {
		path := p.Imports[alias]
		if path == "" {
			path = p.ProbeImports[alias]
		}
		fmt.Fprintf(b, "%s %q\n", alias, path)
	}
	b.WriteString(`)

func _go4tValues[T any](data _go4tJSON.RawMessage) []T {
	var v []T
	if err := _go4tJSON.Unmarshal(data, &v); err != nil { panic(err) }
	return v
}

func _go4tString(s string) any {
	if !_go4tUTF8.ValidString(s) { return map[string][]byte{"$bytes": []byte(s)} }
	return s
}
`)
	// Decode exactly once per axis into builtins, so even methods added in
	// _test.go cannot reinterpret the declared values. Infer the destination
	// type (possibly private or from another file's import) from its address.
	kinds := make([]string, len(domain.Axes))
	record, _ := p.Ref.Input.Underlying().(*types.Struct)
	for i := range kinds {
		t := p.Ref.Input
		if record != nil {
			t = record.Field(i).Type()
		}
		kind := types.Typ[t.Underlying().(*types.Basic).Kind()].Name()
		kinds[i] = kind
		if !slices.Contains(kinds[:i], kind) {
			fmt.Fprintf(b, "func _go4tSet%[1]s[T ~%[1]s](dst *T, value %[1]s) { *dst = T(value) }\n", kind)
		}
	}
	rowType := func(s native.Stage) string {
		if probe {
			return "_go4tRow"
		}
		return fmt.Sprintf("[%d]bool", len(s.Axes))
	}
	// Keep projection expressions in their own scope: harness locals must
	// not shadow package constants or aliases used by the bindings.
	for i, stage := range p.Stages {
		fmt.Fprintf(b, "func _go4tRow%d(x %s", i, p.InputType)
		if i != 0 {
			fmt.Fprintf(b, ", %s bool", from)
		}
		row := rowType(stage)
		fmt.Fprintf(b, ") %s { return %s{\n", row, row)
		for j, fact := range stage.Facts {
			expr := fact.Text
			if fact.From {
				expr = from
			} else if expr == "" {
				expr = "x." + stage.Axes[j]
			}
			fmt.Fprintf(b, "bool(%s),\n", expr)
		}
		b.WriteString("} }\n")
	}
	if probe {
		if err := projectionHelpers(b, p, c); err != nil {
			return nil, "", err
		}
	}
	fmt.Fprintf(b, `func %s(_t *_go4tTest.T) {
	var _candidate func(%s) %s = %s
	var x %s
	_data, _err := _go4tOS.ReadFile(%q)
	if _err != nil { _t.Fatal(_err) }
	var _axes []struct{ Values _go4tJSON.RawMessage }
	if err := _go4tJSON.Unmarshal(_data, &_axes); err != nil { _t.Fatal(err) }
	var _result struct {
		Verdict string "json:\"verdict\""
		Checked uint64 "json:\"checked\""
		Covered map[string]uint64 "json:\"covered\""
		Facts map[string]map[string]bool "json:\"facts,omitempty\""
		Inputs []any "json:\"inputs,omitempty\""
		Want any "json:\"want,omitempty\""
		Got any "json:\"got,omitempty\""
`, NativeTestName, p.InputType, p.OutputType, p.Ref.Name, p.InputType, input)
	if probe {
		b.WriteString(`Projection []_go4tClaim "json:\"projection\""` + "\n")
	}
	b.WriteString("}\n")
	for i, stage := range p.Stages {
		fmt.Fprintf(b, "_seen%d := make(map[%s]struct{})\n", i, rowType(stage))
	}
	b.WriteString("_save := func() {\n_result.Covered = map[string]uint64{\n")
	for i, stage := range p.Stages {
		fmt.Fprintf(b, "%q: uint64(len(_seen%d)),\n", stage.Alias, i)
	}
	b.WriteString("}\n")
	if probe {
		fmt.Fprintf(b, `for i := range _result.Projection {
			r := &_result.Projection[i]
			if r.Verdict == "" {
				if r.Checked == %d { r.Verdict = %q } else { r.Verdict = %q }
			}
		}
`, domain.Expected, verify.Exhaustive, verify.Bounded)
	}
	// Append so that running the test twice cannot replace the first report.
	fmt.Fprintf(b, `f, err := _go4tOS.OpenFile(%q, _go4tOS.O_WRONLY|_go4tOS.O_APPEND|_go4tOS.O_CREATE, 0600)
		if err != nil { _t.Fatal(err) }
		if err := _go4tJSON.NewEncoder(f).Encode(_result); err != nil { _t.Fatal(err) }
		if err := f.Close(); err != nil { _t.Fatal(err) }
	}
`, output)
	for i, kind := range kinds {
		fmt.Fprintf(b, "_values%d := _go4tValues[%s](_axes[%d].Values)\n", i, kind, i)
	}
	if probe {
		projectionSetup(b, p, domain, kinds)
	}
	// The last axis varies fastest. Reuse the same value slot, but pass a
	// copy by value to each decision, before computing any stage projections.
	for i, axis := range domain.Axes {
		fmt.Fprintf(b, "for _, _value := range _values%d {\n_go4tSet%s(&%s, _value)\n", i, kinds[i], axis.Path)
	}
	fmt.Fprintf(b, "_want, _got := %s(x), _candidate(x)\n_result.Checked++\n", reference)
	if probe {
		b.WriteString("_rows := _go4tInspect(x, _got)\n")
	}
	for i := range p.Stages {
		if probe {
			fmt.Fprintf(b, "_row%d := _rows[%d]\n", i, i)
		} else {
			nativeRow(b, p, c, i)
		}
		fmt.Fprintf(b, "_seen%d[_row%d] = struct{}{}\n", i, i)
	}
	if probe {
		fmt.Fprintf(b, projectionStep, verify.Counterexample)
	}
	fmt.Fprintf(b, "if _want != _got {\n_result.Verdict = %q\n", verify.Counterexample)
	fmt.Fprintf(b, "_result.Inputs = []any{%s}\n", nativeWitness(p.Ref.Input, "x"))
	fmt.Fprintf(b, "_result.Want = %s\n_result.Got = %s\n", nativeWitness(p.Ref.Output, "_want"), nativeWitness(p.Ref.Output, "_got"))
	b.WriteString("_result.Facts = map[string]map[string]bool{\n")
	for i, stage := range p.Stages {
		fmt.Fprintf(b, "%q: {\n", stage.Alias)
		for j, name := range stage.Axes {
			fmt.Fprintf(b, "%q: _row%d[%d],\n", name, i, j)
		}
		b.WriteString("},\n")
	}
	b.WriteString("}\n_save()\nreturn\n}\n")
	for range domain.Axes {
		b.WriteString("}\n")
	}
	fmt.Fprintf(b, "_result.Verdict = %q\n_save()\n}\n", verify.Exhaustive)
	return []byte(b.String()), reference, nil
}

func nativeRow(b *strings.Builder, p *native.Plan, c native.Candidate, i int) {
	fmt.Fprintf(b, "_row%d := _go4tRow%d(x", i, i)
	if i != 0 {
		fmt.Fprintf(b, ", %s(", c.Cores[i-1])
		for j := range p.Stages[i-1].Axes {
			fmt.Fprintf(b, "_row%d[%d],", i-1, j)
		}
		b.WriteString(")")
	}
	b.WriteString(")\n")
}

// An alias used only in a yield belongs in the candidate, not in the test.
func nativeImports(p *native.Plan) ([]string, error) {
	var aliases []string
	if len(p.Imports) == 0 && len(p.ProbeImports) == 0 {
		return nil, nil
	}
	for alias := range p.ProbeImports {
		aliases = append(aliases, alias)
	}
	visit := func(text string) error {
		expr, err := parser.ParseExpr(text)
		if err != nil {
			return err
		}
		ast.Inspect(expr, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && p.Imports[id.Name] != "" {
					aliases = append(aliases, id.Name)
				}
			}
			return true
		})
		return nil
	}
	for _, t := range []string{p.InputType, p.OutputType} {
		if err := visit(t); err != nil {
			return nil, err
		}
	}
	for _, stage := range p.Stages {
		for _, f := range stage.Facts {
			if !f.From && f.Text != "" {
				if err := visit(f.Text); err != nil {
					return nil, err
				}
			}
		}
	}
	slices.Sort(aliases)
	return slices.Compact(aliases), nil
}

// Encode fields explicitly: ordinary JSON struct encoding omits private
// fields, honors tags and can call methods on named scalar types.
func nativeWitness(t types.Type, path string) string {
	if st, ok := t.Underlying().(*types.Struct); ok {
		var b strings.Builder
		b.WriteString("map[string]any{")
		for i := range st.NumFields() {
			f := st.Field(i)
			fmt.Fprintf(&b, "%q: %s,", f.Name(), nativeWitness(f.Type(), path+"."+f.Name()))
		}
		b.WriteByte('}')
		return b.String()
	}
	base := t.Underlying().(*types.Basic)
	if base.Kind() == types.String {
		return "_go4tString(string(" + path + "))"
	}
	return types.Typ[base.Kind()].Name() + "(" + path + ")"
}
