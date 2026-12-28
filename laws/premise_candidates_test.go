package laws

import (
	"strings"
	"testing"
)

const narrowPremises = `package main
type Flags = Seen{a: Bool, b: Bool, c: Bool, d: Bool, e: Bool, f: Bool, g: Bool, h: Bool, i: Bool, j: Bool, k: Bool, l: Bool, free: Bool}
func healthy(x Flags) Bool { !x.a && x.b && (!x.c && x.d) && !x.e && x.f }
law direct(o Flags)
  requires o.l && !o.k && o.j && !o.i && o.h && !o.g
  requires o.f && !o.e && o.d && !o.c && o.b && !o.a && o.b
{ o.b }
law guarded(o Flags)
  requires healthy(o) && !o.a
  requires !o.g && o.h && !o.i && o.j && !o.k && o.l
{ !o.a }
law wrong(o Flags)
  requires !o.g && o.h && !o.i && o.j && !o.k && o.l
  requires healthy(o) && o.b
{ o.free == false }
proof wrong(renamed) { refl }
law impossible(o Flags) requires healthy(o) requires o.a { true }
func main() IO[Unit] { ioPure(unit()) }
`

func TestRequiresExactRecordWitness(t *testing.T) {
	p := loadSource(t, narrowPremises)
	got := diagnosticsByLaw(t, p)
	if len(p.Warnings) != 0 || len(got) != 2 {
		t.Fatalf("errors=%v warnings=%v", got, p.Warnings)
	}
	if err := got["impossible"]; err == nil || !strings.Contains(err.Msg, "requires can never hold:") {
		t.Fatalf("contradiction not rejected: %v", err)
	}
	// The first satisfying binding agrees with the equation; only the second
	// value of the unpinned last field refutes it.
	const witness = "counterexample: o = Seen(false, true, false, true, false, true, false, true, false, true, false, true, true)\n  LHS: true\n  RHS: false"
	if err := got["wrong"]; err == nil || !strings.Contains(err.Msg, witness) {
		t.Fatalf("missing ground counterexample: %v", err)
	}
	for _, name := range []string{"direct", "guarded"} {
		e := newEvaluator(p)
		law, err := e.extractLaw(name)
		if err != nil {
			t.Fatal(err)
		}
		if result := e.searchCandidates(law, true); !result.witness || result.attempts != 1 {
			t.Fatalf("%s: expected an immediate premise witness, got %+v", name, result)
		}
	}
}

func TestRequiresExactRecordIsolation(t *testing.T) {
	e := newEvaluator(loadSource(t, narrowPremises))
	law, err := e.extractLaw("guarded")
	if err != nil {
		t.Fatal(err)
	}
	prior := &assumption{condition: boolean(true), value: boolean(false)}
	goal := &rewriteRule{left: boolean(true), right: boolean(false)}
	solution := boolean(false)
	e.fuel, e.nextID, e.renormalizing = 5, 7, true
	e.assumptions, e.currentGoal, e.solutions[1] = prior, goal, solution
	e.admissible = func(env *environment) (bool, error) {
		if e.assumptions != nil || e.currentGoal != nil || e.renormalizing || len(e.solutions) != 0 {
			t.Fatal("a candidate inherited proof state")
		}
		return env.lookup("o").args[12].flag, nil
	}
	if result := e.searchCandidates(law, true); !result.witness || result.attempts != 2 {
		t.Fatalf("expected an admissible second binding, got %+v", result)
	}
	e.admissible = func(*environment) (bool, error) { return false, nil }
	if result := e.searchCandidates(law, true); result.witness || result.attempts != counterexampleCandidates {
		t.Fatalf("inadmissible premise: %+v", result)
	}
	if e.fuel != 5 || e.nextID != 7 || !e.renormalizing || e.assumptions != prior || e.currentGoal != goal || e.solutions[1] != solution {
		t.Fatal("diagnostics changed the proof environment")
	}
}

func TestRequiresRecordFallback(t *testing.T) {
	p := loadSource(t, `package main
type Pair = Pair{a: Bool, b: Bool}
func enabled(x Pair) Bool { x.a }
func either(x Pair) Bool { x.a || x.b }
law updated(o Pair) requires enabled(o{a: true}) { o.a }
law alternative(o Pair) requires either(o) { o.b }
law conflict(o Pair) requires !o.a requires enabled(o) { true }
func main() IO[Unit] { ioPure(unit()) }
`)
	got := diagnosticsByLaw(t, p)
	for name, want := range map[string]string{
		"updated":     "counterexample: o = Pair(false, false)",
		"alternative": "counterexample: o = Pair(true, false)",
		"conflict":    "requires can never hold:",
	} {
		if err := got[name]; err == nil || !strings.Contains(err.Msg, want) {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
	}
}
