package temporal

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Replay only the events returned, without borrowing credit or disabled
// witnesses from other vertices in the component.
func checkRefinedWalk(t *testing.T, g graph, keep []bool, f fairness, want bool) {
	t.Helper()
	walk, err := fairCycle(context.Background(), g, keep, f)
	if err != nil || (walk != nil) != want {
		t.Fatalf("fairCycle(%+v) = %+v, %v; want found=%t", f, walk, err, want)
	}
	if walk == nil {
		return
	}
	v := walk.at
	var enabled, disabled, taken uint64
	for _, event := range walk.events {
		if !keep[v] {
			t.Fatalf("walk left induced graph at %d: %+v", v, walk)
		}
		enabled |= g[v].enabled
		disabled |= ^g[v].enabled
		i := slices.IndexFunc(g[v].edges, func(e edge) bool { return e.event == event })
		if i < 0 {
			t.Fatalf("no event %d at %d: %+v", event, v, walk)
		}
		e := g[v].edges[i]
		taken |= e.taken
		v = e.to
	}
	if len(walk.events) == 0 || v != walk.at || f.weak&^(disabled|taken) != 0 || f.strong&enabled&^taken != 0 {
		t.Fatalf("invalid walk %+v for %+v: end=%d enabled=%#x disabled=%#x taken=%#x", walk, f, v, enabled, disabled, taken)
	}
}

func TestFairCycleRefinesProperSubcycle(t *testing.T) {
	x, y := bit(0), bit(63)
	g := graph{
		{enabled: x, edges: []edge{{0, 1, 0}, {7, 3, x}}},
		{enabled: y, edges: []edge{{0, 2, 0}, {88, 0, y}}},
		{edges: []edge{{0, 1, 0}}},
		{goal: true, edges: []edge{{terminalEvent, 3, 0}}},
	}
	keep := []bool{true, true, true, false}
	// Pruning 0 for x removes the only internal y credit. The pair 1-2
	// survives WF(y) but not SF(y); vertex 2 alone is not a deadlock.
	checkRefinedWalk(t, g, keep, fairness{strong: x | y}, false)
	checkRefinedWalk(t, g, keep, fairness{weak: y, strong: x}, true)
	g[2].enabled = y
	g[2].edges = append(g[2].edges, edge{88, 3, y})
	checkRefinedWalk(t, g, keep, fairness{weak: y, strong: x}, false)
}

func TestFairCycleConnectsBothArms(t *testing.T) {
	x, y := bit(0), bit(1)
	g := graph{
		{enabled: x | y, edges: []edge{{0, 0, 0}, {7, 1, x}, {72, 2, y}}},
		{edges: []edge{{0, 3, 0}}},
		{edges: []edge{{0, 4, 0}}},
		{edges: []edge{{4, 0, 0}}},
		{edges: []edge{{5, 0, 0}}},
	}
	keep := []bool{true, true, true, true, true}
	// Each credit requires its own branch and two steps back to the hub.
	checkRefinedWalk(t, g, keep, fairness{strong: x | y}, true)

	// Now only exits earn credit. A weakly fair walk still needs both
	// branches, this time to visit the two distinct disabling states.
	g[0].edges = []edge{{0, 0, 0}, {1, 1, 0}, {2, 2, 0}}
	for v := range g {
		if v != 1 {
			g[v].enabled |= x
			g[v].edges = append(g[v].edges, edge{7, 5, x})
		}
		if v != 2 {
			g[v].enabled |= y
			g[v].edges = append(g[v].edges, edge{72, 5, y})
		}
	}
	g = append(g, node{goal: true, edges: []edge{{terminalEvent, 5, 0}}})
	keep = append(keep, false)
	checkRefinedWalk(t, g, keep, fairness{weak: x | y}, true)
	checkRefinedWalk(t, g, keep, fairness{weak: x, strong: y}, false)
}

func TestFairCycleCreditsNoopAndPreservesTerminal(t *testing.T) {
	x := bit(63)
	g := graph{
		{enabled: x, edges: []edge{{0, 0, 0}, {79, 0, x}, {80, 1, 0}}},
		{edges: []edge{{terminalEvent, 1, 0}}},
	}
	f := fairness{strong: x | bit(2)}
	checkRefinedWalk(t, g, []bool{true, false}, f, true)
	checkRefinedWalk(t, g, []bool{false, true}, f, true)
}

func TestFairCoverageBottomClosure(t *testing.T) {
	x, y := bit(0), bit(1)
	g := graph{
		{enabled: x, edges: []edge{{0, 0, 0}, {1, 1, x}, {2, 3, 0}}},
		{enabled: y, edges: []edge{{3, 2, y}}},
		{edges: []edge{{0, 1, 0}}},
		{edges: []edge{{terminalEvent, 3, 0}}},
	}
	f := fairness{strong: x | y}
	// The initial SCC is unfair in isolation, but both bottom SCCs are fair.
	checkRefinedWalk(t, g, []bool{true, false, false, false}, f, false)
	if initial, all, err := fairCoverage(context.Background(), g, f); err != nil || !initial || !all {
		t.Fatalf("bottom closure: initial=%t all=%t err=%v", initial, all, err)
	}
	g[2].enabled = x
	if initial, all, err := fairCoverage(context.Background(), g, f); !errors.Is(err, errInvalid) || initial || all {
		t.Fatalf("inexact enabledness: initial=%t all=%t err=%v", initial, all, err)
	}
}

func TestFairSearchCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g := graph{{edges: []edge{{terminalEvent, 0, 0}}}}
	if walk, err := fairCycle(ctx, g, []bool{true}, fairness{}); !errors.Is(err, context.Canceled) || walk != nil {
		t.Fatalf("canceled cycle search: walk=%+v err=%v", walk, err)
	}
	if initial, all, err := fairCoverage(ctx, g, fairness{}); !errors.Is(err, context.Canceled) || initial || all {
		t.Fatalf("canceled coverage: initial=%t all=%t err=%v", initial, all, err)
	}
}
