package types_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func requirementModule(t *testing.T, source string) *ast.Module {
	t.Helper()
	f, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "request.gt"
	return &ast.Module{Path: f.Package, Name: f.Package, Files: []*ast.File{f}}
}

func TestCheckRequirementsNotExecutable(t *testing.T) {
	// Contradictory, but well typed: neither the implicit nor the written
	// proof is a reason to reject the input during type checking.
	file := requirementModule(t, `package p
synth func choose(x Bool) Bool
law always(x Bool) { choose(x) } proof { refl }
law never(x Bool) { !choose(x) }`).Files[0]
	loaded, err := modules.LoadStandalone(file)
	if err != nil {
		t.Fatal(err)
	}
	r, err := types.CheckRequirements(loaded)
	if err != nil {
		t.Fatal(err)
	}
	entry := r.Entry()
	for _, f := range []*ast.File{entry, file} {
		if fn := f.Decls[0].(*ast.FuncDecl); fn.Body != nil || fn.Extern != nil {
			t.Fatal("type checking supplied an implementation")
		}
	}
	fn := entry.Decls[1].(*ast.LawDecl).LHS.(*ast.Call).Fn
	if a := types.AnnOf(fn); a.Ref != types.RefFunc || r.TypeString(a.Type, entry.Name) != "func(Bool) Bool" {
		t.Fatalf("unresolved target annotation: %+v", a)
	}
	if p, err := types.Check(loaded); p != nil || err == nil {
		t.Fatalf("ordinary Check accepted a request: %v", err)
	}

	// A defined type with Program's underlying representation, an embedded
	// Program, or an exported accessor would all defeat the API boundary.
	typ, program := reflect.TypeOf(r), reflect.TypeFor[*types.Program]()
	if typ.ConvertibleTo(program) {
		t.Fatal("requirements can be converted to an executable program")
	}
	for _, field := range reflect.VisibleFields(typ.Elem()) {
		if field.IsExported() && (field.Type == program || field.Type == program.Elem()) {
			t.Fatalf("%s exposes an executable program", field.Name)
		}
	}
	for i := range typ.NumMethod() {
		method := typ.Method(i)
		for j := range method.Type.NumOut() {
			if out := method.Type.Out(j); out == program || out == program.Elem() {
				t.Fatalf("%s exposes an executable program", method.Name)
			}
		}
	}
}

func TestCheckRejectsSynthesisAST(t *testing.T) {
	for _, decl := range []string{
		"synth func f(x Bool) Bool",
		"synth any func f(x Bool) Bool",
		"spec f(x Bool) Bool { result }",
		"invariant ok(x Bool) { x }",
		"rules f(x Bool) { yes: x => true }",
	} {
		m := requirementModule(t, "package p\n"+decl)
		for _, path := range []string{"p", ""} {
			m.Path = path
			p, err := types.Check([]*ast.Module{m})
			var e *types.Error
			if p != nil || !errors.As(err, &e) || e.File != "request.gt" || e.Pos != m.Files[0].Decls[0].GetPos() {
				t.Errorf("%s (path %q): expected positioned rejection, got %v", decl, path, err)
			}
		}
	}
	m := requirementModule(t, "package p\nfunc spec() Bool { true }")
	body := m.Files[0].Decls[0].(*ast.FuncDecl).Body
	for _, decl := range []string{"synth func f() Bool", "spec f() Bool { result }"} {
		local := requirementModule(t, "package p\n"+decl).Files[0].Decls[0]
		body.Stmts = []ast.Stmt{local.(ast.Stmt)}
		if p, err := types.Check([]*ast.Module{m}); p != nil || err == nil {
			t.Errorf("accepted local %s", decl)
		}
	}
}

func TestCheckRequirementsEntry(t *testing.T) {
	dep := requirementModule(t, "package dep\nsynth func bad() Bool")
	entry := requirementModule(t, "package p\nsynth func f() Bool")
	many := requirementModule(t, "package p\nfunc helper() Bool { true }")
	many.Files = append(many.Files, entry.Files[0])
	for _, input := range [][]*ast.Module{nil, {many}, {dep, entry}} {
		if r, err := types.CheckRequirements(input); r != nil || err == nil {
			t.Errorf("accepted invalid module boundary: %v", input)
		}
	}
}

func TestCheckRequirementsDiagnostics(t *testing.T) {
	const sig = "synth func f(x Bool) Bool\n"
	for _, tc := range []struct{ source, want string }{
		{`extern func f(x Bool) Bool = "p".F`, "exactly one"},
		{sig + "synth func g() Bool", "exactly one"},
		{"synth func f[A](x A) A", "monomorphic"},
		{"synth func f(x Int, x Bool) Bool", "duplicate parameter x"},
		{"synth func f(ext_x Int) Bool", "uses reserved prefix"},
		{"synth func f(x Int) Missing", "unknown type Missing"},
		{sig + "func helper() Int { f(true) }", "expected Int, got Bool"},
		{sig + "law p(x Int) { f(x) }", "expected Bool, got Int"},
		{sig + "law p(x Int) requires x { f(true) }", "expected Bool, got Int"},
		{sig + "law p(x Int) { f(true) } proof { if x { refl } else { refl } }", "expected Bool, got Int"},
	} {
		src := "package p\n" + tc.source
		r, err := types.CheckRequirements([]*ast.Module{requirementModule(t, src)})
		var e *types.Error
		if r != nil || !errors.As(err, &e) || !strings.Contains(e.Msg, tc.want) || e.File != "request.gt" {
			t.Errorf("%s: got %v, want %s", tc.source, err, tc.want)
		} else if tc.want == "duplicate parameter x" && e.Pos != indexPos(src, "x Bool", 0) {
			t.Errorf("duplicate binder reported at %s", e.Pos)
		}
	}
}

func TestCheckRequirementsIndex(t *testing.T) {
	for _, tc := range []struct{ prefix, name string }{{"", "spec"}, {"synth func ", "synth"}, {"synth any func ", "any"}} {
		// A local binder may even spell the generated clause name. Both
		// clauses belong to the spec binder, not to the explicit signature.
		sig := tc.name + "(_specClause1 Bool) Bool"
		src := "package p\n"
		if tc.prefix != "" {
			src += tc.prefix + sig + "\n"
		}
		src += "spec " + sig + " {\n  _specClause1 => result\n  !_specClause1 => !result\n}"
		m := requirementModule(t, src)
		f := m.Files[0]
		spec := f.Decls[len(f.Decls)-1].(*parser.SpecDecl)
		target := &spec.FuncDecl
		switch d := f.Decls[0].(type) {
		case *ast.FuncDecl:
			target = d
		case *parser.AnyDecl:
			target = d.FuncDecl
		}
		f.Decls = []ast.Decl{target}
		params := append(spec.Params, ast.Param{Name: "result", Type: spec.Ret})
		for i, clause := range spec.Clauses {
			f.Decls = append(f.Decls, &ast.LawDecl{
				Pos: clause.Pos, End: clause.End, Name: fmt.Sprintf("_specClause%d", i+1), Params: params,
				Requires: clause.Guard, Predicate: true, LHS: clause.Predicate, RHS: &ast.BoolLit{Value: true},
			})
		}
		r, err := types.CheckRequirements([]*ast.Module{m})
		if err != nil {
			t.Fatal(err)
		}
		index := r.PositionIndex()
		symbols := index.Symbols(f.Name)
		if len(symbols) != 1 || symbols[0].NamePos != indexPos(src, sig, 0) || symbols[0].Name != tc.name {
			t.Fatalf("%s: expected only the written target, got %+v", src, symbols)
		}
		binder := index.At(f.Name, spec.Params[0].Pos)
		if binder == nil || binder.Definition == nil || binder.Definition.NamePos != spec.Params[0].Pos {
			t.Fatalf("missing spec binder: %+v", binder)
		}
		for _, prefix := range []string{"", "!"} {
			line := "  " + prefix + "_specClause1 => " + prefix
			use := index.At(f.Name, indexPos(src, line, 2+len(prefix)))
			result := index.At(f.Name, indexPos(src, line, len(line)))
			if use == nil || use.Definition != binder.Definition || result == nil || result.Type != types.Bool || result.Definition != nil {
				t.Errorf("%s: input=%+v result=%+v", line, use, result)
			}
		}
	}
}
