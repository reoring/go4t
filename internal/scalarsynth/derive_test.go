package scalarsynth

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/verify/smt"
)

func projectForTest(t *testing.T, in *synth.Input) ([]byte, []Obligation) {
	t.Helper()
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	var checks []Obligation
	src, err := deriveSpec(r.definitions, r.chooseAny, &checks)
	if err != nil {
		t.Fatal(err)
	}
	return src, checks
}

func assertProjectedRelation(t *testing.T, in *synth.Input, want string) {
	t.Helper()
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	c := r.definitions
	if q := query(c, 1, "(distinct "+c.holds("x2")+" "+want+")"); q.Status != smt.UNSAT {
		t.Fatalf("derived relation %s differs from %s: %+v", c.law, want, q)
	}
}

func TestDeriveSpecResultBinder(t *testing.T) {
	requireSolver(t)
	in := checkedInput(t, `package choice
synth any func pick(result Int, arg Int) Int
law second(x Int, y Int) requires x < y requires y > 0 { pick(y, x) == x } proof { auto }
invariant floor(x Int, y Int) { pick(x, y) >= y }`)
	src, _ := projectForTest(t, in)
	if in.Target.Params[0].Name != "result" {
		t.Fatal("derivation renamed the original input")
	}
	standalone := checkedInput(t, string(src))
	if !standalone.ChooseAny || standalone.Entry().Package != "choice" || len(standalone.Proofs) != 0 ||
		len(standalone.Conditions) != 1 || standalone.Conditions[0].Clause == nil {
		t.Fatalf("lost the selection policy or copied more than the definition:\n%s", src)
	}
	assertProjectedRelation(t, standalone, "(=> (and (bvslt x1 x0) (bvsgt x0 "+bits(0)+")) (= x2 x1))")
}

func TestDeriveSpecGuardedSymmetry(t *testing.T) {
	requireSolver(t)
	const prefix = `package choice
synth any func pick(a Int, b Int) Int
law exchange(x Int, y Int) { pick(x, y) == pick(y, x) }
law smaller(x Int, y Int) requires x < y `
	const body = `{ pick(y, x) == x }`
	// Free choices on the diagonal don't break symmetry. Both the guard
	// and the value must be permuted to constrain the other half.
	src, checks := projectForTest(t, checkedInput(t, prefix+body))
	standalone := checkedInput(t, string(src))
	assertProjectedRelation(t, standalone, "(and (=> (bvslt x1 x0) (= x2 x1)) (=> (bvslt x0 x1) (= x2 x0)))")
	if !slices.ContainsFunc(checks, func(q Obligation) bool {
		return q.Kind == "clause" && slices.Equal(q.Premises, []string{"exchange", "smaller"})
	}) {
		t.Fatalf("missing support for the opposite order: %+v", checks)
	}

	// The extra guard leaves distinct negative inputs free as well. The
	// original exchange law is still necessary and no proof is published.
	src, checks = projectForTest(t, checkedInput(t, prefix+"requires y > 0 "+body))
	if src != nil || len(checks) != 0 {
		t.Fatalf("published a partial projection: %s %+v", src, checks)
	}
}
