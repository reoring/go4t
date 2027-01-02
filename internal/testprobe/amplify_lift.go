package testprobe

import (
	"bytes"
	_ "embed"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed amplify.gotmpl
var ampRuntime string

type ampDecl struct {
	path string
	data []byte
	file *token.File
	fn   *ast.FuncDecl
}

func (d ampDecl) text(n ast.Node) []byte {
	return d.data[d.file.Offset(n.Pos()):d.file.Offset(n.End())]
}

func (p *ampPlan) declarations(pkg Package) (source, harness ampDecl, err error) {
	set := token.NewFileSet()
	for _, path := range pkg.Files {
		data, err := os.ReadFile(path)
		if err != nil {
			return source, harness, err
		}
		file, err := parser.ParseFile(set, path, data, parser.SkipObjectResolution)
		if err != nil || file.Name.Name != pkg.Name {
			return source, harness, fmt.Errorf("amplify: invalid internal test source")
		}
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok || f.Recv != nil {
				continue
			}
			var dest *ampDecl
			switch f.Name.Name {
			case p.source:
				dest = &source
			case p.harness:
				dest = &harness
			default:
				continue
			}
			if dest.fn != nil || f.Body == nil {
				return source, harness, fmt.Errorf("amplify: ambiguous or undefined source or harness")
			}
			*dest = ampDecl{path, data, set.File(f.Pos()), f}
		}
	}
	if source.fn == nil || harness.fn == nil {
		return source, harness, fmt.Errorf("amplify: missing source or harness")
	}
	typ := source.fn.Type
	if typ.TypeParams != nil || typ.Results != nil || typ.Params.NumFields() != 1 || len(typ.Params.List[0].Names) != 1 || typ.Params.List[0].Names[0].Name == "_" {
		return source, harness, fmt.Errorf("amplify: expected a test with a named *testing.T parameter")
	}
	return source, harness, nil
}

func ampSelector(x ast.Expr) string {
	switch e := ast.Unparen(x).(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return ampSelector(e.X) + "." + e.Sel.Name
	}
	return ""
}

// A nested or multi-value assignment cannot delimit the replay. Count nested
// matches too, so the user cannot accidentally select one of two anchors.
func ampAssignment(body *ast.BlockStmt, name string, op token.Token) *ast.AssignStmt {
	var match *ast.AssignStmt
	n := 0
	ast.Inspect(body, func(node ast.Node) bool {
		if a, ok := node.(*ast.AssignStmt); ok && a.Tok == op {
			for _, lhs := range a.Lhs {
				if ampSelector(lhs) == name {
					match = a
					n++
				}
			}
		}
		return true
	})
	if n != 1 || len(match.Lhs) != 1 || !slices.Contains(body.List, ast.Stmt(match)) {
		return nil
	}
	return match
}

func ampCalls(n ast.Node, name string) []*ast.CallExpr {
	var calls []*ast.CallExpr
	ast.Inspect(n, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			switch f := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				if f.Name == name {
					calls = append(calls, call)
				}
			case *ast.SelectorExpr:
				if f.Sel.Name == name {
					calls = append(calls, call)
				}
			}
		}
		return true
	})
	return calls
}

// Only lift an eagerly evaluated call, including the common assertion wrapper
// and if-init forms. Finding a selector in an unevaluated branch isn't evidence.
func ampEager(stmt ast.Stmt, call *ast.CallExpr) bool {
	var expr ast.Expr
	switch s := stmt.(type) {
	case *ast.IfStmt:
		return ampEager(s.Init, call)
	case *ast.AssignStmt:
		if len(s.Rhs) != 1 {
			return false
		}
		expr = s.Rhs[0]
	case *ast.ExprStmt:
		expr = s.X
	default:
		return false
	}
	outer, ok := ast.Unparen(expr).(*ast.CallExpr)
	return ok && (outer == call || slices.Contains(outer.Args, ast.Expr(call)))
}

func (p *ampPlan) boundary(body *ast.BlockStmt) (*ast.AssignStmt, ast.Stmt, error) {
	cut := ampAssignment(body, p.cut, token.ASSIGN)
	if cut == nil {
		return nil, nil, fmt.Errorf("amplify: missing or ambiguous cut assignment")
	}
	var before, after ast.Stmt
	for _, stmt := range body.List {
		calls := ampCalls(stmt, p.invoke)
		if len(calls) == 0 {
			continue
		}
		slot := &before
		if stmt.Pos() > cut.Pos() {
			slot = &after
		}
		if stmt == cut || *slot != nil || len(calls) != 1 || !ampEager(stmt, calls[0]) {
			return nil, nil, fmt.Errorf("amplify: ambiguous or conditional action")
		}
		*slot = stmt
	}
	if before == nil || after == nil {
		return nil, nil, fmt.Errorf("amplify: expected one action on each side of cut")
	}
	var a, b bytes.Buffer
	set := token.NewFileSet()
	if format.Node(&a, set, before) != nil || format.Node(&b, set, after) != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
		return nil, nil, fmt.Errorf("amplify: action statements differ across cut")
	}
	return cut, after, nil
}

func (p *ampPlan) overlay(pkg Package) (map[string][]byte, error) {
	src, harness, err := p.declarations(pkg)
	if err != nil {
		return nil, err
	}
	cut, action, err := p.boundary(src.fn.Body)
	if err != nil {
		return nil, err
	}
	hook := ampAssignment(harness.fn.Body, p.hooks, token.DEFINE)
	if hook == nil || len(hook.Rhs) != 1 {
		return nil, fmt.Errorf("amplify: missing or ambiguous hook declaration")
	}
	runtime := filepath.Join(pkg.Dir, "go4t_amplify_test.go")
	if _, err := os.Lstat(runtime); !os.IsNotExist(err) {
		return nil, fmt.Errorf("amplify: overlay path unavailable")
	}
	out := map[string][]byte{runtime: []byte("package " + pkg.Name + "\n" + ampRuntime)}
	// Keep both additions in their original files' import scopes, even when
	// the test and harness use different aliases or share a source file.
	init := hook.Rhs[0]
	var patched bytes.Buffer
	patched.Write(harness.data[:harness.file.Offset(init.Pos())])
	fmt.Fprintf(&patched, "go4tAmplifyTrack[%s](%s)", p.object, harness.text(init))
	patched.Write(harness.data[harness.file.Offset(init.End()):])
	param := src.fn.Type.Params.List[0]
	test := &patched
	if src.path != harness.path {
		out[harness.path] = patched.Bytes()
		test = new(bytes.Buffer)
		test.Write(src.data)
	}
	fmt.Fprintf(test, "\nfunc TestGo4tAmplify(%s) {\ngo4tAmplifyRun(%s, []string{", src.text(param), param.Names[0].Name)
	for _, c := range p.cases {
		fmt.Fprintf(test, "%q,", c.name)
	}
	fmt.Fprintf(test, "}, func(%s, go4tAmpState *go4tAmplifySample, go4tAmpIndex int) {\ngo4tAmpTest := %s\n", src.text(param), param.Names[0].Name)
	test.Write(src.data[src.file.Offset(src.fn.Body.Lbrace)+1 : src.file.Offset(cut.Pos())])
	fmt.Fprintf(test, "\nif go4tAmpTest.Failed() || !go4tAmpState.load(ctx, %s, %s, %s) { return }\nswitch go4tAmpIndex {\n", p.client, p.target, p.peer)
	for i, c := range p.cases {
		fmt.Fprintf(test, "case %d: {\n%s\n}\n", i, strings.Join(c.body, "\n"))
	}
	test.WriteString("}\nif go4tAmpTest.Failed() || !go4tAmpState.start(ctx) { return }\ndefer go4tAmpState.stop()\n")
	test.Write(src.text(action))
	test.WriteString("\ngo4tAmpState.finish(ctx)\n})\n}\n")
	out[src.path] = test.Bytes()
	return out, nil
}
