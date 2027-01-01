package machinesynth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSolveRetentionAndReplay(t *testing.T) {
	// Idle -> Ready sets the bit; Ready -> Idle clears it. Staying Ready
	// would also be safe, but fails retention.
	o := &oracle{
		domains: domains{States: []string{"Ready", "Idle"}, Events: []string{"Tick"}},
		Initial: 1, Goal: []bool{true, false},
		Retain:  []bool{false, true, true, true},
		Safe:    []bool{false, false, true, false, true, true, false, false},
		Receipt: []bool{false, false, true, false, true, false, false, false},
	}
	ctx := context.Background()
	got, counts, err := solve(ctx, o)
	if err != nil || counts != (Counts{Tables: 4, ReachPass: 2, Solutions: 1}) || got.Initial != 1 || !slices.Equal(got.Next, []int{1, 0}) {
		t.Fatalf("solve: %+v %+v %v", got, counts, err)
	}
	coverage, err := checkHistory(ctx, o, got)
	if err != nil || coverage.States != 2 || coverage.Edges != 2 || !slices.Equal(coverage.Goal, []string{"Tick"}) {
		t.Fatalf("replay: %+v %v", coverage, err)
	}
	for _, tc := range []struct {
		table implementation
		want  string
	}{
		{implementation{Initial: 1, Next: []int{1, 1}}, "goal is unreachable"},
		{implementation{Initial: 1, Next: []int{0, 0}}, "VIOLATED on [Tick Tick]"},
		{implementation{Initial: 0, Next: got.Next}, "VIOLATED on [Tick]"},
	} {
		if _, err := checkHistory(ctx, o, tc.table); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("replay %+v: got %v, want %q", tc.table, err, tc.want)
		}
	}
}

func TestSolvePriorBitOnStutters(t *testing.T) {
	o := &oracle{
		domains: domains{States: []string{"Here"}, Events: []string{"Record", "Wait"}},
		Goal:    []bool{true}, Retain: []bool{true},
		Safe:    []bool{true, true, true, true},
		Receipt: []bool{true, false, true, true},
	}
	ctx := context.Background()
	table, _, err := solve(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	coverage, err := checkHistory(ctx, o, table)
	if err != nil || coverage.States != 2 || coverage.Edges != 4 || coverage.Goal == nil || len(coverage.Goal) != 0 {
		t.Fatalf("expected both prior bits and an empty goal path: %+v %v", coverage, err)
	}
	if !slices.Equal(coverage.Pairs, []ProductState{{"Here", false}, {"Here", true}}) {
		t.Fatalf("lost distinct histories of the same state: %v", coverage.Pairs)
	}
	// Record cannot authorize itself. Wait after Record must be checked
	// separately from Wait at the initial state, even though neither moves.
	for _, tc := range []struct {
		edge int
		path string
	}{{0, "[Record]"}, {3, "[Record Wait]"}} {
		o.Safe[tc.edge] = false
		got, counts, err := solve(ctx, o)
		if err == nil || !strings.HasPrefix(err.Error(), "CONFLICT:") || got.Next != nil || counts != (Counts{Tables: 1, ReachPass: 1}) {
			t.Fatalf("unsafe %s: %+v %+v %v", tc.path, got, counts, err)
		}
		if _, err := checkHistory(ctx, o, table); err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("expected violation on %s, got %v", tc.path, err)
		}
		o.Safe[tc.edge] = true
	}
}

func TestSolveAmbiguityOnUnreachableRows(t *testing.T) {
	// Only the Visible self-loops are legal. Neither Hidden row is ever
	// checked by the monitor, so all four assignments to them must count.
	o := &oracle{
		domains: domains{States: []string{"Visible", "Hidden"}, Events: []string{"Tick", "Stop"}},
		Goal:    []bool{true, false}, Retain: []bool{true, false, false, false},
		Safe: make([]bool, 16), Receipt: make([]bool, 16),
	}
	o.Safe[0], o.Safe[2] = true, true
	got, counts, err := solve(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "UNDERSPECIFIED: (Hidden, Tick) permits Visible or Hidden") ||
		got.Next != nil || counts != (Counts{Tables: 16, ReachPass: 16, Solutions: 4}) {
		t.Fatalf("incomplete ambiguity evidence: %+v %+v %v", got, counts, err)
	}
}

func TestSolveBounds(t *testing.T) {
	for _, size := range []struct{ states, events int }{{1, MaxRows + 1}, {2, 10}} {
		o := &oracle{domains: domains{States: make([]string, size.states), Events: make([]string, size.events)}}
		got, counts, err := solve(context.Background(), o)
		if err == nil || !strings.HasPrefix(err.Error(), "BOUNDED:") || got.Next != nil || counts != (Counts{}) {
			t.Fatalf("oversize %+v: %+v %+v %v", size, got, counts, err)
		}
	}
}

func TestCanceledMachineSearch(t *testing.T) {
	o := &oracle{
		domains: domains{States: []string{"Here"}, Events: []string{"Wait"}},
		Goal:    []bool{true}, Retain: []bool{true},
		Safe: []bool{true, true}, Receipt: []bool{false, false},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, counts, err := solve(ctx, o)
	if !errors.Is(err, context.Canceled) || got.Next != nil || counts != (Counts{}) {
		t.Fatalf("canceled solve: %+v %+v %v", got, counts, err)
	}
	if _, err := checkHistory(ctx, o, implementation{Next: []int{0}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled replay: %v", err)
	}
}
