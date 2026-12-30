package abstraction

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	c "github.com/reoring/go4t/verify/conformance"
)

func TestCertificateRefusalChain(t *testing.T) {
	// Each inverse image can expose just one more boundary. The last
	// separator crosses both byte and machine-word boundaries in the DAG.
	const n = 67
	m := Model[int]{
		Events:  []string{"Next", "Probe"},
		Allowed: func(s, e int) bool { return e == 0 || s < n-1 },
		Step: func(s, e int) int {
			if e == 0 {
				return min(s+1, n-1)
			}
			return s
		},
		Label: func(int) StateLabel { return StateLabel{} },
	}
	ctx := context.Background()
	l := Limits{Depth: -1, Certificate: n * (n - 1)}
	result := Build(ctx, m, Plan{}, l)
	if result.Verdict != verify.Exhaustive || result.Counts.Classes != n || result.Counts.Tests != n-1 {
		t.Fatalf("refusal chain: %+v", result)
	}
	g, tests := result.Artifact.Quotient, result.Artifact.Certificate.Tests
	for _, incomplete := range [][]Predicate{nil, tests[:n-2]} {
		if err := checkBasis(ctx, g, incomplete, l); err == nil {
			t.Fatal("accepted inseparable neighbors")
		}
	}
	// An allowed empty output and a refusal are different even if the
	// certificate does not explicitly test allowedness.
	alt := slices.Clone(tests)
	alt[0] = Predicate{Kind: "output", Event: 1, Output: &TransitionOutput{}}
	if err := checkBasis(ctx, g, alt, l); err != nil {
		t.Fatalf("silent probe: %v", err)
	}
	alt[n-2].Event = 1
	if err := checkBasis(ctx, g, alt, l); err == nil {
		t.Fatal("accepted Probe in place of a necessary Next")
	}
	want := make([]string, n-1)
	for i := range want {
		want[i] = "Next"
	}
	want[n-2] = "Probe"
	got := Distinguish(ctx, result.Checked, 0, 1, l)
	if got.Verdict != verify.Counterexample || got.Kind != "allowed" || !slices.Equal(got.Events, want) {
		t.Fatalf("delayed refusal: %+v", got)
	}
	l.Certificate--
	if partial, err := basis(ctx, g, l); !errors.Is(err, ErrLimit) || partial != nil {
		t.Fatalf("cut generator returned %d tests: %v", len(partial), err)
	}
	if err := checkBasis(ctx, g, tests, l); !errors.Is(err, ErrLimit) {
		t.Fatalf("cut checker: %v", err)
	}
	if got := Distinguish(ctx, result.Checked, 0, 1, l); got.Verdict != verify.Bounded || got.Events != nil {
		t.Fatalf("cut contrast: %+v", got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := basis(cancelled, g, Limits{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled generator: %v", err)
	}
	if err := checkBasis(cancelled, g, tests, Limits{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled checker: %v", err)
	}
}

func TestCertificateRejectsForgedSuffix(t *testing.T) {
	ctx := context.Background()
	g := Graph{Events: []string{"Step", "Probe"}, Rows: []Row{
		{Edges: []Edge{{To: 1}, {Event: 1, To: 0}}},
		{Edges: []Edge{{To: 1}}},
	}}
	separator := Predicate{Kind: "allowed", Event: 1}
	// The first test already separates. A checker must still parse and
	// evaluate the rest, including references to later nodes and cycles.
	for _, bad := range []Predicate{
		{Kind: "class"}, {Kind: "state"}, {Kind: "output"},
		{Kind: "state", Label: &StateLabel{}, Event: 1},
		{Kind: "state", Label: &StateLabel{Trigger: true}},
		{Kind: "output", Output: &TransitionOutput{Taken: true}},
		{Kind: "allowed", Event: -1}, {Kind: "allowed", Event: 2},
		{Kind: "allowed", Label: &StateLabel{}}, {Kind: "allowed", Child: 1},
		{Kind: "output", Output: &TransitionOutput{}, Child: 1},
		{Kind: "pre", Output: &TransitionOutput{}},
		{Kind: "pre", Child: -1}, {Kind: "pre", Child: 1}, {Kind: "pre", Child: 2},
	} {
		if err := checkBasis(ctx, g, []Predicate{separator, bad, separator}, Limits{}); err == nil {
			t.Errorf("accepted malformed suffix: %+v", bad)
		}
	}
	// A cycle of distinct successor IDs is not by itself observable.
	g.Rows[0].Edges = g.Rows[0].Edges[:1]
	g.Rows[1].Edges[0].To = 0
	if _, err := basis(ctx, g, Limits{}); err == nil {
		t.Fatal("produced a certificate for equivalent states")
	}
	if err := checkBasis(ctx, g, []Predicate{{Kind: "state", Label: &StateLabel{}}, {Kind: "pre"}}, Limits{}); err == nil {
		t.Fatal("accepted successor IDs as observations")
	}
}

func TestCertificateOutputEquality(t *testing.T) {
	ctx := context.Background()
	read, write := c.Mark{Kind: c.Read, Name: "Check"}, c.Mark{Kind: c.Effect, Name: "Commit"}
	zero, one := uint64(0), uint64(1)
	for _, pair := range [][2]TransitionOutput{
		{{Marks: []c.Mark{read, write}}, {Marks: []c.Mark{write, read}}},
		{{Cost: &zero}, {}}, {{Cost: &zero}, {Cost: &one}}, {{Taken: true}, {}},
	} {
		g := Graph{Events: []string{"Step"}, Rows: []Row{
			{Edges: []Edge{{To: 1, TransitionOutput: pair[0]}}},
			{Edges: []Edge{{To: 1, TransitionOutput: pair[1]}}},
		}}
		tests, err := basis(ctx, g, Limits{Certificate: 2})
		if err != nil || len(tests) != 1 || tests[0].Kind != "output" {
			t.Fatalf("lost output distinction %v: %v, %v", pair, tests, err)
		}
		if err := checkBasis(ctx, g, tests, Limits{}); err != nil {
			t.Fatalf("output %v: %v", pair, err)
		}
	}
}
