package laws

import (
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
)

func TestAutoRecordGuards(t *testing.T) {
	p := loadSource(t, `package main
type Gate = Gate{ready: Bool, active: Bool, blocked: Bool}
func allow(g Gate) Bool {
  if !g.ready { false } else { if g.blocked { false } else { g.active } }
}
law gate(g Gate) { allow(g) == (g.ready && g.active && !g.blocked) } proof { auto }
law noOverride(g Gate) { allow(g) == (g.ready && g.active) } proof { auto }
law contextual(auto Bool) { auto || !auto } proof { auto }
func main() IO[Unit] { ioPure(unit()) }`)
	failures := diagnosticsByLaw(t, p)
	if len(failures) != 1 || failures["noOverride"] == nil {
		t.Fatalf("expected only the missing blocked check to fail: %v", failures)
	}
	d := failures["noOverride"]
	body := p.Proofs["noOverride"].Decl.Body
	if d.Pos != body.GetPos() || d.End != body.GetEnd() || !strings.Contains(d.Msg, "counterexample") {
		t.Fatalf("missing failure location or witness: %v", d)
	}
}

func TestAutoConstructorCases(t *testing.T) {
	p := loadSource(t, `package main
type Status = Idle | Active(Bool) | Failed(String)
func live(s Status) Bool { match s { Active(_) => true; _ => false } }
func reset(s Status) Status { match s { Active(b) => Active(!(!b)); _ => Idle } }
law idempotent(s Status) { reset(reset(s)) == reset(s) } proof { auto }
law kept(s Status) requires live(s) { reset(s) == s }
proof kept(renamed) { auto }
law nested(s Status) { reset(s) == (if live(s) { s } else { Idle }) }
proof nested(s) { if live(s) { auto } else { auto } }
law dropsFailure(s Status) { reset(s) == s } proof { auto }
law guarded(o Option[Int]) {
  (match o { Some(n) if n > 0 => true; _ => false }) ==
  (match o { Some(n) => n > 0; None => false })
} proof { auto }
func main() IO[Unit] { ioPure(unit()) }`)
	if failures := diagnosticsByLaw(t, p); len(failures) != 1 || failures["dropsFailure"] == nil {
		t.Fatalf("expected the final Failed constructor to disprove dropsFailure: %v", failures)
	}
}

func TestAutoUsesCheckedLemma(t *testing.T) {
	// No finite number of list cases proves this without the earlier induction.
	p := loadSource(t, `package main
law zNil[A](xs List[A]) { append(xs, Nil) == xs } proof { induction xs }
law both(xs List[Int], ys List[Bool]) { (append(xs, Nil), append(ys, Nil)) == (xs, ys) }
proof both(left, right) { auto }
func main() IO[Unit] { ioPure(unit()) }`)
	if failures := CheckProgram(p); len(failures) != 0 {
		t.Fatal(failures)
	}
}

func TestAutoDoesNotAssumeClaims(t *testing.T) {
	p := loadSource(t, `package main
import "std/regex"
law sampled(b Bool) { regex.regexMatch("a", "a") && b } proof { sample(1) }
law guarded(b Bool) requires b { !b == false } proof { refl }
law unconditional(b Bool) { !b == false } proof { auto }
law reliesOnFailed(b Bool) { !b == false } proof { auto }
law forward(b Bool) { !b == b } proof { rewrite pending(b) { refl } }
law pending(b Bool) { !b == b } proof { auto }
law nested(b Bool) { b } proof { if b { auto } else { auto } }
func main() IO[Unit] { ioPure(unit()) }`)
	failures := diagnosticsByLaw(t, p)
	if len(failures) != 4 {
		t.Fatalf("unexpected diagnostics: %v", failures)
	}
	for _, name := range []string{"unconditional", "reliesOnFailed", "pending", "nested"} {
		if d := failures[name]; d == nil || !strings.Contains(d.Msg, "auto:") {
			t.Errorf("%s: expected a failed automatic proof, got %v", name, d)
		}
	}
}

func TestAutoRespectsOpaqueHandles(t *testing.T) {
	p := loadSource(t, `package main
type Handle = Opaque
type Wrapper = Wrapper(Handle)
law same(a Wrapper, b Wrapper) { a == b } proof { auto }
func main() IO[Unit] { ioPure(unit()) }`)
	p.ForeignHandleKeys = map[string]ast.ForeignHandle{"Handle": {PackagePath: "database/sql", TypeName: "DB", Struct: true}}
	if failures := diagnosticsByLaw(t, p); failures["same"] == nil {
		t.Fatal("auto collapsed distinct handles inside wrappers")
	}
}

func TestAutoBranchFuel(t *testing.T) {
	p := loadSource(t, `package main
law pick(b Bool) { (if b { true } else { false }) == b } proof { auto }
func main() IO[Unit] { ioPure(unit()) }`)
	proof := p.Proofs["pick"]
	run := func(fuel, reserve int) (int, error) {
		e := newEvaluator(p)
		law, err := e.extractLaw("pick")
		if err != nil {
			t.Fatal(err)
		}
		env, vars := e.proofEnvironment(law, proof)
		e.fuel, e.branchFuel = fuel, reserve
		err = e.prove(law, proof.Decl.Body, env, vars)
		if e.assumptions != nil || len(e.solutions) != 0 {
			t.Fatal("case refinements escaped auto")
		}
		return fuel - e.fuel, err
	}
	// The two symmetric branches cost the same. A single path's budget
	// suffices only with a sibling reserve; the solver must not rescue a
	// partially checked proof when the second branch runs out of fuel.
	path, err := run(StepLimit, proofLimit-StepLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(path, 0); err == nil || !strings.Contains(err.Error(), "step limit") {
		t.Fatalf("exhaustion was not reported: %v", err)
	}
}
