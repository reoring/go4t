package machinesynth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func differentialOracle() *oracle {
	o := &oracle{
		domains: domains{States: []string{"Cold", "Warm"}, Events: []string{"Reset", "Record"}},
		Goal:    []bool{false, true}, Retain: []bool{true, true, true, true},
		Safe: make([]bool, 16), Receipt: make([]bool, 16),
	}
	for edge := range o.Safe {
		o.Safe[edge] = true
		o.Receipt[edge] = edge/2%2 == 1 // Record sets the bit; Reset clears it.
	}
	return o
}

func cloneDifferentialOracle(o *oracle) *oracle {
	next := *o
	next.States = slices.Clone(o.States)
	next.Events = slices.Clone(o.Events)
	next.Goal = slices.Clone(o.Goal)
	next.Retain = slices.Clone(o.Retain)
	next.Safe = slices.Clone(o.Safe)
	next.Receipt = slices.Clone(o.Receipt)
	next.transitions = slices.Clone(o.transitions)
	return &next
}

func compareRevisionScan(t *testing.T, step string, previous *searchIndex, o *oracle, mode string) *searchIndex {
	t.Helper()
	ctx := context.Background()
	var wantIDs []uint32
	want, err := enumerate(ctx, o, func(id int, _ []int) { wantIDs = append(wantIDs, uint32(id)) })
	if want.Solutions == 0 {
		if err == nil || !strings.HasPrefix(err.Error(), "CONFLICT:") {
			t.Fatalf("%s: enumerate returned no solutions with %v, want CONFLICT", step, err)
		}
	} else if err != nil {
		t.Fatalf("%s: enumerate: %v", step, err)
	}

	current, counts, ids, work, err := scanRevision(ctx, previous, o)
	if err != nil || current == nil {
		t.Fatalf("%s: scanRevision: index present=%t, err=%v", step, current != nil, err)
	}
	if counts != want || !slices.Equal(ids, wantIDs) {
		t.Fatalf("%s: scanRevision %+v IDs %v, enumerate %+v IDs %v", step, counts, ids, want, wantIDs)
	}
	if work.Mode != mode || work.Rechecked+work.Reused != counts.Tables {
		t.Fatalf("%s: work %+v, want %s accounting for %d tables", step, work, mode, counts.Tables)
	}
	return current
}

func TestScanRevisionObservationEdits(t *testing.T) {
	base := differentialOracle()
	index := compareRevisionScan(t, "initial", nil, base, "FULL")
	// Carry the index through every undo, including recovery from a complete conflict.
	roundTrip := func(name string, edit func(*oracle)) {
		t.Helper()
		changed := cloneDifferentialOracle(base)
		edit(changed)
		index = compareRevisionScan(t, name, index, changed, "INCREMENTAL")
		index = compareRevisionScan(t, "undo "+name, index, base, "INCREMENTAL")
	}
	for i := range base.Goal {
		roundTrip(fmt.Sprintf("goal[%d]", i), func(o *oracle) { o.Goal[i] = !o.Goal[i] })
	}
	for i := range base.Safe {
		roundTrip(fmt.Sprintf("safe[%d]", i), func(o *oracle) { o.Safe[i] = false })
	}
	for i := range base.Retain {
		roundTrip(fmt.Sprintf("retain[%d]", i), func(o *oracle) { o.Retain[i] = false })
	}

	// Require the bit to agree with the current state. A wrong receipt on
	// a visited edge now fails only on the *next* step, even on a stutter.
	base = cloneDifferentialOracle(base)
	for edge := range base.Safe {
		prior, warm := edge >= 8, edge/4%2 == 1
		base.Safe[edge] = prior == warm
		base.Receipt[edge] = edge%2 == 1
	}
	index = compareRevisionScan(t, "remember destination", index, base, "INCREMENTAL")
	for i := range base.Receipt {
		roundTrip(fmt.Sprintf("receipt[%d]", i), func(o *oracle) { o.Receipt[i] = !o.Receipt[i] })
	}
}

func TestScanRevisionUnreachableRows(t *testing.T) {
	o := differentialOracle()
	o.Goal = []bool{true, false}
	o.Retain[1] = false // No legal table can reach Warm.
	index := compareRevisionScan(t, "Cold loops only", nil, o, "FULL")
	for _, step := range []struct {
		name string
		edit func(*oracle)
	}{
		{"pin both Warm rows", func(o *oracle) { o.transitions = []int{-1, -1, 0, 1} }},
		{"replace winner with same counts", func(o *oracle) { o.transitions[2] = 1 }},
		{"release one Warm row", func(o *oracle) { o.transitions[3] = -1 }},
		{"force forbidden Cold to Warm", func(o *oracle) { o.transitions[0] = 1 }},
		{"recover all Cold loops", func(o *oracle) { o.transitions = nil }},
		{"pin Cold loops", func(o *oracle) { o.transitions = []int{0, 0, -1, -1} }},
		{"allow Warm while filtered", func(o *oracle) { o.Retain[1] = true }},
		{"require Warm while filtered", func(o *oracle) { o.Goal = []bool{false, true} }},
		{"recover formerly filtered tables", func(o *oracle) { o.transitions = nil }},
		{"reject a stutter while Cold loops miss goal", func(o *oracle) { o.Safe[0] = false }},
		{"restore Cold goal under new safety", func(o *oracle) { o.Goal[0] = true }},
	} {
		o = cloneDifferentialOracle(o)
		step.edit(o)
		index = compareRevisionScan(t, step.name, index, o, "INCREMENTAL")
	}
}

func TestScanRevisionIncompatibleDomains(t *testing.T) {
	base := differentialOracle()
	index := compareRevisionScan(t, "initial", nil, base, "FULL")
	for _, change := range []struct {
		name string
		edit func(*oracle)
	}{
		{"initial state", func(o *oracle) { o.Initial = 1 }},
		{"state order", func(o *oracle) { slices.Reverse(o.States) }},
		{"event order", func(o *oracle) { slices.Reverse(o.Events) }},
		{"state name", func(o *oracle) { o.States[1] = "Hot" }},
		{"event name", func(o *oracle) { o.Events[1] = "Save" }},
		{"one state", func(o *oracle) {
			o.States, o.Goal, o.Retain = o.States[:1], []bool{true}, o.Retain[:1]
			o.Safe, o.Receipt = o.Safe[:4], o.Receipt[:4]
		}},
		{"one event", func(o *oracle) {
			o.Events, o.Safe, o.Receipt = o.Events[:1], o.Safe[:8], o.Receipt[:8]
		}},
	} {
		o := cloneDifferentialOracle(base)
		change.edit(o)
		changed := compareRevisionScan(t, change.name, index, o, "FULL")
		compareRevisionScan(t, "repeat "+change.name, changed, o, "INCREMENTAL")
	}
}

func TestScanRevisionNoPartialIndex(t *testing.T) {
	o := differentialOracle()
	index := compareRevisionScan(t, "initial", nil, o, "FULL")
	for _, size := range []struct{ states, events int }{{1, MaxRows + 1}, {2, 10}} {
		oversize := &oracle{domains: domains{States: make([]string, size.states), Events: make([]string, size.events)}}
		got, _, _, _, err := scanRevision(context.Background(), index, oversize)
		if got != nil || err == nil || !strings.HasPrefix(err.Error(), "BOUNDED:") {
			t.Fatalf("oversize %+v: index present=%t, err=%v", size, got != nil, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, previous := range []*searchIndex{nil, index} {
		got, _, _, _, err := scanRevision(ctx, previous, o)
		if got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled with previous=%t: index present=%t, err=%v", previous != nil, got != nil, err)
		}
	}
	compareRevisionScan(t, "resume", index, o, "INCREMENTAL")
}
