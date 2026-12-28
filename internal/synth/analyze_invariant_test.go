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

func TestAnalyzeInvariantAssignments(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "package p\ntype R = {%s}\nsynth func f(r R) Bool\n", recordFields(14, "Bool"))
	for i := range 4 {
		fmt.Fprintf(&b, "law d%d(x R) { f(x) == x.x13 }\ninvariant c%d(y R) requires y.x0 { f(y) == y.x13 }\n", i, i)
	}
	// Each role independently fills its budget, irrespective of guards.
	source := b.String()
	table, err := Analyze(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Results) != maxRows || table.Results[0] != "false" || table.Results[maxRows-1] != "true" {
		t.Fatal("wrong full-domain result at the assignment limit")
	}
	const extra = "invariant extra(y R) requires !y.x0 { f(y) == y.x13 }"
	rejectInvariant(t, source+extra, "UNKNOWN", "12:1:", "obligation assignment limit exceeded (65536)", "extra")
	// Preflight also precedes solving conflicting definitions.
	rejectInvariant(t, strings.Replace(source, "== x.x13", "== true", 1)+extra, "UNKNOWN", "obligation assignment limit")
	rejectAnalysis(t, source+"law more(x R) { f(x) == true }", "UNKNOWN: ground assignment limit exceeded (65536)")
}
