package synth

import "testing"

func TestAnalyzeInvariantNamesAndProofs(t *testing.T) {
	const base = groupedBits + "law copy(x Bits) { choose(x) == x.a }\n"
	const claim = "invariant safe(v Bits) { choose(v) == v.a }"
	const group = "rules choose(v Bits) { safe: v.a => true }\n"
	for _, collision := range []string{group + claim, claim + "\n" + group} {
		rejectInvariant(t, base+collision, "UNSUPPORTED", "duplicate law safe", "source row safe", "expanded: law safe")
	}
	for _, tc := range []struct{ source, want string }{
		{"invariant copy(v Bits) { choose(v) }", "duplicate law copy"},
		{"invariant choose(v Bits) { choose(v) }", "duplicate declaration choose"},
		{"invariant Bits(v Bits) { choose(v) }", "duplicate declaration Bits"},
		{"invariant ext_safe(v Bits) { choose(v) }", "reserved prefix"},
		{"invariant safe[A](v Bits) { choose(v) }", "monomorphic"},
		{claim + "\n" + claim, "duplicate law safe"},
		{claim + " proof { refl }\nproof safe(v) { refl }", "duplicate proof safe"},
		{claim + "\nproof safe() { refl }", "want 1 parameters, got 0"},
		{claim + "\nproof safe(dict_v) { refl }", "reserved prefix"},
		{claim + " proof { if v.a { refl } else { sample(5) } }", "sample(N) is not a checked proof"},
		{"proof safe(other) { sample(1) }\n" + claim, "sample(N) is not a checked proof"},
	} {
		t.Run(tc.source, func(t *testing.T) { rejectInvariant(t, base+tc.source, "UNSUPPORTED", tc.want) })
	}
	rejectAnalysis(t, base+claim+"\nproof other(v) { refl }", "proof other has no law other")
}

func TestAnalyzeInvariantScope(t *testing.T) {
	const base = groupedBits + "law copy(x Bits) { choose(x) == x.a }\ninvariant safe"
	for _, tc := range []struct{ tail, want string }{
		{"() { choose() }", "bind exactly one input record"},
		{"(v Bits, w Bits) { choose(v) }", "bind exactly one input record"},
		{"(v Missing) { choose(v) }", "unknown type Missing"},
		{"(v Bool) { choose(v) }", "type mismatch: expected Bits, got Bool"},
		{"(dict_v Bits) { choose(dict_v) }", "reserved prefix"},
		{"(choose Bits) { !choose(choose) }", "shadows the synthesis target"},
		{"(v Bits) { choose(r) }", "unknown identifier r"},
		{"(v Bits) { choose(v.a) }", "type mismatch: expected Bits, got Bool"},
		{"(v Bits) { choose(v{a: true}) }", "whole record parameter v"},
		{"(v Bits) { choose(v, v) }", "arity mismatch"},
		{"(v Bits) { other(v) }", "must call choose directly"},
		{"(v Bits) requires r.a { choose(v) }", "unknown identifier r"},
		{"(v Bits) requires v.missing { choose(v) }", "unknown field missing"},
		{"(v Bits) requires v.a requires !v.a { choose(v) }", "contradictory guard on v.a"},
		{"(v Bits) requires !v.b && v.b { !choose(v) }", "requires can never hold"},
		{"(v Bits) requires v.a || !v.a { choose(v) }", "requires must be a conjunction"},
		{"(v Bits) requires choose(v) { choose(v) }", "requires must be a conjunction"},
		{"(v Bits) { choose(v) == r.a }", "unknown identifier r"},
		{"(v Bits) { choose(v) == v.missing }", "unknown field missing"},
		{"(v Bits) { choose(v) == a }", "unknown identifier a"},
	} {
		t.Run(tc.tail, func(t *testing.T) { rejectInvariant(t, base+tc.tail, "UNSUPPORTED", "invariant safe", "5:", tc.want) })
	}
	for _, body := range []string{
		"true", "v.a", "!!choose(v)", "!choose(v) == true", "choose(v) || v.a", "v |> choose",
		"choose(v) != true", "v.a == choose(v)", "choose(v) == choose(v)", "choose(v) == !v.a",
		"match choose(v) { false => false; true => true }",
	} {
		t.Run(body, func(t *testing.T) { rejectInvariant(t, base+"(v Bits) { "+body+" }", "UNSUPPORTED", "invariant safe") })
	}
	rejectInvariant(t, "package p\nsynth func f(x Bool) Bool\nlaw id(x Bool) { f(x) == x }\ninvariant yes(v Bool) { f(v) }", "UNSUPPORTED", "flat Bool record")
	rejectInvariant(t, colorRecord+"invariant also(v Input) { selectColor(v) == Blue }", "UNSUPPORTED", "flat Bool record")
}

func TestAnalyzeInvariantEnumMatch(t *testing.T) {
	const base = `package p
 type R = {ready: Bool}
 type Action = Keep | Nil | _Wait
 type Other = Skip
 synth func decide(input R) Action
 law all(v R) { decide(v) == Keep }
`
	const arms = "Nil => false; _Wait => false; Keep => true"
	analyzeTable(t, base+`invariant allowed(o R) requires o.ready { match decide(o) { `+arms+` } }
invariant positive(q R) { decide(q) == Keep }`, "Keep", "Keep")
	for _, tc := range []struct{ arms, want string }{
		{"Keep => true; Nil => false", "missing: _Wait"},
		{arms + "; Keep => false", "duplicate invariant match arm for Keep"},
		{arms + "; Extra => true", "unknown constructor Extra"},
		{arms + "; Skip => true", "type mismatch: expected Action, got Other"},
		{"Keep => true; _ => false", "explicit nullary constructor"},
		{"Keep | Nil => true; _Wait => false", "explicit nullary constructor"},
		{"Keep(x) => true; Nil => false; _Wait => false", "explicit nullary constructor"},
		{"Keep => true; [] => false; _Wait => false", "explicit nullary constructor"},
		{"Keep => true; Nil => false; _Wait if o.ready => false", "cannot have guards"},
		{"Keep => true; Nil => false; _Wait => o.ready", "Bool literal"},
		{"Keep => true; Nil => false; _Wait => !true", "Bool literal"},
	} {
		t.Run(tc.arms, func(t *testing.T) {
			rejectInvariant(t, base+"invariant safe(o R) { match decide(o) { "+tc.arms+" } }", "UNSUPPORTED", tc.want)
		})
	}
	for _, tc := range []struct{ tail, want string }{
		{"(o R) { decide(o) }", "Bool-valued match"},
		{"(o R) { !decide(o) }", "Bool-valued match"},
		{"(o R) { decide(o) != Nil }", "Bool-valued match"},
		{"(o R) { decide(o) == Skip }", "type mismatch: expected Action, got Other"},
		{"(o R) { decide(o) == o.ready }", "type mismatch: expected Action, got Bool"},
		{"(_Wait R) { decide(_Wait) == _Wait }", "type mismatch: expected Action, got R"},
		{"(o R) { match decide(input) { " + arms + " } }", "unknown identifier input"},
		{"(decide R) { match decide(decide) { " + arms + " } }", "shadows the synthesis target"},
		{"(o R) { match helper(o) { " + arms + " } }", "must call decide directly"},
	} {
		t.Run(tc.tail, func(t *testing.T) { rejectInvariant(t, base+"invariant safe"+tc.tail, "UNSUPPORTED", tc.want) })
	}
}
