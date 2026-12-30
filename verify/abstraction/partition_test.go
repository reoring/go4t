package abstraction

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	c "github.com/reoring/go4t/verify/conformance"
)

// Compare one concrete row with any candidate representative by the
// observable contract, without using refinement keys or incoming edges.
func partitionMatches(a, b Row, class []int, events int, quotient bool) bool {
	if !a.Label.Equal(b.Label) {
		return false
	}
	for i := range events {
		x, allowed := a.Edge(i)
		y, other := b.Edge(i)
		if allowed != other {
			return false
		}
		if !allowed {
			continue
		}
		to := y.To
		if !quotient {
			to = class[to]
		}
		if !x.TransitionOutput.Equal(y.TransitionOutput) || class[x.To] != to {
			return false
		}
	}
	return true
}

func TestPartitionAllTinyTables(t *testing.T) {
	// Every partition of three states, coarsest first. Both selectors are
	// constant so all three states are reachable under every partial table.
	partitions := [][]int{{0, 0, 0}, {0, 0, 1}, {0, 1, 0}, {0, 1, 1}, {0, 1, 2}}
	g := Graph{Events: []string{"go1", "go2", "a", "b"}, Rows: make([]Row, 3)}
	for table := range 1 << 12 { // two bits per slot: 0, 1, 2 or refused
		for _, markLast := range []bool{false, true} {
			for s := range g.Rows {
				r := Row{Label: StateLabel{Goal: markLast && s == 2}, Edges: []Edge{{Event: 0, To: 1}, {Event: 1, To: 2}}}
				for e := range 2 {
					if to := table >> (4*s + 2*e) & 3; to < 3 {
						r.Edges = append(r.Edges, Edge{Event: e + 2, To: to})
					}
				}
				g.Rows[s] = r
			}
			var want []int
		candidates:
			for _, ids := range partitions {
				for u, id := range ids {
					for v, other := range ids[:u] {
						if id == other && !partitionMatches(g.Rows[u], g.Rows[v], ids, len(g.Events), false) {
							continue candidates
						}
					}
				}
				want = ids
				break
			}
			q, class, err := refine(context.Background(), g)
			if err != nil || !slices.Equal(class, want) || len(q.Rows) != slices.Max(want)+1 || !slices.Equal(q.Events, g.Events) {
				t.Fatalf("table=%x goal=%t: class=%v want=%v quotient=%+v err=%v", table, markLast, class, want, q, err)
			}
			for s, id := range class {
				if !partitionMatches(g.Rows[s], q.Rows[id], class, len(g.Events), true) {
					t.Fatalf("table=%x goal=%t: state %d does not match class %d: %+v", table, markLast, s, id, q)
				}
			}
		}
	}
}

func TestPartitionPropagatesThroughCycles(t *testing.T) {
	// The first two states need a long separator. The last three visit
	// different concrete states but are indistinguishable on every word.
	g := Graph{Events: []string{"tick"}, Rows: make([]Row, 9)}
	for s := range g.Rows {
		to := s + 1
		if to == len(g.Rows) {
			to = 6
		}
		g.Rows[s] = Row{Label: StateLabel{Safety: []bool{s < 6}}, Edges: []Edge{{To: to}}}
	}
	q, class, err := refine(context.Background(), g)
	if err != nil || !slices.Equal(class, []int{0, 1, 2, 3, 4, 5, 6, 6, 6}) || len(q.Rows) != 7 ||
		q.Rows[6].Edges[0].To != 6 || g.Rows[6].Edges[0].To != 7 {
		t.Fatalf("wrong preimages or mutated source: class=%v quotient=%+v source=%+v err=%v", class, q, g, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if q, class, err := refine(ctx, g); !errors.Is(err, context.Canceled) || q.Rows != nil || class != nil {
		t.Fatalf("canceled refinement returned %v, %v, %v", q, class, err)
	}
}

func TestPartitionTypedDistinctions(t *testing.T) {
	get := c.Mark{Kind: c.Read, Name: "Get"}
	put := c.Mark{Kind: c.Effect, Name: "Put", Target: "a|b", Stage: "c", Value: "d"}
	zero, alsoZero, maxCost := uint64(0), uint64(0), uint64(math.MaxUint64)
	outputs := []TransitionOutput{
		{}, {Taken: true}, {Cost: &zero}, {Cost: &maxCost},
		{Marks: []c.Mark{get, put}}, {Marks: []c.Mark{put, get}}, {Marks: []c.Mark{get, get, put}},
		{Marks: []c.Mark{get, {Kind: c.Effect, Name: "Put", Target: "a", Stage: "b|c", Value: "d"}}},
		{Marks: []c.Mark{get, {Kind: c.Effect, Name: "Put", Target: "a|b", Stage: "c", Value: "x"}}},
		{Marks: []c.Mark{{Kind: c.Effect, Name: "Get"}, put}},
	}
	g := Graph{Events: []string{"left", "right"}, Rows: []Row{{}, {Edges: []Edge{{Event: 0, To: 1}}}}}
	for _, out := range outputs {
		g.Rows = append(g.Rows, Row{Edges: []Edge{{Event: 1, To: len(g.Rows), TransitionOutput: out}}})
	}
	for _, label := range []StateLabel{
		{Safety: []bool{true, false}}, {Safety: []bool{false, true}}, {Trigger: true}, {Goal: true},
		{Observation: c.Fields{"x": "a|b", "y": "c"}}, {Observation: c.Fields{"x": "a", "y": "b|c"}},
	} {
		g.Rows = append(g.Rows, Row{Label: label})
	}
	n := len(g.Rows)
	// Different addresses, insertion orders and concrete loop endpoints
	// must not cause additional splits.
	g.Rows = append(g.Rows,
		Row{Edges: []Edge{{Event: 1, To: n, TransitionOutput: TransitionOutput{Cost: &alsoZero}}}},
		Row{Label: StateLabel{Observation: c.Fields{"y": "b|c", "x": "a"}}},
		Row{Edges: []Edge{{Event: 1, To: n + 2, TransitionOutput: TransitionOutput{Marks: []c.Mark{get, put}}}}},
	)
	q, class, err := refine(context.Background(), g)
	if err != nil || len(q.Rows) != n || !slices.Equal(class[n:], []int{4, n - 1, 6}) {
		t.Fatalf("typed distinctions lost: class=%v quotient=%+v err=%v", class, q, err)
	}
	for s, id := range class {
		if s < n && id != s || !partitionMatches(g.Rows[s], q.Rows[id], class, len(g.Events), true) {
			t.Fatalf("wrong class for state %d: %v", s, class)
		}
	}
}
