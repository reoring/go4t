package synth

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
)

func analyzeTable(t *testing.T, source string, want ...string) *Table {
	t.Helper()
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(table.Results, want) {
		t.Fatalf("results = %v, want %v", table.Results, want)
	}
	return table
}

func rejectAnalysis(t *testing.T, source string, fragments ...string) {
	t.Helper()
	table, err := Analyze(source)
	if table != nil || err == nil {
		t.Fatalf("Analyze returned table=%t, error=%v", table != nil, err)
	}
	positioned, ok := err.(interface {
		GetPos() ast.Pos
		GetEnd() ast.Pos
	})
	if !ok || positioned.GetPos().Line < 1 || positioned.GetPos().Col < 1 || positioned.GetEnd() == (ast.Pos{}) {
		t.Fatalf("missing position: %v", err)
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("%q not in %v", fragment, err)
		}
	}
}

func TestAnalyzePublication(t *testing.T) {
	const target = `package publish
synth func canPublish(ready Bool, revoked Bool, confirmed Bool) Bool
`
	const negative = `law revokedNeverPublishes(r Bool, c Bool) { canPublish(r, true, c) == false }
law notReadyNeverPublishes(v Bool, c Bool) { canPublish(false, v, c) == false }
law unconfirmedNeverPublishes(r Bool, v Bool) { canPublish(r, v, false) == false }
`
	const positive = `law readyPublishes() { canPublish(true, false, true) == true }
`
	const contrary = `law contrary() { canPublish(true, true, true) == true }`
	a, err := resolveContract(target + negative + positive)
	if err != nil {
		t.Fatal(err)
	}
	if a.rows != 8 || a.instances != 13 {
		t.Fatalf("rows = %d, ground assignments = %d", a.rows, a.instances)
	}
	for _, laws := range []string{negative + positive, positive + negative} {
		analyzeTable(t, target+laws, "false", "false", "false", "false", "false", "true", "false", "false")
	}
	rejectAnalysis(t, target+negative, "2:1: UNDERSPECIFIED", "canPublish(true, false, true)", "false and true", "revoked = false")
	for _, last := range []string{contrary, contrary + "\n" + positive} {
		rejectAnalysis(t, target+negative+last, "3:1: CONFLICT", "revokedNeverPublishes(r = true, c = true)", "6:1: law contrary()", "canPublish(true, true, true) == false", "canPublish(true, true, true) == true")
	}
}

func TestAnalyzeControllerIntent(t *testing.T) {
	const source = `package message
// Synthesis input, not a generated library.
type Intent = Maintain | Pause
synth func intent(input Bool) Intent
law maintain() { intent(false) == Maintain } proof { refl }
`
	rejectAnalysis(t, source, "UNDERSPECIFIED", "input = true", "Maintain and Pause")
	complete := source + `law suspend() { intent(true) == Pause }`
	table := analyzeTable(t, complete, "Maintain", "Pause")
	if table.File.Source != complete || table.File.Decls[1] != table.Target || table.Target.Body != nil || table.Target.Extern != nil {
		t.Fatal("analysis did not retain the original unresolved target")
	}
	proof := table.File.Decls[3].(*ast.ProofDecl)
	if !proof.Inline || proof.Name != "maintain" || proof.Implicit || len(table.File.Decls) != 5 {
		t.Fatalf("unexpected proof changes: %+v", proof)
	}
	rejectAnalysis(t, complete+"\nlaw reverse() { intent(true) == Maintain }", "CONFLICT", "suspend()", "reverse()", "input = true")
}

func TestAnalyzeMixedDomains(t *testing.T) {
	// The last parameter varies fastest. The laws permute the two colors,
	// split on complementary guards and overlap on the diagonal.
	const source = `package colors
proof diagonal(renamed, flag) {
  match renamed {
    Grey => if flag { refl } else { refl }
    Blue => if flag { refl } else { refl }
    Amber => if flag { refl } else { refl }
  }
}
law diagonal(c Color, b Bool) { pick(c, b, c) == c }
synth func pick(x Color, flag Bool, y Color) Color
law left(b Bool, y Color, x Color) requires b requires b { pick(x, b, y) == x }
law right(y Color, x Color, b Bool) requires !b { pick(x, b, y) == y }
type Color = Grey | Blue | Amber deriving Eq
`
	table := analyzeTable(t, source,
		"Grey", "Blue", "Amber", "Grey", "Grey", "Grey",
		"Grey", "Blue", "Amber", "Blue", "Blue", "Blue",
		"Grey", "Blue", "Amber", "Amber", "Amber", "Amber")
	if !slices.Equal(table.Axes, []Axis{{"x", "", "Color", 6}, {"flag", "", "Bool", 3}, {"y", "", "Color", 1}}) {
		t.Fatalf("scalar axes = %+v", table.Axes)
	}
	if !slices.Equal(table.Domains["Color"], []string{"Grey", "Blue", "Amber"}) || !slices.Equal(table.Domains["Bool"], []string{"false", "true"}) {
		t.Fatalf("domains = %v", table.Domains)
	}
	proof := table.File.Decls[0].(*ast.ProofDecl)
	if proof.Inline || proof.Params[0].Name != "renamed" || proof.Params[1].Name != "flag" {
		t.Fatalf("separate proof binders changed: %+v", proof)
	}
}

func TestAnalyzeCoverage(t *testing.T) {
	const repeated = `package p
synth func f(x Bool, y Bool) Bool
law same(b Bool) { f(b,b) == true }
`
	rejectAnalysis(t, repeated, "UNDERSPECIFIED", "f(false, true)")
	analyzeTable(t, repeated+`law off(x Bool, y Bool) requires !x && y { f(x,y) == false }
law on(x Bool, y Bool) requires x requires !y { f(x,y) == false }`, "true", "false", "false", "true")
	const guarded = `package p
synth func f(x Bool) Bool
law on(b Bool) requires b { f(b) == b }`
	rejectAnalysis(t, guarded, "UNDERSPECIFIED", "f(false)")
	const colors = `package p
type Color = Red | Green
synth func stop(c Color) Bool
law red() { stop(Red) == true }
law green() { stop(Green) == false }`
	analyzeTable(t, colors, "true", "false")
	rejectAnalysis(t, strings.Replace(colors, "Red | Green", "Red | Green | Amber", 1), "UNDERSPECIFIED", "stop(Amber)")
	analyzeTable(t, `package p
type Only = Only()
synth func unit(b Bool) Only
law first() { unit(false) == Only }`, "Only", "Only")
	analyzeTable(t, `package p
synth func answer() Bool
law known() { answer() == true }`, "true")
	rejectAnalysis(t, `package p
synth func answer() Bool
law arbitrary(b Bool) { answer() == b }`, "CONFLICT", "arbitrary(b = false)", "arbitrary(b = true)", "answer() == true", "answer() == false")
}

func TestAnalyzeBinders(t *testing.T) {
	// A parameter shadows a constructor, not the other way around.
	analyzeTable(t, `package p
type Private = _C
synth func synth(x Bool) Bool
law identity(_C Bool) { synth(_C) == _C }`, "false", "true")
	const header = "package p\nsynth func f(x Bool) Bool\n"
	for _, tc := range []struct{ src, want string }{
		{"law bad() { f(x) == x }", "unknown identifier x"},
		{"law bad(f Bool) { f(true) == f }", "shadows the synthesis target"},
		{"law bad(x Bool, x Bool) { f(x) == true }", "duplicate parameter x"},
		{"law bad(X Bool) { f(X) == X }", "value name must start"},
		{"law bad(ext_x Bool) { f(ext_x) == ext_x }", "uses reserved prefix"},
		{"law f(x Bool) { f(x) == x }", "duplicate declaration f"},
		{"law bad() { f(true) == true }; law bad() { f(false) == false }", "duplicate law bad"},
		{"law bad(x Missing) { f(true) == true }", "unknown type Missing"},
		{"law bad() { f() == true }", "arity mismatch"},
		{"law bad() { f(true) == Missing }", "unknown identifier Missing"},
		{"type E = A; law bad() { f(A) == false }", "type mismatch: expected Bool, got E"},
		{"type E = A; law bad(e E) { f(true) == e }", "type mismatch: expected Bool, got E"},
		{"type E = A; law bad(e E) requires e { f(true) == true }", "type mismatch: expected Bool, got E"},
		{"law bad(x Bool) requires y { f(x) == x }", "unknown law parameter y"},
		{"law bad(x Bool) requires x && !x { f(x) == x }", "requires can never hold"},
		{"law bad(x Bool) requires !x requires x { f(x) == x }", "requires can never hold"},
		{"law id(x Bool) { f(x) == x }; proof other(x) { refl }", "proof other has no law other"},
		{"law id(x Bool) { f(x) == x }; proof id() { refl }", "want 1 parameters, got 0"},
		{"law id(x Bool, y Bool) { f(x) == x }; proof id(a,a) { refl }", "duplicate parameter a"},
		{"law id(x Bool) { f(x) == x } proof { refl }; proof id(y) { refl }", "duplicate proof id"},
	} {
		t.Run(tc.src, func(t *testing.T) { rejectAnalysis(t, header+tc.src, tc.want) })
	}
	for _, tc := range []struct{ src, want string }{
		{"law noTarget() { true == true }", "expected one synth func"},
		{"synth func f(x Bool) Bool", "at least one law"},
		{"synth func f(x Bool, x Bool) Bool; law l() { f(true,true) == false }", "duplicate parameter x"},
		{"synth func F() Bool; law l() { F() == true }", "value name must start"},
		{"type Bool = Bad", "duplicate declaration Bool"},
		{"type E = A; type E = B", "duplicate declaration E"},
		{"type E = A; type F = A", "duplicate declaration A"},
		{"type E = a", "constructor name must be capitalised"},
		{"type E = A deriving Eq, Eq", "duplicate deriving class Eq"},
		{"type E = A deriving Ord", "requires an Eq instance"},
	} {
		t.Run(tc.src, func(t *testing.T) { rejectAnalysis(t, "package p\n"+tc.src, tc.want) })
	}
}

func TestAnalyzeUnsupported(t *testing.T) {
	const valid = "synth func f(x Bool) Bool\nlaw id(x Bool) { f(x) == x }"
	for _, src := range []string{
		`import "std/list"`, `func g(x Bool) Bool { x }`, `extern func g() Bool = "p".G`,
		`alias Flag = Bool`, `let x = true`, `instance Eq[Bool] { eq(x,y) { x } }`, `class C[A] {}`,
		`type Maybe[A] = Nothing`, `type E = Payload(Bool)`, `type Record = {b: Bool}`,
	} {
		t.Run(src, func(t *testing.T) { rejectAnalysis(t, "package p\n"+src+"\n"+valid, "2:", "UNSUPPORTED") })
	}
	rejectAnalysis(t, "package p\n"+valid+"\nsynth func g() Bool", "4:1: UNSUPPORTED")
	for _, src := range []string{
		`synth func f[A](x A) A`, `synth func f(x Int) Bool`, `synth func f(x Bool) String`,
		`synth func f(x Bool) IO[Bool]`, `synth func f(x (Bool, Bool)) Bool`, `synth func f(x func() Bool) Bool`,
	} {
		t.Run(src, func(t *testing.T) {
			rejectAnalysis(t, "package p\n"+src+"\nlaw l() { f(true) == true }", "UNSUPPORTED")
		})
	}
	for _, src := range []string{
		`law l[A](x Bool) { f(x) == x }`, `law l(n Int) { f(false) == false }`,
		`law l(x Bool) { f(f(x)) == x }`, `law l(x Bool) { f(x) == f(x) }`, `law l(x Bool) { f(x) == !x }`,
		`law l(x Bool) { f(x) }`, `law l(x Bool) { x == f(x) }`, `law l(x Bool) { (x |> f) == x }`,
		`law l(x Bool) requires x || !x { f(x) == x }`, `law l(x Bool) requires !!x { f(x) == x }`,
		`law l(x Bool) requires f(x) { f(x) == x }`,
		`law l(x Bool) { f(x) == x } proof { sample(1) }`,
		`law l(x Bool) { f(x) == x }; proof l(y) { sample(10) }`,
		`law l(x Bool) { f(x) == x } proof { if x { refl } else { sample(5) } }`,
	} {
		t.Run(src, func(t *testing.T) {
			rejectAnalysis(t, "package p\nsynth func f(x Bool) Bool\n"+src, "3:", "UNSUPPORTED")
		})
	}
}

func TestAnalyzeBudgetBoundaries(t *testing.T) {
	params := func(n int, typed bool) string {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("x%d", i)
			if typed {
				names[i] += " Bool"
			}
		}
		return strings.Join(names, ", ")
	}
	target := func(n int) string { return "package p\nsynth func f(" + params(n, true) + ") Bool\n" }
	law := func(name string, n int) string {
		return "law " + name + "(" + params(n, true) + ") requires x14 { f(" + params(14, false) + ") == x13 }\n"
	}
	// Fourteen independent row bits, plus quantified bits irrelevant to
	// the decision. The guard must not make the assignment budget cheaper.
	for _, laws := range []string{law("all", 16), law("a", 15) + law("b", 15)} {
		source := target(14) + laws
		table, err := Analyze(source)
		if err != nil {
			t.Fatal(err)
		}
		if len(table.Results) != maxRows {
			t.Fatalf("rows = %d", len(table.Results))
		}
		for i, result := range table.Results {
			if result != table.Domains["Bool"][i%2] {
				t.Fatalf("row %d = %s", i, result)
			}
		}
		rejectAnalysis(t, source+"law extra() { f("+strings.Repeat("false, ", 13)+"false) == true }", "UNKNOWN", "ground assignment", "65536")
	}
	for _, n := range []int{15, 128} {
		rejectAnalysis(t, target(n)+"law any() { f("+strings.Repeat("false,", n)+") == true }", "UNKNOWN", "input row", "16384")
	}
	for _, n := range []int{17, 128} {
		rejectAnalysis(t, target(14)+law("many", n), "UNKNOWN", "ground assignment", "65536")
	}
	rejectAnalysis(t, target(0)+"law yes() { f() == true }\nlaw no() { f() == false }\nlaw many("+params(16, true)+") { f() == true }", "UNKNOWN", "ground assignment")
}
