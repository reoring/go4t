package machinesynth

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestDiffReordersAndExtendsDomains(t *testing.T) {
	d := domains{States: []string{"Idle", "Ready"}, Events: []string{"Start", "Stop"}}
	old := d.finiteIR(implementation{Initial: 0, Next: []int{1, 0, 1, 0}})
	reordered := (domains{States: []string{"Ready", "Idle"}, Events: []string{"Stop", "Start"}}).finiteIR(implementation{Initial: 1, Next: []int{1, 0, 1, 0}})
	slices.Reverse(reordered.Rows)
	r, err := compareMachines(old, reordered)
	if err != nil || !r.Backward.Compatible || !r.Rollback.Compatible || r.Transitions.Preserved != 4 || len(r.Transitions.Changes) != 0 || r.Shared.Pairs != 2 || r.Shared.Verdict != verify.Exhaustive {
		t.Fatalf("reordering changed semantics: %+v %v", r, err)
	}
	// A new state reachable only by a new event does not change old histories.
	extended := (domains{States: []string{"Idle", "Ready", "Paused"}, Events: []string{"Start", "Stop", "Pause"}}).finiteIR(implementation{Next: []int{1, 0, 2, 1, 0, 2, 1, 0, 2}})
	r, err = compareMachines(old, extended)
	if err != nil || r.Shared.Pairs != 2 || !r.Backward.Compatible || r.Rollback.Compatible || r.Transitions.Added != 5 || !slices.Equal(r.States.Added, []string{"Paused"}) || !reflect.DeepEqual(r.Rollback.Witness, &Difference{[]string{"Pause"}, "", "Paused"}) {
		t.Fatalf("added domain: %+v %v", r, err)
	}
	reverse, err := compareMachines(extended, old)
	if err != nil || reverse.Backward.Compatible || !reverse.Rollback.Compatible || reverse.Transitions.Removed != 5 || !reflect.DeepEqual(reverse.Backward.Witness, &Difference{[]string{"Pause"}, "Paused", ""}) {
		t.Fatalf("removed domain: %+v %v", reverse, err)
	}
}

func TestDiffShortestCommonWitness(t *testing.T) {
	d := domains{States: []string{"Idle", "Ready", "Live"}, Events: []string{"Zed", "Begin", "Again"}}
	a := d.finiteIR(implementation{Next: []int{0, 1, 1, 2, 1, 1, 2, 2, 2}})
	b := d.finiteIR(implementation{Next: []int{0, 1, 1, 2, 0, 0, 2, 2, 2}})
	r, err := compareMachines(a, b)
	want := &Difference{[]string{"Again", "Again"}, "Ready", "Idle"}
	if err != nil || r.Shared.Verdict != verify.Counterexample || !reflect.DeepEqual(r.Shared.Witness, want) || r.Backward.Compatible || r.Rollback.Compatible || r.Transitions.Modified != 2 || r.Transitions.Preserved != 7 {
		t.Fatalf("expected shortest lexical witness: %+v %v", r, err)
	}
	if !slices.Equal(r.Transitions.Changes, []TransitionChange{{"Ready", "Again", "Ready", "Idle"}, {"Ready", "Begin", "Ready", "Idle"}}) {
		t.Fatalf("incorrect or unstable changes: %v", r.Transitions.Changes)
	}
	// There is also a shorter rollback failure: it cannot consume Extra.
	extra := (domains{States: d.States, Events: []string{"Zed", "Begin", "Again", "Extra"}}).finiteIR(implementation{Next: []int{0, 1, 1, 0, 2, 0, 0, 0, 2, 2, 2, 2}})
	r, err = compareMachines(a, extra)
	if err != nil || !reflect.DeepEqual(r.Backward.Witness, want) || !reflect.DeepEqual(r.Rollback.Witness, &Difference{[]string{"Extra"}, "", "Idle"}) {
		t.Fatalf("directional witness length: %+v %v", r, err)
	}
}

func TestDiffEmptyHistoryAndDisjointAlphabets(t *testing.T) {
	one := (domains{States: []string{"Open"}, Events: []string{"Read"}}).finiteIR(implementation{Next: []int{0}})
	two := (domains{States: []string{"Open"}, Events: []string{"Write"}}).finiteIR(implementation{Next: []int{0}})
	r, err := compareMachines(one, two)
	if err != nil || r.Shared.Verdict != verify.Exhaustive || r.Shared.Pairs != 1 || r.Backward.Compatible || r.Rollback.Compatible || r.Transitions.Added != 1 || r.Transitions.Removed != 1 {
		t.Fatalf("disjoint events: %+v %v", r, err)
	}
	other := (domains{States: []string{"Closed"}, Events: []string{"Write"}}).finiteIR(implementation{Next: []int{0}})
	r, err = compareMachines(one, other)
	want := &Difference{[]string{}, "Open", "Closed"}
	if err != nil || !reflect.DeepEqual(r.Shared.Witness, want) || !reflect.DeepEqual(r.Backward.Witness, want) || !reflect.DeepEqual(r.Rollback.Witness, want) {
		t.Fatalf("initial difference not reported on empty history: %+v %v", r, err)
	}
}

// Enumerate every pair of two-state, two-event tables, including both initial
// states. Before the first mismatch a shortest path visits only equal pairs
// and cannot repeat one, so two events suffice. This oracle reads the bits
// directly and does not depend on IR lookup or the product traversal.
func TestDiffAllBinaryMachines(t *testing.T) {
	d := domains{States: []string{"A", "B"}, Events: []string{"X", "Y"}}
	var tables [32]FiniteIR
	for n := range tables {
		next := make([]int, 4)
		for i := range next {
			next[i] = (n >> i) & 1
		}
		tables[n] = d.finiteIR(implementation{Initial: n >> 4, Next: next})
	}
	run := func(n int, events []string) string {
		s := n >> 4
		for _, event := range events {
			i := 2 * s
			if event == "Y" {
				i++
			}
			s = (n >> i) & 1
		}
		return d.States[s]
	}
	words := [][]string{{}, {"X"}, {"Y"}, {"X", "X"}, {"X", "Y"}, {"Y", "X"}, {"Y", "Y"}}
	for a := range tables {
		for b := range tables {
			var want *Difference
			for _, word := range words {
				if left, right := run(a, word), run(b, word); left != right {
					want = &Difference{word, left, right}
					break
				}
			}
			got, err := compareMachines(tables[a], tables[b])
			if err != nil || !reflect.DeepEqual(got.Shared.Witness, want) || got.Backward.Compatible != (want == nil) || got.Rollback.Compatible != (want == nil) {
				t.Fatalf("machines %d and %d: want %+v, got %+v, %v", a, b, want, got, err)
			}
		}
	}
}

func TestDiffCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := Diff(ctx, []byte("invalid"), nil); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("partial or misleading result: %+v %v", r, err)
	}
}
