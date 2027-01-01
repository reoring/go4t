package scalarsynth

import (
	"context"
	"math"
	"testing"
)

func TestSelectPairedChoices(t *testing.T) {
	requireSolver(t)
	// Both projections are locally legal, but only the wrapping sum works
	// in both orders for all inputs at depth zero.
	in := checkedInput(t, `package choice
synth any func pick(a Int, b Int) Int
law permute(x Int, y Int) { pick(y, x) == pick(x, y) }
law allowed(y Int, x Int) { (pick(x, y) == x) || (pick(x, y) == y) || (pick(x, y) == x + y) }`)
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	var checks []Obligation
	e, err := selectBody(r.definitions, r.chooseAny, 0, &checks)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]int64{{3, 5}, {5, 3}, {math.MaxInt64, 1}} {
		if got, want := e.Value(args), args[0]+args[1]; got != want {
			t.Errorf("pick%v = %d, want %d", args, got, want)
		}
	}
}

func TestSelectAlternativesOutsideGrammar(t *testing.T) {
	requireSolver(t)
	// The second solution needs a patch, not a different depth-zero leaf.
	// In the paired case it must change both orders of a non-diagonal input.
	rejectScalar(t, `spec flag(x Int) Bool { result == false || x == 3 }`,
		0, "UNDERSPECIFIED", "flag(3): candidate1=false candidate2=true")
	rejectScalar(t, `package choice
synth func pick(a Int, b Int) Int
law permute(x Int, y Int) { pick(y, x) == pick(x, y) }
spec pick(x Int, y Int) Int { result == x + y || (x + y == 3 && result == 17) }`,
		0, "UNDERSPECIFIED", "candidate1=3 candidate2=17")
}
