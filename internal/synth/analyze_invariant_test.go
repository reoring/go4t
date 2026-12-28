package synth

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func rejectInvariant(t *testing.T, source, outcome string, fragments ...string) {
	t.Helper()
	table, err := Analyze(source)
	var failure *Failure
	var diagnostic *types.Error
	if table != nil || !errors.As(err, &failure) || failure.Phase != "obligations" || failure.Outcome != outcome {
		t.Fatalf("expected obligations/%s, got table=%t, error=%v", outcome, table != nil, err)
	}
	if !errors.As(err, &diagnostic) || diagnostic.Pos.Line < 1 || diagnostic.Pos.Col < 1 || !before(diagnostic.Pos, diagnostic.End) {
		t.Fatalf("missing source span: %v", err)
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Errorf("%q not in %v", fragment, err)
		}
	}
}

func TestAnalyzeInvariantRoleAndIdentity(t *testing.T) {
	const source = groupedBits + `proof contrary(other) { refl }
invariant contrary(x Bits) requires x.a requires !x.b { !choose(x) }
rules choose(v Bits) { on: v.a => true; off: !v.a => false }
invariant copied(y Bits) { choose(y) == y.a } proof { refl }
law invariant(z Bits) { choose(z) == z.a }
invariant yes(w Bits) requires w.a { choose(w) }
`
	file, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	contrary := file.Decls[3].(*parser.InvariantDecl).LawDecl
	copied := file.Decls[5].(*parser.InvariantDecl).LawDecl
	separate, inline := file.Decls[2], file.Decls[6]
	rules, err := expandRules(file)
	if err != nil {
		t.Fatal(err)
	}
	a, err := resolveExpanded(file, rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.solve(); err != nil {
		t.Fatal(err)
	}
	// The first claim is false, but it must not constrain any definition.
	if !slices.Equal(a.Results, []string{"false", "false", "true", "true"}) || a.instances != 12 || len(a.equations) != 3 {
		t.Fatalf("changed decision or defining budget: %v (%d instances, %d equations)", a.Results, a.instances, len(a.equations))
	}
	if !maps.Equal(a.obligations, map[string]bool{"contrary": true, "copied": true, "yes": true}) {
		t.Fatalf("incorrect roles: %v", a.obligations)
	}
	decls := a.File.Decls
	if len(decls) != 10 || decls[2] != separate || decls[3] != contrary || decls[6] != copied || decls[7] != inline || contrary.Pos.Line != 5 || !contrary.Predicate || copied.Predicate {
		t.Fatalf("statement or proof identity lost during lowering: %+v", decls)
	}
	var names []string
	for _, decl := range decls {
		if law, ok := decl.(*ast.LawDecl); ok {
			names = append(names, law.Name)
		}
	}
	if !slices.Equal(names, []string{"contrary", "on", "off", "copied", "invariant", "yes"}) {
		t.Fatalf("wrong statement order: %v", names)
	}
}

func TestAnalyzeInvariantCannotDefine(t *testing.T) {
	const claim = "invariant no(v Bits) requires !v.a { choose(v) == false }\n"
	rejectAnalysis(t, groupedBits+claim, "at least one defining law")
	const incomplete = groupedBits + claim + "rules choose(v Bits) { yes: v.a => true }\n"
	rejectAnalysis(t, incomplete, "UNDERSPECIFIED", "r.a = false, r.b = false")
	rejectAnalysis(t, incomplete+"law conflict(x Bits) requires x.a { choose(x) == false }", "CONFLICT", "law yes", "law conflict", "r.a = true, r.b = false", "source row yes")
	analyzeTable(t, groupedBits+claim+"law all(z Bits) { choose(z) == true }", "true", "true", "true", "true")
}

func TestAnalyzeInvariantPrefixBudget(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "package p\ntype R = {%s}\nsynth func f(r R) Bool\nlaw all(x R) { f(x) == true }\n", recordFields(14, "Bool"))
	for i := range 3 {
		fmt.Fprintf(&b, "invariant free%d(y R) { f(y) }\n", i)
	}
	full := b.String() + "invariant free3(y R) { f(y) }\n"
	// 3 full cubes plus 8,192 + 4,096 + ... + 1 = 65,535.
	var pins strings.Builder
	for i := range 14 {
		fmt.Fprintf(&pins, " requires y.x%d && y.x%d", i, i)
		fmt.Fprintf(&b, "invariant prefix%d(y R)%s { f(y) }\n", i, pins.String())
	}
	if _, err := resolveContract(b.String()); err != nil {
		t.Fatal(err)
	}
	point := "(y R)" + pins.String() + " { f(y) }\n"
	for _, exact := range []string{full, b.String() + "invariant last" + point} {
		if _, err := resolveContract(exact); err != nil {
			t.Fatal(err)
		}
		rejectInvariant(t, exact+"invariant over"+point, "UNKNOWN", "obligation assignment limit exceeded (65536)", "at invariant over")
	}
}

func TestAnalyzeInvariantAssignments(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "package p\ntype R = {%s}\nsynth func f(r R) Bool\n", recordFields(14, "Bool"))
	for i := range 4 {
		fmt.Fprintf(&b, "law d%d(x R) { f(x) == x.x13 }\ninvariant c%d(y R) requires ready(y) requires ready(y) { f(y) == y.x13 }\n", i, i)
	}
	// Four 8,192-input guards and two unguarded claims cost exactly
	// 65,536. Repeated pins, including across clauses, buy no extra space.
	b.WriteString(`func ready(x R) Bool { !x.x0 && !x.x0 }
invariant all(y R) { f(y) == y.x13 }
invariant both(y R) { (f(y), f(y{x0: true})) == (true, true) }
`)
	source := b.String()
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Results) != maxRows || table.Results[0] != "false" || table.Results[maxRows-1] != "true" {
		t.Fatal("wrong full-domain result at the assignment limit")
	}
	// One extra assignment, even if the decision reads only one bit.
	const extra = `invariant extra(y R) requires y.x0 && y.x1 && y.x2 && y.x3 && y.x4 && y.x5 && y.x6
  requires y.x7 && y.x8 && y.x9 && y.x10 && y.x11 && y.x12 && y.x13 { f(y) == true }`
	rejectInvariant(t, source+extra, "UNKNOWN", "15:1:", "obligation assignment limit exceeded (65536)", "extra")
	rejectInvariant(t, source+"invariant unguarded(y R) { f(y) }", "UNKNOWN", "obligation assignment limit")
	rejectInvariant(t, source+"invariant bad(y R) requires ready(y) && y.x0 { f(y) }", "UNSUPPORTED", "contradictory guard on y.x0")
	rejectInvariant(t, source+"invariant bad(y R) { f(y.missing) }", "UNSUPPORTED", "unknown field missing")
	// Preflight also precedes solving conflicting definitions.
	rejectInvariant(t, strings.Replace(source, "== x.x13", "== true", 1)+extra, "UNKNOWN", "obligation assignment limit")
	rejectAnalysis(t, source+"law more(x R) { f(x) == true }", "UNKNOWN: ground assignment limit exceeded (65536)")
}
