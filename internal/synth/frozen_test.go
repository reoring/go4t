package synth

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func TestFrozenCutAndProof(t *testing.T) {
	const base = `package gate
type Seen = { a: Bool, b: Bool }
func decide(o Seen) Bool {
  match (match o.a { false => false; true => true }) { false => false; true => true }
}
law copy(o Seen) { decide(o) == o.a } proof { match o { Seen(a, b) => match a } }
`
	// The independent statement and its separately bound proof can straddle
	// the defining law. Neither their positions nor comments are frozen.
	const claim = `law disabled(o Seen) requires !o.a { !decide(o) }`
	final := strings.Replace(base, "law copy", "proof disabled(x) { refl }\n// definition\nlaw copy", 1) + claim
	obligations := map[string]bool{"disabled": true}
	if err := checkFrozen([]byte(base), []byte(final), obligations); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{"match o.a", "match o.b"},
		{"match a }", "match a { false => refl; true => refl } }"},
		{"decide(o) == o.a", "decide(o) == o.b"},
		{"law copy", "law extra() { true } proof { refl }\nlaw copy"},
	} {
		changed := strings.Replace(final, tc.from, tc.to, 1)
		err := checkFrozen([]byte(base), []byte(changed), obligations)
		if err == nil || !strings.Contains(err.Error(), "frozen declaration") {
			t.Errorf("replaced %q with %q: got %v", tc.from, tc.to, err)
		}
	}
}

func TestFrozenPredicateStatementPreservation(t *testing.T) {
	const signature = "synth func decide(o Seen) Action"
	const predicate = "match decide(o) { Grant => false; Deny => true }"
	const input = `package gate
type Seen = { a: Bool, b: Bool }
type Action = Grant | Deny
` + signature + `
law safe(o Seen) requires !o.a requires o.b { ` + predicate + ` } proof { refl }
law denied(o Seen) { decide(o) == Deny } proof {
  match o { Seen(x, y) => if x { refl } else { refl } }
}`
	original, err := parser.ParseSynth(input)
	if err != nil {
		t.Fatal(err)
	}
	final := strings.Replace(input, signature, "func decide(o Seen) Action { Deny }", 1)
	if err := checkCandidate(original, []byte(final), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{predicate, "(" + predicate + ") == true"},
		{"!o.a", "o.a"},
		{"requires o.b", "&& o.b"},
		{"match decide(o)", "match Deny"},
		{"Grant => false", "Grant => true"},
		{"Grant => false; Deny => true", "Deny => true; Grant => false"},
		{"Grant => false", "Grant if o.b => false"},
		{"Seen(x, y)", "Seen(x, _)"},
		{"match o {", "match (o) {"},
		{"if x", "if y"},
		{"else { refl }", "else { auto }"},
	} {
		changed := strings.Replace(final, tc.from, tc.to, 1)
		err := checkCandidate(original, []byte(changed), nil)
		if err == nil || !strings.Contains(err.Error(), "statement preservation") {
			t.Errorf("replaced %q with %q: got %v", tc.from, tc.to, err)
		}
	}
}

func TestFrozenSpecificationHelper(t *testing.T) {
	const input = `package gate
type Seen = { ready: Bool, revoked: Bool, logged: Bool }
type Action = Grant | Deny
synth func decide(o Seen) Action
rules decide(o Seen) {
  disabled: o.revoked => Deny
  pending: !o.ready => Deny
  grant: !o.revoked && o.ready => Grant
}
func active(x Seen) Bool { x.ready && !x.revoked }
invariant enabled(v Seen) requires active(v) requires v.ready { decide(v) == Grant }
`
	table, err := Analyze(input)
	if err != nil {
		t.Fatal(err)
	}
	out, evidence, err := EmitWithPlan(table, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence.Obligations) != 1 || evidence.Obligations[0].Premises != 2 || evidence.Obligations[0].Examined != 1 {
		t.Fatalf("guard did not pin the decision: %+v", evidence)
	}
	// A stronger precondition still proves the law, but cannot be substituted
	// for the helper the author supplied.
	changed := strings.Replace(string(out), "x.ready && !x.revoked", "x.ready && !x.revoked && x.logged", 1)
	if err := checkCandidate(table.File, []byte(changed), table.rules); err == nil || !strings.Contains(err.Error(), "statement preservation") {
		t.Fatalf("helper changed without detection: %v", err)
	}

	bad, err := Analyze(strings.Replace(input, "== Grant", "== Deny", 1))
	if err != nil {
		t.Fatal(err)
	}
	rejected, evidence, err := EmitWithPlan(bad, false)
	var failure *Failure
	if rejected != nil || !errors.As(err, &failure) || failure.Outcome != "COUNTEREXAMPLE" {
		t.Fatalf("expected replay against the named guard: %v", err)
	}
	r := evidence.Obligations[0]
	if !r.Input["ready"] || r.Input["revoked"] || r.Input["logged"] || r.Actual != "Grant" {
		t.Fatalf("unexpected witness: %+v", r)
	}
}

func TestFrozenNestedRewrite(t *testing.T) {
	const base = `package gate
type Seen = { a: Bool }
func allow(o Seen) Bool { true }
law known(o Seen) { allow(o) == true } proof { refl }
`
	const final = base + `law left(o Seen) { allow(o) } proof { refl }
law right(o Seen) { allow(o) } proof {
  match o { Seen(a) => if a { rewrite left(o) { refl } } else { refl } }
}`
	original, err := parser.Parse(final)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCandidate(original, []byte(final), nil); err != nil {
		t.Fatalf("the ordinary checker should allow a proved rewrite: %v", err)
	}
	obligations := map[string]bool{"left": true, "right": true}
	if err := checkFrozen([]byte(base), []byte(final), obligations); err == nil || !strings.Contains(err.Error(), "right cannot rewrite obligation left") {
		t.Fatalf("expected a sibling dependency diagnostic, got %v", err)
	}
	defining := strings.Replace(final, "rewrite left(o)", "rewrite known(o)", 1)
	if err := checkFrozen([]byte(base), []byte(defining), obligations); err != nil {
		t.Fatalf("defining lemma should remain available: %v", err)
	}
	if err := checkCandidate(original, []byte(defining), nil); err == nil || !strings.Contains(err.Error(), "statement preservation") {
		t.Fatalf("changed an authored rewrite target: %v", err)
	}
}

func TestFrozenAutoCannotUseSibling(t *testing.T) {
	// Exercise the ordinary checker in isolation from the finite grammar:
	// no finite number of constructor splits replaces this induction lemma.
	// "map" also forces qualification of a name shared with the prelude.
	const base = `package gate
func keep(x Bool) Bool { x }
law keepValue(x Bool) { keep(x) == x } proof { refl }
`
	const final = base + `law map(xs List[Int]) { append(xs, Nil) == xs } proof { induction xs }
law other(xs List[Int]) { append(xs, Nil) == xs } proof { auto }`
	original, err := parser.Parse(final)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCandidate(original, []byte(final), nil); err != nil {
		t.Fatalf("ordinary auto should use the induction lemma: %v", err)
	}
	err = checkFrozen([]byte(base), []byte(final), map[string]bool{"map": true, "other": true})
	if err == nil || !strings.Contains(err.Error(), "law other") {
		t.Fatalf("expected auto to fail in isolation: %v", err)
	}
}

func TestGeneratedFuelFailure(t *testing.T) {
	// Bare inner matches keep this real proof small in source while its
	// 14,400 independent leaves exhaust the ordinary shared proof reserve.
	var keys, arms []string
	for i := range 120 {
		key := fmt.Sprintf("K%d", i)
		keys = append(keys, key)
		arms = append(arms, key+" => match y")
	}
	const signature = "synth func always(x Key, y Key) Bool"
	input := "package gate\ntype Key = " + strings.Join(keys, " | ") + "\n" + signature + "\nlaw both(x Key, y Key) { always(x, y) == true }"
	proof := " proof { match x { " + strings.Join(arms, "; ") + " } }"
	source := []byte(strings.Replace(input, signature, "func always(x Key, y Key) Bool { true }", 1) + proof)
	original, err := parser.ParseSynth(input)
	if err != nil {
		t.Fatal(err)
	}
	authored, err := parser.ParseSynth(input + proof)
	if err != nil {
		t.Fatal(err)
	}
	err = checkCandidate(original, source, nil)
	if !generatedFuelFailure(err, source, original) {
		t.Fatalf("expected generated proof exhaustion, got %v", err)
	}
	if generatedFuelFailure(err, source, authored) {
		t.Fatal("would retry an authored proof")
	}
	var diagnostic *types.Error
	if !errors.As(err, &diagnostic) {
		t.Fatal(err)
	}
	lookalike := &types.Error{Pos: diagnostic.Pos, End: diagnostic.End, Msg: diagnostic.Msg}
	if generatedFuelFailure(lookalike, source, original) {
		t.Fatal("an identical message without a checker fuel cause authorized a retry")
	}
}
