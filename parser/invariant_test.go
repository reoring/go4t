package parser_test

import (
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

func TestSynthInvariantSurface(t *testing.T) {
	const source = `package invariant
// Independent claims, not equations for pick.
  invariant safe(v Seen)
  requires v.a
  requires !v.b
{ !pick(v) } proof
{ refl }
proof copy(other) { refl }
invariant copy(x Seen) { pick(x) == x.a }
law invariant(z Seen) { pick(z) == z.a }
`
	file, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	if file.Source != source || len(file.Comments) != 1 || len(file.Decls) != 5 {
		t.Fatalf("lost source or declarations: %+v", file)
	}
	inv := file.Decls[0].(*parser.InvariantDecl)
	if inv.Name != "safe" || inv.Pos != (ast.Pos{Line: 3, Col: 3}) || inv.End != (ast.Pos{Line: 6, Col: 13}) || !inv.Predicate || inv.LHS.(*ast.Unary).Op != "!" {
		t.Fatalf("invariant: %+v", inv.LawDecl)
	}
	if len(inv.RequiresClauses) != 2 || inv.RequiresClauses[0].(*ast.Field).Name != "a" || inv.RequiresClauses[1].(*ast.Unary).X.(*ast.Field).Name != "b" {
		t.Fatalf("changed requires clauses: %+v", inv.RequiresClauses)
	}
	inline := file.Decls[1].(*ast.ProofDecl)
	if !inline.Inline || inline.Implicit || inline.Name != inv.Name || len(inline.Params) != 1 || inline.Params[0].Name != "v" || inline.Pos.Line != 6 || inline.End.Line != 7 {
		t.Fatalf("inline proof lost its scope or span: %+v", inline)
	}
	separate := file.Decls[2].(*ast.ProofDecl)
	copy := file.Decls[3].(*parser.InvariantDecl)
	if separate.Inline || separate.Name != copy.Name || separate.Params[0].Name != "other" || copy.Predicate || copy.Params[0].Name != "x" || copy.RHS.(*ast.Field).Name != "a" {
		t.Fatalf("separate proof or equation changed: %+v, %+v", separate, copy.LawDecl)
	}
	if file.Decls[4].(*ast.LawDecl).Name != "invariant" {
		t.Fatal("law named invariant lost its role")
	}
}

func TestSynthInvariantIsContextual(t *testing.T) {
	const ordinary = `package invariant
func invariant(invariant Bool) Bool { invariant }
law same(x Bool) { invariant(x) == x }`
	for _, parse := range []func(string) (*ast.File, error){parser.Parse, parser.ParseSynth} {
		if _, err := parse(ordinary); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := parser.Parse("package p\ninvariant safe(v Seen) { pick(v) }"); f != nil || err == nil {
		t.Fatal("ordinary parse accepted an invariant declaration")
	}
	for _, bad := range []string{
		"invariant (v Seen) { pick(v) }", "invariant safe(v) { pick(v) }",
		"invariant safe(v Seen) {}", "invariant safe(v Seen) { pick(v) == true && v.a }",
		"invariant safe(v Seen) { pick(v) } proof { }", "invariant safe(v Seen) { pick(v) } proof { refl } proof { refl }",
	} {
		if f, err := parser.ParseSynth("package p\n" + bad); f != nil || err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
