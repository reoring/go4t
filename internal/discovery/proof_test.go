package discovery

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/laws"
	v "github.com/reoring/go4t/verify/discovery"
)

func proofModel(t *testing.T, source, allowed string) *symbolic.Model {
	t.Helper()
	m, err := symbolic.LoadTransitions(context.Background(), map[string][]byte{"model.gt": []byte(source)}, "test", allowed)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Read the actual files as a consumer would, without invoking the planner again.
func proofAccepted(t *testing.T, m *symbolic.Model, l v.Law, limit int) []plan {
	t.Helper()
	ctx := context.Background()
	w := &v.Work{Limits: v.Limits{Proofs: limit}}
	got, err := plans(ctx, m, l, 4, w)
	if err != nil || len(got) == 0 {
		t.Fatalf("%s after %d attempts: plans=%d err=%v", l.Kind, w.Proofs, len(got), err)
	}
	var shorthand, explicit bool
	for _, candidate := range got {
		file, p, err := m.TypeProof(ctx, candidate.Source)
		if err != nil {
			t.Fatal(err)
		}
		compact := false
		for _, decl := range file.Decls {
			if proof, ok := decl.(*ast.ProofDecl); ok {
				ast.Walk(proof.Body, func(n ast.Node) {
					switch x := n.(type) {
					case *ast.TAuto, *ast.TSample:
						t.Fatalf("non-native evidence: %T", x)
					case *ast.TMatch:
						compact = compact || x.Bare
					}
				})
			}
		}
		shorthand = shorthand || compact
		explicit = explicit || !compact
		if failures := laws.CheckProgram(p); len(failures) != 0 {
			t.Fatalf("recheck: %v\n%s", failures, candidate.Source)
		}
		if candidate.Cost.Bytes != len(candidate.Source) {
			t.Fatalf("reported %d bytes for %d-byte file", candidate.Cost.Bytes, len(candidate.Source))
		}
	}
	if len(got) > 1 && (!shorthand || !explicit) {
		t.Fatalf("%s: missing distinct split alternatives", l.Kind)
	}
	return got
}

func proofStuck(t *testing.T, m *symbolic.Model, l v.Law) {
	t.Helper()
	got, err := plans(context.Background(), m, l, 4, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(got) != 0 {
		t.Fatalf("expected no proof, not a refutation: %d plans, %v", len(got), err)
	}
}

func TestPlansWrappingAndFlow(t *testing.T) {
	m := proofModel(t, `package ledger
 type State = {x: Int, y: Int}
 type Event = Add | Take | Wait
 func initial() State { State(7, 5) }
 func step(s State, e Event) State {
   match e {
     Add => s{x: s.x + 2, y: s.y + 2}
     Take => s{x: s.x - 2, y: s.y - 2}
     Wait => s
   }
 }
`, "")
	conserved := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}, {Field: 1, Coefficient: -1}}, Level: 2}
	modular := v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 0, Coefficient: math.MinInt64}}, Level: math.MinInt64}
	flow := v.Law{Kind: v.Balance, Terms: []v.Term{{Field: 0, Coefficient: 1}}, Level: 7, Flow: []int64{2, -2, 0}}
	for _, l := range []v.Law{conserved, modular, flow} {
		choices := proofAccepted(t, m, l, 2)
		if len(choices) != 2 {
			t.Fatalf("%s missing checked event split alternative", l.Kind)
		}
		for _, candidate := range choices {
			if candidate.Cost.Branches != len(m.Events) {
				t.Fatalf("%s event coverage: %+v", l.Kind, candidate.Cost)
			}
		}
	}
	proofAccepted(t, m, conserved, 1)
	flow.Flow[1] = 2
	proofStuck(t, m, flow)
	conserved.Level++
	proofStuck(t, m, conserved)
}

func TestPlansEqualityInsideStep(t *testing.T) {
	// There is no allowed predicate. Each reset uses the equality established
	// by its own branch, which cannot rewrite the sides of a raw Int equation.
	const model = `package conditional
 type State = {x: Int, y: Int, n: Int}
 type Event = Reset | Tick
 func initial() State { State(0, -9223372036854775808, 0) }
 func step(s State, e Event) State {
   match e {
     Reset => s{
       x: if s.x == 0 { 0 } else { s.x },
       y: if 2 * s.y == 0 { 0 } else { s.y },
       n: if s.n == 0 { 0 } else { s.n }
     }
     Tick => s{n: s.n + 1}
   }
 }
`
	m := proofModel(t, model, "")
	modular := v.Law{Kind: v.Modular, Terms: []v.Term{{Field: 1, Coefficient: 2}}}
	for _, l := range []v.Law{
		{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}},
		modular,
		{Kind: v.Balance, Terms: []v.Term{{Field: 2, Coefficient: 1}}, Flow: []int64{0, 1}},
	} {
		proofAccepted(t, m, l, 2)
	}
	// 4*y == 0 need not imply 2*y == 0 in wrapping arithmetic.
	proofStuck(t, proofModel(t, strings.Replace(model, "2 * s.y", "4 * s.y", 1), ""), modular)
}

func TestPlansAllowedEquality(t *testing.T) {
	const model = `package restricted
 type State = {x: Int}
 type Event = Reset | Keep | Denied
 func initial() State { State(7) }
 func allowed(s State, e Event) Bool {
   match e { Reset => s.x == 0 | Keep => true | Denied => false }
 }
 func step(s State, e Event) State {
   match e { Reset => State(0) | Keep => s | Denied => State(42) }
 }
`
	l := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}, Level: 7}
	proofAccepted(t, proofModel(t, model, "allowed"), l, 2)
	proofStuck(t, proofModel(t, model, ""), l)
}

func TestPlansAffine(t *testing.T) {
	const model = `package offset
 type State = {x: Int, y: Int}
 type Event = Copy | Shift
 func initial() State { State(0, 7) }
 func step(s State, e Event) State {
   match e { Copy => State(s.y, 2 * s.y + 7) | Shift => s{x: s.x + 1, y: s.y + 2} }
 }
`
	l := v.Law{Kind: v.Affine, Terms: []v.Term{{Field: 0, Coefficient: 2}, {Field: 1, Coefficient: -1}}, Level: -7}
	m := proofModel(t, model, "")
	// Copy establishes the relation. Shift needs the induction premise.
	proofAccepted(t, m, l, 2)
	proofStuck(t, proofModel(t, strings.Replace(model, "s.y + 2", "s.y + 3", 1), ""), l)
	l.Kind = v.Conservation
	proofStuck(t, m, l)
}

func TestPlansGuarded(t *testing.T) {
	// Phase deliberately has no Eq instance. The initial state is inactive
	// and off-level; Recover enters and Shift must preserve the relation.
	const model = `package recovery
 type Phase = Cold | Live
 type State = {ready: Bool, phase: Phase, x: Int, y: Int}
 type Event = Recover | Shift | Fault
 func initial() State { State(false, Live, 0, 0) }
 func step(s State, e Event) State {
   match e {
     Recover => if s.ready { s } else { State(true, Live, 1, 9) }
     Shift => s{x: s.x + 1, y: s.y + 2}
     Fault => State(true, Cold, 0, 0)
   }
 }
`
	l := v.Law{Kind: v.Guarded, Terms: []v.Term{{Field: 2, Coefficient: 2}, {Field: 3, Coefficient: -1}}, Level: -7,
		Guard: []v.Literal{{Field: 0, Value: 1}, {Field: 1, Value: 1}}}
	m := proofModel(t, model, "")
	for _, candidate := range proofAccepted(t, m, l, 3) {
		if candidate.Cost.Branches <= 2*len(m.Events) {
			t.Fatalf("missing guarded splits: %+v", candidate.Cost)
		}
	}
	proofStuck(t, proofModel(t, strings.Replace(model, "1, 9", "1, 8", 1), ""), l)
	proofStuck(t, proofModel(t, strings.Replace(model, "s.y + 2", "s.y + 3", 1), ""), l)
	w := &v.Work{Limits: v.Limits{Proofs: 1}}
	got, err := plans(context.Background(), m, l, 0, w)
	if !errors.Is(err, v.ErrLimit) || len(got) != 0 || w.Proofs != 1 {
		t.Fatalf("cut between attempts: plans=%d attempts=%d err=%v", len(got), w.Proofs, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := plans(ctx, m, l, 0, w); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestPlansProverFuel(t *testing.T) {
	// A small, nonrecursive source with many calls in its closed base.
	var b strings.Builder
	b.WriteString(`package fuel
 type State = {x: Int}
 type Event = Stay
 func step(s State, e Event) State { s }
 func add0(x Int) Int { x + 1 }
`)
	for i := 1; i <= 11; i++ {
		fmt.Fprintf(&b, "func add%d(x Int) Int { add%d(add%d(x)) }\n", i, i-1, i-1)
	}
	b.WriteString("func initial() State { State(add11(0)) }\n")
	l := v.Law{Kind: v.Conservation, Terms: []v.Term{{Field: 0, Coefficient: 1}}, Level: 1 << 11}
	got, err := plans(context.Background(), proofModel(t, b.String(), ""), l, 0, &v.Work{Limits: v.DefaultLimits()})
	if !errors.Is(err, v.ErrLimit) || len(got) != 0 {
		t.Fatalf("proof fuel exhausted: plans=%d err=%v", len(got), err)
	}
}
