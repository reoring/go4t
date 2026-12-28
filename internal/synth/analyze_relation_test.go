package synth

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/ast"
)

const relationInput = `package gates
type R = {a: Bool, b: Bool, c: Bool}
type Action = Keep | _Wait
synth func choose(input R) Action
rules choose(v R) { on: v.a => Keep; off: !v.a => _Wait }
`

const healthyHelper = "func healthy(x R) Bool { x.a && !x.b }\n"
const permissionHelper = `func allowed(x R, action Action) Bool {
  match action { _Wait => !x.a || x.c; Keep => x.a && !(x.b || false) }
}
`

func TestAnalyzeRelationPlans(t *testing.T) {
	// Both helpers are forward references. Neither a contrary claim nor
	// helper-only reads of b and c change the grouped definition.
	const source = relationInput + `invariant simple(z R) requires z.a && healthy(z) requires !z.b { choose(z) == _Wait }
invariant safe(y R) requires y.c { allowed(y, choose(y)) }
invariant recover(o R) requires healthy(o) requires o.c {
  (choose(o), choose(o{c: false, a: false}), choose(o{a: true, b: true})) == (Keep, _Wait, Keep)
}
` + healthyHelper + permissionHelper
	table := analyzeTable(t, source, "_Wait", "_Wait", "_Wait", "_Wait", "Keep", "Keep", "Keep", "Keep")
	if len(table.claims) != 3 {
		t.Fatalf("expected just three independent claims, got %d", len(table.claims))
	}
	var permission *ast.FuncDecl
	plans := make(map[string]claimPlan)
	for _, decl := range table.File.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name == "allowed" {
				permission = d
			}
		case *ast.LawDecl:
			if plan, ok := table.claims[d]; ok {
				plans[d.Name] = plan
			}
		}
	}
	if p := plans["simple"]; p.guard != (cube{0b110, 0b100}) || p.updates != nil || p.expected != nil || p.predicate != nil {
		t.Fatalf("bad simple plan: %+v", p)
	}
	if p := plans["safe"]; p.guard != (cube{1, 1}) || permission == nil || p.predicate != permission || !slices.Equal(p.updates, []cube{{}}) || p.expected != nil {
		t.Fatalf("bad permission plan: %+v", p)
	}
	p := plans["recover"]
	if p.guard != (cube{0b111, 0b101}) || p.predicate != nil || !slices.Equal(p.expected, []string{"Keep", "_Wait", "Keep"}) ||
		!slices.Equal(p.updates, []cube{{}, {0b101, 0}, {0b110, 0b110}}) {
		t.Fatalf("bad recovery plan: %+v", p)
	}
}

func TestAnalyzeGuardHelpers(t *testing.T) {
	const claim = "invariant safe(o R) requires healthy(o) { choose(o) == Keep }\n"
	for _, tc := range []struct{ helper, want string }{
		{"func healthy(x Bool) Bool { x }", "must have type R"},
		{"func healthy(x R) Action { Keep }", "must return Bool"},
		{"func healthy[A](x R) Bool { x.a }", "monomorphic"},
		{"func healthy(x R) Bool { let y = x.a; y }", "one expression"},
		{"func healthy(choose R) Bool { choose.a }", "shadows"},
		{"func healthy(x R) Bool { o.a }", "unknown identifier o"},
		{"func healthy(x R) Bool { x.missing }", "unknown field missing"},
		{"func healthy(x R) Bool { x.b && !x.b }", "contradictory guard on x.b"},
		{"func healthy(x R) Bool { x.a || x.b }", "conjunction"},
		{"func healthy(x R) Bool { true }", "conjunction"},
		{"func healthy(x R) Bool { healthy(x) }", "conjunction"},
		{"func healthy(x R) Bool { other(x) }; func other(y R) Bool { y.b }", "conjunction"},
		{"func healthy(x R) Bool { choose(x) }", "conjunction"},
	} {
		t.Run(tc.helper, func(t *testing.T) {
			rejectInvariant(t, relationInput+claim+tc.helper, "UNSUPPORTED", "invariant safe", "7:", tc.want)
		})
	}
	for _, tc := range []struct{ guard, want string }{
		{"!healthy(v)", "conjunction"},
		{"v.a || healthy(v)", "conjunction"},
		{"healthy(v{a: true})", "whole record parameter v"},
		{"healthy(input)", "unknown identifier input"},
		{"healthy(v, v)", "arity mismatch"},
		{"!v.a requires healthy(v)", "contradictory guard on v.a"},
		{"healthy(v) && v.b", "contradictory guard on v.b"},
	} {
		rejectInvariant(t, relationInput+healthyHelper+"invariant safe(v R) requires "+tc.guard+" { choose(v) == Keep }", "UNSUPPORTED", tc.want)
	}
	rejectInvariant(t, relationInput+healthyHelper+claim+"invariant shadow(healthy R) requires healthy(healthy) { choose(healthy) == Keep }", "UNSUPPORTED", "shadows")
	rejectAnalysis(t, relationInput+healthyHelper+claim+"law extra(v R) requires healthy(v) { choose(v) == Keep }", "requires must be a conjunction")
}

func TestAnalyzePermissionHelpers(t *testing.T) {
	const base = relationInput + "type Other = Skip\ninvariant safe(v R) { allowed(v, choose(v)) }\n"
	for _, tc := range []struct{ helper, want string }{
		{"func allowed(x R, x Action) Bool { true }", "duplicate parameter x"},
		{"func allowed(x R, choose Action) Bool { true }", "shadows"},
		{"func allowed(x R, a Other) Bool { true }", "must have type Action"},
		{"func allowed(x R, a Action) Bool { true }", "must match"},
		{"func allowed(x R, a Action) Bool { match choose(x) { Keep => true; _Wait => false } }", "match on result parameter a"},
	} {
		rejectInvariant(t, base+tc.helper, "UNSUPPORTED", tc.want)
	}
	for _, tc := range []struct{ arms, want string }{
		{"Keep => true", "missing: _Wait"},
		{"Keep => true; Keep => x.b", "duplicate invariant match arm"},
		{"Keep => true; Unknown => false", "unknown constructor Unknown"},
		{"Keep => true; Skip => false", "expected Action, got Other"},
		{"Keep => true; _ => false", "explicit nullary constructor"},
		{"Keep | _Wait => true", "explicit nullary constructor"},
		{"Keep(v) => true; _Wait => false", "explicit nullary constructor"},
		{"Keep if x.a => true; _Wait => false", "cannot have guards"},
		{"Keep => true; _Wait => v.b", "unknown identifier v"},
		{"Keep => true; _Wait => x.missing", "unknown field missing"},
		{"Keep => true; _Wait => x.a == x.b", "permission arms"},
		{"Keep => true; _Wait => !allowed(x, a)", "permission arms"},
		{"Keep => true; _Wait => true || choose(x)", "permission arms"},
	} {
		t.Run(tc.arms, func(t *testing.T) {
			rejectInvariant(t, base+"func allowed(x R, a Action) Bool { match a { "+tc.arms+" } }", "UNSUPPORTED", tc.want)
		})
	}
	for _, body := range []string{
		"allowed(v, Keep)", "allowed(v, choose(input))", "allowed(input, choose(v))", "allowed(v, choose(v{a: true}))",
		"allowed(v{a: true}, choose(v))", "allowed(v, other(v))", "!allowed(v, choose(v))", "allowed(v, choose(v)) == true",
	} {
		rejectInvariant(t, relationInput+permissionHelper+"invariant safe(v R) { "+body+" }", "UNSUPPORTED", "invariant safe")
	}
	rejectInvariant(t, relationInput+permissionHelper+"invariant safe(allowed R) { allowed(allowed, choose(allowed)) }", "UNSUPPORTED", "shadows")
}

func TestAnalyzeTupleScope(t *testing.T) {
	const base = groupedBits + "law copy(x Bits) { choose(x) == x.a }\n"
	const lhs = "(choose(v), choose(v{a: false}))"
	table := analyzeTable(t, base+"invariant pair(v Bits) { "+lhs+" == (true, false) }", "false", "false", "true", "true")
	pair := table.File.Decls[3].(*ast.LawDecl)
	if p := table.claims[pair]; !slices.Equal(p.expected, []string{"true", "false"}) || !slices.Equal(p.updates, []cube{{}, {2, 0}}) {
		t.Fatalf("bad Bool pair: %+v", p)
	}
	for _, tc := range []struct{ body, want string }{
		{lhs + " == true", "tuple of 2 result literals"},
		{lhs + " == (true, false, true)", "tuple of 2 result literals"},
		{lhs + " == (v.a, false)", "Bool literal"},
		{lhs + " == (true, choose(v))", "Bool literal"},
		{lhs + " == (true, Missing)", "unknown identifier Missing"},
		{"(choose(v), v.a) == (true, true)", "direct call"},
		{"(choose(v), v |> choose) == (true, true)", "direct call"},
		{"(other(v), choose(v)) == (true, true)", "must call choose directly"},
		{"(choose(v), choose()) == (true, true)", "arity mismatch"},
		{"(choose(v), choose(r{a: true})) == (true, true)", "unknown identifier r"},
		{"(choose(v), choose(v{a: true}{b: false})) == (true, true)", "whole record parameter v"},
		{"(choose(v), choose(v{a: v.b})) == (true, true)", "requires a Bool literal"},
		{"(choose(v), choose(v{a: false, a: false})) == (true, true)", "duplicate field a"},
		{"(choose(v), choose(v{missing: true})) == (true, true)", "unknown field missing"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			rejectInvariant(t, base+"invariant pair(v Bits) { "+tc.body+" }", "UNSUPPORTED", tc.want)
		})
	}
	rejectInvariant(t, base+"invariant pair(choose Bits) { (choose(choose), choose(choose)) == (false, true) }", "UNSUPPORTED", "shadows the synthesis target")
	rejectInvariant(t, relationInput+"invariant pair(v R) { "+lhs+" == (Keep, false) }", "UNSUPPORTED", "expected Action, got Bool")
	rejectInvariant(t, relationInput+"invariant pair(_Wait R) { (choose(_Wait), choose(_Wait)) == (Keep, _Wait) }", "UNSUPPORTED", "expected Action, got R")
}

func TestAnalyzeHelperNamespace(t *testing.T) {
	rejectAnalysis(t, relationInput+healthyHelper, "UNSUPPORTED", "not used as an invariant helper")
	rejectAnalysis(t, relationInput+healthyHelper+healthyHelper, "duplicate declaration healthy")
	rejectAnalysis(t, relationInput+"func choose(x R) Bool { x.a }", "duplicate declaration choose")
	rejectAnalysis(t, relationInput+"func on(x R) Bool { x.a }", "duplicate declaration on", "source row on")
	rejectAnalysis(t, relationInput+"func _Wait(x R) Bool { x.a }", "duplicate declaration _Wait")
	rejectAnalysis(t, relationInput+"func dict_helper(x R) Bool { x.a }", "reserved prefix")
	const collision = "invariant healthy(v R) { choose(v) == Keep }\n"
	for _, tail := range []string{healthyHelper + collision, collision + healthyHelper} {
		rejectInvariant(t, relationInput+tail, "UNSUPPORTED", "duplicate declaration healthy")
	}
}
