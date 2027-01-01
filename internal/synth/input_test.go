package synth

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func TestCheckInputKeepsOriginalRoles(t *testing.T) {
	const src = `package choice
synth any func pick(left Int, right Int) Int
spec pick(right Int, left Int) Int {
  right < left => result == left
  result == right || result == left
}
law _specClause1(x Int, y Int) { pick(y, x) >= x }
invariant checkBoth(a Int, b Int) requires a >= b requires b > 0 {
  pick(a, b) == a
} proof { auto }`
	f, err := parser.ParseSynth(src)
	if err != nil {
		t.Fatal(err)
	}
	before := string(format.File(f))
	in, err := CheckInput(f)
	if err != nil {
		t.Fatal(err)
	}
	if !in.ChooseAny || in.Target.Body != nil || in.Target.Params[0].Name != "left" || len(in.Conditions) != 4 {
		t.Fatalf("lost target or choice: %+v", in)
	}
	first := in.Conditions[0]
	if first.Clause != &f.Decls[1].(*parser.SpecDecl).Clauses[0] || first.Independent || first.Law.Params[0].Name != "right" || first.Law.Name == "_specClause1" {
		t.Fatalf("lost clause binding: %+v", first.Law)
	}
	if types.AnnOf(first.Law.Requires).Type != types.Bool || types.AnnOf(first.Law.LHS.(*ast.Binary).L).Type != types.Int {
		t.Fatal("guard and result did not typecheck in their original scope")
	}
	inv := in.Conditions[3]
	if !inv.Independent || len(inv.Law.RequiresClauses) != 2 || in.Conditions[2].Independent || in.Conditions[2].Clause != nil {
		t.Fatalf("role or precondition loss: %+v", in.Conditions)
	}
	if string(format.File(f)) != before {
		t.Fatal("checking destroyed the surface syntax")
	}
}

func TestClauseBinderIsNotADeclaration(t *testing.T) {
	f, err := parser.ParseSynth(`spec pick(_specClause1 Int) Int { result == _specClause1 }`)
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "choice.gt"
	in, err := CheckInput(f)
	if err != nil {
		t.Fatal(err)
	}
	symbols := in.PositionIndex().Symbols(f.Name)
	if len(symbols) != 1 || symbols[0].Name != "pick" {
		t.Fatalf("synthetic declarations in document outline: %+v", symbols)
	}
}

func TestInvariantNamedInvariant(t *testing.T) {
	f, err := parser.ParseSynth("spec f(x Int) Int { result == x }\ninvariant invariant(x Int) { f(x) == x }")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "invariant.gt"
	in, err := CheckInput(f)
	if err != nil {
		t.Fatal(err)
	}
	index := in.PositionIndex()
	pos := ast.Pos{Line: 2, Col: 11}
	got := index.At(f.Name, pos)
	if got == nil || got.Definition == nil || got.Definition.NamePos != pos || got.Definition.Name != "invariant" {
		t.Fatalf("wrong invariant selection: %+v", got)
	}
}

func TestCheckInputDoesNotSolve(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, src := range []string{
		`spec f(x Int) Int { x == 0 => result == 1; x == 0 => result == 2 }`,
		`spec f(resultA Int) Int { result >= resultA }`,
		`package p
synth func f(a Int, b Int) Int
law swap(x Int, y Int) { f(x, y) == f(y, x) } proof { absurd }`,
		groupedBits + `rules choose(o Bits) { when o.a { positive: o.b => true } }`,
	} {
		f, err := parser.ParseSynth(src)
		if err != nil {
			t.Fatal(err)
		}
		in, err := CheckInput(f)
		if err != nil || in.Target.Body != nil || len(in.Conditions) == 0 {
			t.Fatalf("analysis of %q performed more than type checking: %v", src, err)
		}
	}
}

func TestCheckInputRejections(t *testing.T) {
	const sig = "synth func f(a Int) Int\n"
	const law = "law equal(a Int) { f(a) == a }\n"
	for _, tt := range []struct{ decl, want string }{
		{`spec f(result Int) Int { result == 0 }`, "reserved"},
		{`spec f(x Int) Int { result > x => result == x }`, "guard"},
		{`spec f(x Int) Int { x == x }`, "refer to result"},
		{`spec f(x Int) Int { result == f(x) }`, "instead of a call"},
		{`spec f(x Int) Int { result == true }`, "type mismatch"},
		{`spec f(x Int) Int { x => result == x }`, "type mismatch"},
		{`spec f(x Int) Bool { result + 1 == x }`, "type mismatch"},
		{`spec f(x Int) Int { result == x }; spec f(y Int) Int { result == y }`, "duplicate spec"},
		{sig + `spec f(x Bool) Int { result == 0 }`, "argument 1"},
		{sig + `spec f(x Int) Bool { result }`, "result type"},
		{sig + `spec g(x Int) Int { result == x }`, "must match"},
		{sig + `spec f(x Int) Int { result == a }`, "unknown spec input a"},
		{sig + `invariant safe(a Int) { f(a) == a }`, "defining"},
		{sig + `rules f(x Int) { identity: true => x }`, "single finite record target"},
		{sig + law + `proof equal(x) { sample(1) }`, "sample"},
		{sig + law + `invariant safe(x Int) { f(x) == x }
proof equal(y) { rewrite safe(y) { refl } }`, "cannot rewrite"},
		{sig + `spec f(x Int) Int { result == x }
proof _specClause1(x, y) { refl }`, "has no law"},
		{sig + law + `spec f(x Int) Int { result == x }
proof equal(y) { rewrite _specClause1(y, y) { refl } }`, "unknown law"},
	} {
		f, err := parser.ParseSynth("package p\n" + tt.decl)
		if err != nil {
			t.Fatal(err)
		}
		in, err := CheckInput(f)
		if in != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: expected %q, got %v", tt.decl, tt.want, err)
		}
	}
}
