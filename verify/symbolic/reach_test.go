package symbolic

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestExploreOrderedUnionAndRefusals(t *testing.T) {
	post := func(_ context.Context, from uint64, event int) ([]Cube, error) {
		if event == 1 {
			return []Cube{{Known: 7, Value: from}}, nil
		}
		if from != 6 {
			return nil, nil
		}
		return []Cube{{Known: 7, Value: 6}, {Known: 3}, {Known: 5}, {Known: 3}}, nil
	}
	w := Work{Limits: Limits{States: 4, Edges: 8}}
	r, err := Explore(context.Background(), 6, 3, 2, post, &w)
	g := r.Graph
	if err != nil || r.Trace != nil || g.Width != 3 || !slices.Equal(g.Blocks, []uint64{6, 0, 2, 4}) ||
		len(g.Rows) != 4 || w.States != 4 || w.Edges != 8 {
		t.Fatalf("closure = %+v, work = %+v, err = %v", r, w, err)
	}
	for i, from := range g.Blocks {
		var want []uint64
		if i == 0 {
			want = []uint64{0, 2, 4, 6}
		}
		row := g.Rows[i]
		if len(row) != 2 || !slices.Equal(row[0], want) || !slices.Equal(row[1], []uint64{from}) {
			t.Fatalf("successors of %d = %v", from, row)
		}
	}
}

func TestExploreShortestTraceRetainsLastEdge(t *testing.T) {
	post := func(_ context.Context, from uint64, event int) ([]Cube, error) {
		switch {
		case from == 0 && event == 0:
			return []Cube{{Known: 7, Value: 4}, {Known: 7, Value: 2}}, nil
		case from == 2 && event == 0:
			return []Cube{{Known: 7, Value: 6}}, nil
		case from == 2 && event == 1:
			return []Cube{{Known: 5, Value: 1}}, nil // 1 or 3
		case from == 4 || from == 6:
			return []Cube{{Known: 7, Value: from + 1}}, nil
		}
		return nil, nil
	}
	r, err := Explore(context.Background(), 0, 3, 2, post, &Work{Limits: DefaultLimits()})
	if err != nil || r.Trace == nil || !slices.Equal(r.Trace.Events, []int{0, 1}) ||
		!slices.Equal(r.Trace.Blocks, []uint64{0, 2, 1}) {
		t.Fatalf("trace = %+v, err = %v", r.Trace, err)
	}
	g := r.Graph
	if len(g.Rows) != len(g.Blocks) || !slices.Contains(g.Blocks, uint64(1)) ||
		!slices.Contains(g.Rows[0][0], uint64(2)) || !slices.Contains(g.Rows[1][1], uint64(1)) {
		t.Fatalf("missing trace edge in partial graph: %+v", g)
	}
}

func TestExploreInitialBadAndFullWidth(t *testing.T) {
	ctx := context.Background()
	const high uint64 = 1 << 63
	post := func(context.Context, uint64, int) ([]Cube, error) {
		return []Cube{{Known: high - 1, Value: 4}}, nil
	}
	w := Work{Limits: Limits{States: 3, Edges: 4}}
	r, err := Explore(ctx, high|1, 64, 1, post, &w)
	if err != nil || r.Trace == nil || len(r.Trace.Events) != 0 || !slices.Equal(r.Trace.Blocks, []uint64{high | 1}) || w.Edges != 0 {
		t.Fatalf("initial failure = %+v, err = %v", r.Trace, err)
	}
	r, err = Explore(ctx, 4, 64, 1, post, &w)
	if err != nil || r.Trace != nil || !slices.Equal(r.Graph.Blocks, []uint64{4, high | 4}) || w.States != 3 || w.Edges != 4 {
		t.Fatalf("high-bit closure = %+v, work = %+v, err = %v", r, w, err)
	}
}

func TestExploreLazyWordLimits(t *testing.T) {
	post := func(context.Context, uint64, int) ([]Cube, error) { return []Cube{{Known: 1}}, nil }
	for _, tc := range []struct {
		states, edges int
		reason        string
	}{
		{2, 8, "ABSTRACT_STATE_LIMIT"},
		{8, 2, "ABSTRACT_EDGE_LIMIT"},
	} {
		w := Work{Limits: Limits{States: tc.states, Edges: tc.edges}}
		r, err := Explore(context.Background(), 0, 64, 1, post, &w)
		if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), tc.reason) || len(r.Graph.Blocks) != 0 ||
			w.States > tc.states || w.Edges > tc.edges {
			t.Fatalf("expected %s, got %+v, work = %+v, err = %v", tc.reason, r, w, err)
		}
	}
	all := func(context.Context, uint64, int) ([]Cube, error) { return []Cube{{}}, nil }
	w := Work{Limits: Limits{States: 2, Edges: 2}}
	r, err := Explore(context.Background(), 0, 64, 1, all, &w)
	if err != nil || r.Trace == nil || !slices.Equal(r.Trace.Blocks, []uint64{0, 1}) || w.Edges != 2 {
		t.Fatalf("did not stop at first Bad: %+v, work = %+v, err = %v", r.Trace, w, err)
	}
}

func TestExploreRejectsMalformedAndInterruptedPosts(t *testing.T) {
	for _, cube := range []Cube{{Known: 4}, {Known: 1, Value: 2}} {
		post := func(context.Context, uint64, int) ([]Cube, error) {
			return []Cube{{Known: 3, Value: 1}, cube}, nil
		}
		if _, err := Explore(context.Background(), 0, 2, 1, post, &Work{Limits: DefaultLimits()}); err == nil {
			t.Fatalf("accepted malformed cube %+v after Bad", cube)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	post := func(context.Context, uint64, int) ([]Cube, error) {
		cancel()
		return nil, nil
	}
	if _, err := Explore(ctx, 0, 1, 1, post, &Work{Limits: DefaultLimits()}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation treated as closure: %v", err)
	}
}
