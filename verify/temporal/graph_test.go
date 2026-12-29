package temporal

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestGraphParallelEventsAndDeadlock(t *testing.T) {
	m := Model[string]{
		Initial: "pending",
		Names:   []string{"Wait", "Try", "Finish", "Blocked"},
		Trigger: func(s string) bool { return s == "pending" },
		Goal:    func(s string) bool { return s == "done" },
		Allowed: func(s string, i int) bool { return s == "pending" && i != 3 },
		Step: func(s string, i int) string {
			if s != "pending" || i == 3 {
				t.Fatalf("step on blocked event %d at %q", i, s)
			}
			if i == 0 {
				return s
			}
			return "done"
		},
		Taken: func(s string, i int, next string) bool {
			if s != "pending" || i == 3 {
				t.Fatalf("taken on blocked event %d at %q", i, s)
			}
			return next == s || i == 2
		},
		Enabled: func(s string, i int) bool { return s == "pending" && (i == 0 || i == 2) },
	}
	a := actions{names: m.Names[:3], bits: []uint64{1, 2, 4, 0}}
	want := graph{
		{trigger: true, enabled: 5, edges: []edge{
			{event: 0, to: 0, taken: 1},
			{event: 1, to: 1},
			{event: 2, to: 1, taken: 4},
		}},
		{goal: true, edges: []edge{{event: terminalEvent, to: 1}}},
	}
	g, n, err := build(context.Background(), m, a, Options{Depth: 1, Edges: 4})
	if err != nil || n != 4 || !reflect.DeepEqual(g, want) {
		t.Fatalf("graph=%+v edges=%d err=%v", g, n, err)
	}
	g, n, err = build(context.Background(), m, a, Options{Depth: 1, Edges: 3})
	if !errors.Is(err, errLimit) || n != 3 || len(g) != 2 || len(g[1].edges) != 0 {
		t.Fatalf("unbudgeted terminal loop: graph=%+v edges=%d err=%v", g, n, err)
	}
}

func TestGraphFrontierAndPartialCounts(t *testing.T) {
	m := Model[int]{
		Names:   []string{"Stay", "Advance"},
		Trigger: func(s int) bool { return s == 0 },
		Goal:    func(s int) bool { return s == 2 },
		Step:    func(s, i int) int { return (s + i) % 3 },
	}
	a := actions{names: []string{"Advance"}, bits: []uint64{0, 1}}
	for _, tc := range []struct {
		opts   Options
		states int
		edges  uint64
		err    error
	}{
		{Options{Depth: 0}, 1, 1, errLimit},
		{Options{Depth: 1}, 2, 3, errLimit},
		{Options{Depth: -1, States: 2}, 2, 3, errLimit},
		{Options{Depth: -1, Edges: 1}, 1, 1, errLimit},
		{Options{Depth: -1, Edges: 2}, 2, 2, errLimit},
		{Options{Depth: 2, States: 3, Edges: 6}, 3, 6, nil},
		{Options{Depth: -1}, 3, 6, nil},
	} {
		g, n, err := build(context.Background(), m, a, tc.opts)
		if !errors.Is(err, tc.err) || len(g) != tc.states || n != tc.edges {
			t.Fatalf("%+v: graph=%+v edges=%d err=%v", tc.opts, g, n, err)
		}
		var retained uint64
		for at, v := range g {
			for _, e := range v.edges {
				retained++
				if e.event < 0 || e.to < 0 || e.to >= len(g) || e.to != (at+e.event)%3 || e.taken != a.bits[e.event] {
					t.Fatalf("%+v: invalid edge %+v at %d", tc.opts, e, at)
				}
			}
		}
		if retained != n {
			t.Fatalf("%+v: retained %d edges, reported %d", tc.opts, retained, n)
		}
	}
}

func TestGraphChecksUntrackedEnablednessAtGoal(t *testing.T) {
	for _, tc := range []struct{ allowed, taken, enabled bool }{
		{false, false, true},
		{true, false, true},
		{true, true, false},
	} {
		m := Model[bool]{
			Names:   []string{"Finish", "Other"},
			Trigger: func(s bool) bool { return !s },
			Goal:    func(s bool) bool { return s },
			Step:    func(bool, int) bool { return true },
			Allowed: func(s bool, i int) bool { return i == 0 || s && tc.allowed },
			Taken:   func(_ bool, i int, _ bool) bool { return i == 0 || tc.taken },
			Enabled: func(s bool, i int) bool { return i == 0 || s && tc.enabled },
		}
		a := actions{names: []string{"Finish"}, bits: []uint64{1, 0}}
		if _, _, err := build(context.Background(), m, a, Options{Depth: -1}); !errors.Is(err, errInvalid) {
			t.Errorf("%+v: inconsistent untracked event: %v", tc, err)
		}
	}
}

func TestGraphCancellationOnFinalSelfLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := Model[int]{
		Names:   []string{"One", "Two"},
		Trigger: func(int) bool { return true },
		Goal:    func(int) bool { return false },
		Step: func(s, i int) int {
			if i == 1 {
				cancel()
			}
			return s
		},
	}
	g, n, err := build(ctx, m, actions{}, Options{Depth: 0})
	if !errors.Is(err, errLimit) || !errors.Is(err, context.Canceled) || len(g) != 1 || n != 1 {
		t.Fatalf("graph=%+v edges=%d err=%v", g, n, err)
	}
}
