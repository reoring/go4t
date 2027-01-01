package scalarsynth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
)

func TestCertificatePreservesOriginals(t *testing.T) {
	const original = `law keep(n Int) requires n >= 0 requires n < 3 { copy(n) == n }
proof keep(a) { if a == 0 { refl } else { refl } }`
	const source = `package p
func copy(x Int) Int { x }
law auxiliary(n Int) { copy(n) == n } proof { refl }
` + original
	file, err := parser.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	c := contract{pkg: file.Package, target: file.Decls[0].(*ast.FuncDecl)}
	batch := proofBatch{
		lemmas: file.Decls[1:3],
		facts:  []fact{{law: file.Decls[3].(*ast.LawDecl)}},
		proofs: []*ast.ProofDecl{file.Decls[4].(*ast.ProofDecl)},
	}
	if err := checkScalarSource(c, []byte(source), nil, batch); err != nil {
		t.Fatal(err)
	}
	// Each mutation still leaves a valid ordinary program. In particular,
	// keeping the auxiliary theorem does not preserve the original law.
	for _, change := range []struct{ from, to string }{
		{original, ""},
		{"n >= 0", "n > 0"},
		{"requires n < 3", "&& n < 3"},
		{"else { refl }", "else { auto }"},
		{"proof keep(a) { if a == 0 { refl } else { refl } }", ""},
		{"{ x }", "{ x + 0 }"},
	} {
		changed := strings.Replace(source, change.from, change.to, 1)
		err := checkScalarSource(c, []byte(changed), nil, batch)
		if err == nil || !strings.Contains(err.Error(), "statement preservation") {
			t.Errorf("replacing %q with %q: %v", change.from, change.to, err)
		}
	}
}

func TestCertificateRejectsSiblingRewrite(t *testing.T) {
	const source = `package p
func twice(x Int) Int { x + x }
law first(x Int) { twice(x) == x + x } proof { refl }
law other(x Int) { twice(x) == x + x } proof { if x < 0 { rewrite first(x) { refl } } else { refl } }`
	file, err := parser.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	c := contract{pkg: file.Package, target: file.Decls[0].(*ast.FuncDecl)}
	batch := proofBatch{
		facts:  []fact{{law: file.Decls[1].(*ast.LawDecl)}, {law: file.Decls[3].(*ast.LawDecl)}},
		proofs: []*ast.ProofDecl{file.Decls[2].(*ast.ProofDecl), file.Decls[4].(*ast.ProofDecl)},
	}
	if err := checkScalarSource(c, []byte(source), map[string]string{"other": "other"}, batch); err != nil {
		t.Fatalf("defining lemma should remain available: %v", err)
	}
	independent := map[string]string{"first": "first", "other": "other"}
	err = checkScalarSource(c, []byte(source), independent, batch)
	if err == nil || !strings.Contains(err.Error(), "other cannot rewrite invariant first") {
		t.Fatalf("nested sibling rewrite escaped isolation: %v", err)
	}
}

func TestCertificateChecksAuthoredProofFirst(t *testing.T) {
	// Both a binder and an authored law occupy the generator's preferred
	// names. Neither a generated proof nor a false invariant may mask absurd.
	in := checkedInput(t, `package p
synth func zero(x Int) Int
law keep(chosen Int) { (zero(chosen) == 0) == true }
law _result_keep(x Int) { zero(x) == 0 } proof { absurd }
invariant wrong(x Int) { zero(x) != 0 }`)
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	var checks []Obligation
	source, err := certify(r, &expr{Op: "const", Type: "Int"}, &checks)
	var f *synth.Failure
	if source != nil || !errors.As(err, &f) || f.Defined || f.Outcome != "UNKNOWN" || !strings.Contains(err.Error(), "absurd:") || len(checks) != 0 {
		t.Fatalf("failed defining proof was bypassed: %v, checks %v", err, checks)
	}
}

func TestCertificateReplaysFrozenChoice(t *testing.T) {
	requireSolver(t)
	in := checkedInput(t, `package p
synth any func pick(a Int, b Int) Int
law selective(x Int, y Int) { (pick(x, y) == x) || (pick(x, y) == y) }
invariant right(y Int, x Int) requires x == 1 requires y == 2 { pick(x, y) == y }`)
	r, err := lowerInput(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	e := &expr{Op: "field", Type: "Int"}
	var checks []Obligation
	source, err := certify(r, e, &checks)
	var f *synth.Failure
	if source != nil || !errors.As(err, &f) || !f.Defined || f.Outcome != "COUNTEREXAMPLE" || !strings.Contains(err.Error(), "inputs=[1 2] actual=1") {
		t.Fatalf("expected the frozen left projection to violate right: %v", err)
	}
	if in.Target.Body != nil || e.Value([]int64{1, 2}) != 1 {
		t.Fatal("certification changed the input or the chosen behavior")
	}
}
