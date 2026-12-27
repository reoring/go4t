package laws

import (
	"os/exec"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func scalarGoal(t *testing.T, p *types.Program, name string) lawGoal {
	t.Helper()
	law, err := newEvaluator(p).extractLaw(name)
	if err != nil {
		t.Fatal(err)
	}
	return law
}

func TestScalarSMTZ3(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	p := loadSource(t, `package main
alias Count = Int
law wraps() { 9223372036854775807 + 1 == -9223372036854775808 }
law overflow(n Count) { (n + 1 < n) == (n == 9223372036854775807) }
law negation(n Int) requires n == -9223372036854775808 { -n == n }
law monotone(n Int) requires n != 9223372036854775807 { n + 1 > n }
law guarded(flag Bool, n Int) requires !flag || n >= 0 { (if flag { n } else { 0 }) >= 0 }
law boolOrder(a Bool, b Bool) { ((a < b) == (!a && b)) && ((a >= b) == (a || !b)) }
law difference(x0 Int, x1 Int) { (x1 - x0 == 0) == (x0 == x1) }
law badIncrement(n Int) { n + 1 > n }
law badBound(n Int) requires n >= 0 { n * 2 >= n }
law badBool(a Bool, b Bool) { (a <= b) == (a < b) }
law impossible(n Int) requires 2 * n == 1 { n == n + 1 }
`)
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"wraps", true}, {"overflow", true}, {"negation", true}, {"monotone", true},
		{"guarded", true}, {"boolOrder", true}, {"difference", true},
		{"badIncrement", false}, {"badBound", false}, {"badBool", false}, {"impossible", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := proveScalarSMT(p, scalarGoal(t, p, tc.name)); got != tc.want {
				t.Fatalf("proved = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestScalarSMTUnsupported(t *testing.T) {
	p := loadSource(t, `package main
extern func foreign(n Int) Int = "example.invalid/foreign".Read
law external(n Int) { foreign(n) == foreign(n) }
law division(n Int) { n / 1 == n }
law remainder(n Int) requires n % 2 == 0 { n == n }
law dead(n Int) { (if true { n } else { n / 0 }) == n }
law shorted(n Int) { true || (n / 0 == 0) }
law shadow(n Int) { { let n = 1; n } == n }
law unused(s String) { true }
law strings() { ("a" < "b") == true }
`)
	for name := range p.Laws {
		if _, _, ok := newEvaluator(p).scalarFormula(scalarGoal(t, p, name)); ok {
			t.Errorf("translated unsupported law %s", name)
		}
	}
}

func TestScalarSMTRejectsPreludeOverride(t *testing.T) {
	file, err := parser.Parse(`package prelude
class Eq[A] { eq(a A, b A) Bool }
instance Eq[Int] { eq(a, b) { false } }
law overridden(n Int) { (n == n) == true }
`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := types.Check([]*ast.Module{{Path: t.TempDir(), ImportPath: "std/prelude", Name: "prelude", Files: []*ast.File{file}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := newEvaluator(p).scalarFormula(scalarGoal(t, p, "overridden")); ok {
		t.Fatal("assumed ordinary Int equality for a replacement Eq instance")
	}
}

func TestScalarSMTUnavailable(t *testing.T) {
	p := loadSource(t, `package main
law identity(n Int) { n + 1 - 1 == n }
`)
	t.Setenv("PATH", t.TempDir())
	if proveScalarSMT(p, scalarGoal(t, p, "identity")) {
		t.Fatal("accepted a proof without a solver")
	}
}
