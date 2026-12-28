package parser_test

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

func TestSynthRulesSurface(t *testing.T) {
	const source = `package rules
//go4t:fact rules.when = x.enabled
rules rules(when Facts) {
  when when.rules { // a block, not a record update
    when !when.other {
      café: when.when => true
      when: !when.when => false // row named when
    }
  }
  rules: !when.rules => when.other
}
proof café(renamed) { refl }
synth func rules(input Facts) Bool
`
	file, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	if file.Source != source || len(file.Comments) != 3 || file.Comments[0].Text != "//go4t:fact rules.when = x.enabled" || !file.Comments[2].Trailing {
		t.Fatalf("lost source comments: %+v", file.Comments)
	}
	g := file.Decls[0].(*parser.RulesDecl)
	if g.Name != "rules" || g.Params[0].Name != "when" || g.Pos.Line != 3 || g.End != (ast.Pos{Line: 11, Col: 2}) || len(g.Rows) != 3 {
		t.Fatalf("rules declaration: %+v", g)
	}
	first, second, last := g.Rows[0], g.Rows[1], g.Rows[2]
	if first.Name != "café" || first.Pos != (ast.Pos{Line: 6, Col: 7}) || first.End != (ast.Pos{Line: 6, Col: 30}) || first.Guard.(*ast.Field).Name != "when" || !first.Result.(*ast.BoolLit).Value {
		t.Fatalf("source row: %+v", first)
	}
	if second.Name != "when" || first.When != second.When || last.Name != "rules" || last.When != nil || last.Result.(*ast.Field).Name != "other" {
		t.Fatalf("lost row identities or paths: %+v", g.Rows)
	}
	inner := first.When
	if inner.Pos.Line != 5 || inner.End.Line != 8 || inner.Parent.Pos.Line != 4 || inner.Parent.End.Line != 9 || inner.Parent.Parent != nil {
		t.Fatalf("wrong enclosing spans: %+v", inner)
	}
	if proof := file.Decls[1].(*ast.ProofDecl); proof.Inline || proof.Name != first.Name || proof.Params[0].Name != "renamed" {
		t.Fatalf("proof lost its own scope: %+v", proof)
	}
}

func TestRulesAndWhenAreContextual(t *testing.T) {
	const ordinary = `package rules
func when(rules Bool) Bool { rules }
law rules(when Bool) { when == when }`
	for _, parse := range []func(string) (*ast.File, error){parser.Parse, parser.ParseSynth} {
		if _, err := parse(ordinary); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := parser.Parse("package p\nrules f(v R) { yes: v.ready => true }"); err == nil || f != nil {
		t.Fatalf("ordinary parse accepted rules: %+v", f)
	}
}

func TestMalformedSynthRules(t *testing.T) {
	for _, bad := range []string{
		"rules f() { a: x.b => true }", "rules f(x R, y R) { a: x.b => true }",
		"rules f(x R) {}", "rules f(x R) { when x.b { ; } }",
		"rules f(x R) { when { a: x.b => true } }", "rules f(x R) { when x.b }",
		"rules f(x R) { a: x.b => true b: !x.b => false }",
		"rules f(x R) { _: x.b => true }", "rules f(x R) { default: _ => false }",
		"rules f(x R) { else => false }", "rules f(x R) { a: => false }",
		"rules f(x R) { a: x.b }", "rules f(x R) { a: x.b => }",
		"rules f(x R) { when x.b { a: x.c => false } else { b: x.c => true } }",
		"rules f(x R) { a: x.b => true; proof a(x) { refl } }",
		"rules f(x R) { a: x.b => true }\nrules f(x R) { b: !x.b => false }",
		"rules f(x R) { a: x.b => true", "when x.b { a: x.c => false }",
	} {
		f, err := parser.ParseSynth("package p\n" + bad)
		diagnostic, ok := err.(interface{ GetPos() ast.Pos })
		if f != nil || !ok || diagnostic.GetPos().Line < 2 {
			t.Errorf("%q: file=%v, error=%v", bad, f, err)
		}
	}
}

func TestSynthWhenNestingLimit(t *testing.T) {
	parse := func(depth int) error {
		_, err := parser.ParseSynth("package p\nrules f(x R) {" + strings.Repeat("when x.b {", depth) + "a: x.b => true" + strings.Repeat("}", depth+1))
		return err
	}
	if err := parse(64); err != nil {
		t.Fatal(err)
	}
	if err := parse(65); err == nil || !strings.Contains(err.Error(), "UNKNOWN: when nesting limit exceeded (64)") {
		t.Fatalf("excessive nesting: %v", err)
	}
}
