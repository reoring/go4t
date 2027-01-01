package scalarsynth

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/verify/smt"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".gt")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func checkedInput(t *testing.T, source string) *synth.Input {
	t.Helper()
	f, err := parser.ParseSynth(source)
	if err != nil {
		t.Fatal(err)
	}
	in, err := synth.CheckInput(f)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func requireSolver(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("scalar synthesis requires Z3")
	}
}

func accepted(t *testing.T, in *synth.Input) *Result {
	t.Helper()
	out, err := Synthesize(context.Background(), in, MaxDepth)
	if err != nil {
		t.Fatal(err)
	}
	if in.Target.Body != nil {
		t.Fatal("synthesis mutated the input signature")
	}
	kinds := make(map[string]int)
	for _, check := range out.Checks {
		kinds[check.Kind]++
	}
	unique := 1
	if in.ChooseAny {
		unique = 0
	}
	if kinds["definition"] != 1 || kinds["source-ir"] != 1 || kinds["uniqueness"] != unique {
		t.Fatalf("missing or unjustified checks: %v", kinds)
	}
	if len(out.Spec) > 0 && (kinds["laws-to-spec"] != 1 || kinds["spec-to-laws"] != 1) {
		t.Fatalf("spec without equivalence checks: %v", kinds)
	}
	checks, err := Recheck(context.Background(), in, MaxDepth, out.Source, out.IR, out.Spec)
	if err != nil || !reflect.DeepEqual(checks, out.Checks) {
		t.Fatalf("rechecking %s: %v\nchecks: %+v\nwant: %+v", in.Target.Name, err, checks, out.Checks)
	}
	return out
}

func rejectScalar(t *testing.T, src string, depth int, outcome string, details ...string) {
	t.Helper()
	out, err := Synthesize(context.Background(), checkedInput(t, src), depth)
	var why *synth.Failure
	if out != nil || !errors.As(err, &why) || why.Outcome != outcome {
		t.Fatalf("expected %s without artifacts, got %v, %v", outcome, out, err)
	}
	for _, detail := range details {
		if !strings.Contains(err.Error(), detail) {
			t.Fatalf("expected %q in %v", detail, err)
		}
	}
	t.Log(err)
}

const smaller = `package order
synth func pick(x Int, y Int) Int
law permute(x Int, y Int) { pick(y, x) == pick(x, y) }
law bounded(y Int, x Int) { pick(x, y) <= x }
law oneOf(x Int, y Int) { (pick(x, y) == x) || (pick(x, y) == y) }`

func TestScalarExtrema(t *testing.T) {
	requireSolver(t)
	for _, tc := range []struct {
		name, source, bound, order, first, swap string
	}{
		{"maximum", fixture(t, "maximum"), "result >= b", "bvsgt", "upperBound", "commutative"},
		{"renamed minimum", smaller, "result <= y", "bvslt", "bounded", "permute"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := checkedInput(t, tc.source)
			out := accepted(t, in)
			found := false
			for _, check := range out.Checks {
				if check.Kind == "clause" && check.Subject == tc.bound {
					found = slices.Contains(check.Premises, tc.first) && slices.Contains(check.Premises, tc.swap)
				}
				if r := smt.Solve(context.Background(), check.Formula); r.Status != smt.UNSAT {
					t.Fatalf("replay %s: %+v", check.Kind, r)
				}
			}
			if !found {
				t.Fatalf("missing bound provenance: %s, %+v", out.Spec, out.Checks)
			}
			rebuilt := accepted(t, checkedInput(t, string(out.Spec)))
			c := contract{ctx: context.Background(), name: in.Target.Name, args: []string{in.Target.Params[0].Name, in.Target.Params[1].Name}, result: "i64"}
			// Check behavior, not a specific branch orientation or DAG.
			for _, data := range [][]byte{out.IR, rebuilt.IR} {
				if err := verifyIR(c, out.Source, data, new([]Obligation)); err != nil {
					t.Fatal(err)
				}
			}
			term, err := sourceBodyTerm(c, out.Source)
			if err != nil {
				t.Fatal(err)
			}
			if got := query(c, 0, "(distinct "+term+" (ite ("+tc.order+" x0 x1) x0 x1))"); got.Status != smt.UNSAT {
				t.Fatalf("wrong extremum: %+v", got)
			}
			t.Logf("%d refutations replayed; single-file spec reproduced behavior", len(out.Checks))
		})
	}
}

func TestScalarGuardedProjectionAndConstant(t *testing.T) {
	requireSolver(t)
	for _, source := range []string{
		`spec positive(x Int) Int { 0 < x => result == x; x <= 0 => result == 0 }`,
		`spec negative(x Int) Int { x < 0 => result == x; 0 <= x => result == 0 }`,
	} {
		in := checkedInput(t, source)
		out := accepted(t, in)
		if len(out.Spec) == 0 {
			t.Fatalf("missing pointwise spec for %s", source)
		}
	}
}

func TestScalarGuardedResults(t *testing.T) {
	requireSolver(t)
	for _, name := range []string{"between", "clamp", "saturatingAdd"} {
		t.Run(name, func(t *testing.T) {
			in := checkedInput(t, fixture(t, name))
			out := accepted(t, in)
			if len(out.Spec) == 0 {
				t.Fatal("lost pointwise definition")
			}
		})
	}
}

const choose = `package choices
synth any func choose(a Int, b Int) Int
spec choose(left Int, right Int) Int { result == left || result == right }
`

func TestScalarFreezesChoice(t *testing.T) {
	requireSolver(t)
	in := checkedInput(t, choose)
	out := accepted(t, in)
	if again := accepted(t, in); !bytes.Equal(again.Source, out.Source) || !bytes.Equal(again.IR, out.IR) {
		t.Fatal("repeated synthesis changed a frozen choice")
	}
	c := contract{ctx: context.Background(), name: "choose", args: []string{"a", "b"}, result: "i64"}
	right, err := encode(c, &expr{Op: "field", Type: "Int", N: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyIR(c, out.Source, right, new([]Obligation)); err == nil {
		t.Fatal("accepted another legal projection after selecting the left operand")
	}
	checked := accepted(t, checkedInput(t, choose+`invariant left(x Int, y Int) { choose(x, y) == x }`))
	if !bytes.Equal(out.IR, checked.IR) || !slices.ContainsFunc(checked.Checks, func(c Obligation) bool { return c.Kind == "independent" && c.Subject == "left" }) {
		t.Fatal("independent requirement missing or changed the selected function")
	}
	rejectScalar(t, choose+`invariant right(x Int, y Int) { choose(x, y) == y }`, 3, "COUNTEREXAMPLE", "right")
	paired := checkedInput(t, choose+`law swap(x Int, y Int) { choose(x, y) == choose(y, x) }`)
	symmetric := accepted(t, paired)
	if symmetric.Spec != nil {
		t.Fatal("published pointwise selectivity as an equivalent definition of symmetric choice")
	}
	rejectRecheck(t, paired, MaxDepth, symmetric.Source, symmetric.IR, []byte{}, "spec", "INVALID")
	rejectRecheck(t, paired, MaxDepth, symmetric.Source, symmetric.IR, out.Spec, "spec", "INVALID")
}

func TestScalarRejectsUnsoundConclusions(t *testing.T) {
	requireSolver(t)
	src := fixture(t, "maximum")
	for _, remove := range []string{"commutative", "upperBound"} {
		lines := strings.Split(src, "\n")
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "law "+remove+"(") })
		rejectScalar(t, strings.Join(lines, "\n"), 3, "UNDERSPECIFIED", "maximum(1, 2)")
	}
	rejectScalar(t, `spec broken(x Int) Int { x == 0 => result == 0; x == 0 => result == 1 }`, 3, "CONFLICT", "0")
	rejectScalar(t, fixture(t, "abs"), 3, "CONFLICT", "-9223372036854775808")
	rejectScalar(t, src, 0, "BOUNDED")
	rejectScalar(t, `spec f(x Int) Int { x < x => result == x }`, 3, "INVALID")
	rejectScalar(t, `package p
synth func f(x Int) Int
law nested(x Int) { f(f(x)) == x }`, 3, "UNSUPPORTED")
}

func TestScalarUnavailableAndCancelled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	src := `spec f(x Int) Int { result == x }`
	rejectScalar(t, src, 3, "UNKNOWN", "z3")
	rejectScalar(t, src, -1, "INVALID")
	rejectScalar(t, src, 4, "INVALID")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := Synthesize(ctx, checkedInput(t, src), 3)
	if out != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation returned %v: %v", out, err)
	}
}

func TestScalarDoesNotDropUnsupportedDefinitions(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, source := range []string{
		`package p
//go4t:stage ignored gate.gt
spec f(x Int) Int { result == x }`,
		`package p
synth func f(x Int) Int
law div(x Int) { f(x) == x / 2 }`,
		`package p
synth func f(x Int) Int
func g(x Int) Int { x }
law other(x Int) { f(x) == g(x) }`,
		`package p
synth func f(x Int, y Int) Int
law coupled(a Int, b Int) { (f(a,b) == a) || (f(b,a) == b) }`,
	} {
		rejectScalar(t, source, MaxDepth, "UNSUPPORTED")
	}
}
