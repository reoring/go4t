package gobridge

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strings"

	"github.com/reoring/go4t/internal/native"
)

// NativeProbe keeps the wrapper's own import scope in a second test file.
// Only its receiver, name and direct core callees change. The unmodified file
// still supplies both the real candidate and every forwarded core call.
func NativeProbe(p *native.Plan, c native.Candidate) ([]byte, error) {
	if len(c.Cores) != len(p.Stages) {
		return nil, fmt.Errorf("native projection probe: expected one core per stage")
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "candidate.go", c.Source, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("native projection probe: %w", err)
	}
	var wrapper *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == p.Ref.Name {
			if wrapper != nil {
				return nil, fmt.Errorf("native projection probe: duplicate wrapper %s", p.Ref.Name)
			}
			wrapper = fn
		}
	}
	if wrapper == nil || wrapper.Body == nil {
		return nil, fmt.Errorf("native projection probe: missing wrapper %s", p.Ref.Name)
	}
	file.Decls = slices.DeleteFunc(file.Decls, func(d ast.Decl) bool {
		imp, ok := d.(*ast.GenDecl)
		return d != wrapper && (!ok || imp.Tok != token.IMPORT)
	})
	g := generator{used: make(map[string]bool)}
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			g.used[id.Name] = true
		}
		return true
	})
	receiver := g.fresh("Recorder")
	wrapper.Name = ast.NewIdent("run")
	wrapper.Recv = &ast.FieldList{List: []*ast.Field{{
		Names: []*ast.Ident{ast.NewIdent(receiver)}, Type: &ast.StarExpr{X: ast.NewIdent("_go4tProbe")},
	}}}
	calls := make([]int, len(c.Cores))
	ast.Inspect(wrapper.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
				if i := slices.Index(c.Cores, id.Name); i >= 0 {
					calls[i]++
					call.Fun = &ast.SelectorExpr{X: ast.NewIdent(receiver), Sel: ast.NewIdent(fmt.Sprintf("stage%d", i))}
				}
			}
		}
		return true
	})
	b := &g.code
	if err := format.Node(b, set, file); err != nil {
		return nil, fmt.Errorf("native projection probe: %w", err)
	}
	// A single comparable type lets claims on different stages share the
	// check loop. Trailing padding is always false and never a named axis.
	width := 0
	for i, s := range p.Stages {
		if calls[i] != 1 {
			return nil, fmt.Errorf("native projection probe: expected one call to %s, got %d", c.Cores[i], calls[i])
		}
		width = max(width, len(s.Axes))
		result := "string"
		if s.Result == "Bool" {
			result = "bool"
		}
		args := make([]string, len(s.Axes))
		for j := range args {
			args[j] = fmt.Sprintf("v%d", j)
		}
		values := strings.Join(args, ",")
		fmt.Fprintf(b, `
func (p *_go4tProbe) stage%d(%s bool) %s {
	if p.calls != %d { panic("native projection probe: unexpected core call order") }
	p.calls++
	p.rows[%d] = _go4tRow{%s}
	return %s(%s)
}
`, i, values, result, i, i, values, c.Cores[i], values)
	}
	fmt.Fprintf(b, "type _go4tRow [%d]bool\ntype _go4tProbe struct { calls int; rows [%d]_go4tRow }\n", width, len(p.Stages))
	return []byte(b.String()), nil
}
