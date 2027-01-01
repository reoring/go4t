package scalarsynth

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/synth"
)

func rejectRecheck(t *testing.T, in *synth.Input, depth int, source, ir, spec []byte, phase, detail string) {
	t.Helper()
	checks, err := Recheck(context.Background(), in, depth, source, ir, spec)
	var f *synth.Failure
	if checks != nil || !errors.As(err, &f) || f.Phase != phase || !strings.Contains(err.Error(), detail) {
		t.Fatalf("expected %s failure containing %q and no evidence, got %v, %v", phase, detail, checks, err)
	}
}

func TestRecheckUsesSavedAnyChoice(t *testing.T) {
	requireSolver(t)
	// Synthesis picks the left projection, which violates this invariant.
	// A previously selected right projection is nevertheless fully valid.
	in := checkedInput(t, choose+`invariant right(x Int, y Int) { choose(x, y) == y }`)
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	right := &expr{Op: "field", Type: "Int", N: 1}
	source, err := certify(r, right, new([]Obligation))
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := projectForTest(t, in)
	encoded := func(e *expr) []byte {
		t.Helper()
		data, err := encode(r.definitions, e)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	ir := encoded(right)
	// The IR is independently decoded and compared over all inputs, not
	// compared byte-for-byte with a new serialization of the source tree.
	plusZero := encoded(&expr{Op: "+", Type: "Int", A: right, B: &expr{Op: "const", Type: "Int"}})
	for _, data := range [][]byte{ir, plusZero} {
		checks, err := Recheck(context.Background(), in, 0, source, data, spec)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		for _, q := range checks {
			kinds = append(kinds, q.Kind)
		}
		if !slices.Equal(kinds, []string{"definition", "spec-to-laws", "laws-to-spec", "clause", "independent", "source-ir"}) || checks[4].Subject != "right" {
			t.Fatalf("unexpected checks for frozen choice: %+v", checks)
		}
	}
	left := encoded(&expr{Op: "field", Type: "Int"})
	rejectRecheck(t, in, 0, source, left, spec, "ir", "source and IR differ")
	rejectRecheck(t, in, 0, source, bytes.Replace(ir, []byte(`"name": "a"`), []byte(`"name": "x"`), 1), spec, "ir", "input 0")
	change := func(value string) []byte {
		return bytes.Replace(source, []byte("\n  b\n}"), []byte("\n  "+value+"\n}"), 1)
	}
	rejectRecheck(t, in, 0, change("a"), left, spec, "obligations", "invariant right")
	rejectRecheck(t, in, 0, change("0"), ir, spec, "definition", "INVALID")
	unique := checkedInput(t, strings.Replace(choose, "synth any", "synth", 1))
	rejectRecheck(t, unique, 0, source, ir, spec, "uniqueness", "INVALID")
}

func TestRecheckPreservesProofsAndSpec(t *testing.T) {
	requireSolver(t)
	in := checkedInput(t, `package keep
synth func zero(x Int) Int
law alwaysZero(n Int) { zero(n) == 0 } proof { refl }
law smallValue(n Int) requires n >= 0 requires n < 3 { zero(n) == 0 }`)
	out := accepted(t, in)
	// A private lemma, or another proof which could also succeed, does not
	// discharge the requirement to preserve the original statements.
	missing, _, ok := bytes.Cut(out.Source, []byte("\n\nlaw smallValue("))
	if !ok {
		t.Fatalf("missing original law in %s", out.Source)
	}
	for name, source := range map[string][]byte{
		"missing law":     missing,
		"extra law":       append(out.Source, []byte("\nlaw extra(n Int) { zero(n) == 0 }\n")...),
		"guard":           bytes.ReplaceAll(out.Source, []byte("n >= 0"), []byte("n > 0")),
		"authored proof":  bytes.Replace(out.Source, []byte("refl"), []byte("auto"), 1),
		"auxiliary lemma": bytes.ReplaceAll(out.Source, []byte("_result_"), []byte("_renamed_")),
	} {
		t.Run(name, func(t *testing.T) {
			rejectRecheck(t, in, 0, source, out.IR, out.Spec, "source", "statement preservation")
		})
	}
	for _, spec := range [][]byte{nil, {}, bytes.TrimSpace(out.Spec), bytes.ReplaceAll(out.Spec, []byte(">="), []byte(">"))} {
		rejectRecheck(t, in, 0, out.Source, out.IR, spec, "spec", "INVALID")
	}
}

func TestRecheckRejectsInvalidBodiesBeforeSolving(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	in := checkedInput(t, choose)
	body := func(s string) []byte {
		return []byte("package choices\n\nfunc choose(a Int, b Int) Int {\n  " + s + "\n}\n")
	}
	for _, depth := range []int{-1, MaxDepth + 1} {
		rejectRecheck(t, in, depth, body("b"), nil, nil, "input", "depth")
	}
	for _, replacement := range []string{"other(a Int, b Int) Int", "choose(b Int, a Int) Int", "choose(a Int, b Int) Bool"} {
		source := bytes.Replace(body("b"), []byte("choose(a Int, b Int) Int"), []byte(replacement), 1)
		rejectRecheck(t, in, 0, source, nil, nil, "source", "signature")
	}
	rejectRecheck(t, in, 0, body("if a < b { a } else { b }"), nil, nil, "source", "depth")
	rejectRecheck(t, in, MaxDepth, body(strings.Repeat("-", 4096)+"b"), nil, nil, "source", "BOUNDED")
	rejectRecheck(t, in, 0, body("let x = b; x"), nil, nil, "source", "single expression")
	for _, s := range []string{
		"true", "a + 0", "a * b", "choose(a, b)", "if a <= b { a } else { b }",
		"if a < b { a } else { let x = b; x }", "if a < b { a } else { 1 }",
	} {
		rejectRecheck(t, in, MaxDepth, body(s), nil, nil, "source", "UNSUPPORTED")
	}
	rejectRecheck(t, in, 0, body("b"), nil, nil, "definition", "z3")
}

func TestScalarIRRejectsDeepSharedTerms(t *testing.T) {
	c := contract{name: "pick", args: []string{"a", "b"}, result: "i64"}
	root := &expr{Op: "field", Type: "Int"}
	guard := &expr{Op: "const", Type: "Bool"}
	// Both edges point to the previous node. Inlining this graph to check
	// depth would require an exponential number of visits.
	for range 64 {
		root = &expr{Op: "ite", Type: "Int", A: guard, B: root, C: root}
	}
	data, err := encode(c, root)
	if err != nil {
		t.Fatal(err)
	}
	source := []byte("package choice\nfunc pick(a Int, b Int) Int { a }")
	if _, err := compareIR(c, source, data); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("deep shared graph: %v", err)
	}
}
