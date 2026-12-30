package symbolic

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

// A cycle makes exactly these words reachable and closed.
func regionCycle(width int, words ...uint64) Graph {
	g := Graph{Width: width, Blocks: words, Rows: make([][][]uint64, len(words))}
	for i := range words {
		g.Rows[i] = [][]uint64{{words[(i+1)%len(words)]}}
	}
	return g
}

func regionAdmits(r Region, word uint64) bool {
	if word&1 != 0 {
		return false
	}
	for _, c := range r.Forbidden {
		if c.Contains(word) {
			return false
		}
	}
	return true
}

func TestClosedSafeLosesEveryPredecessor(t *testing.T) {
	g := Graph{Width: 4, Blocks: []uint64{12, 0, 4, 6, 1, 2, 8}, Rows: [][][]uint64{
		{{12, 8}, nil},
		{{0, 4}, {12}}, // one unsafe branch among several successors
		{{6}, {0}},
		{{6}, {1}},
		{{1}, {12}}, // losing a source does not lose its destinations
		{nil, nil},  // all events disabled
		{{12}, {8}},
	}}
	got, err := ClosedSafe(context.Background(), g)
	if err != nil || !slices.Equal(got, []uint64{12, 2, 8}) {
		t.Fatalf("closed subset = %v, %v", got, err)
	}
	if regions, err := Regions(context.Background(), g, &Work{Limits: DefaultLimits()}); err == nil || regions != nil {
		t.Fatalf("extracted from unsafe graph: %v, %v", regions, err)
	}
}

func TestRegionsExactFallbackAgainstDNF(t *testing.T) {
	// Every nonempty subset of three independent controls. Compare the last
	// CNF against the raw disjunction, including both target polarities.
	for subset := range 1 << 8 {
		if subset == 0 {
			continue
		}
		var words []uint64
		for i := range 8 {
			if subset&(1<<i) != 0 {
				words = append(words, uint64(i)<<1)
			}
		}
		g := regionCycle(4, slices.Clone(words)...)
		regions, err := Regions(context.Background(), g, &Work{Limits: DefaultLimits()})
		if err != nil || len(regions) == 0 || !slices.Equal(words, g.Blocks) {
			t.Fatalf("reached %v: graph=%v regions=%v err=%v", words, g.Blocks, regions, err)
		}
		for i, r := range regions {
			for _, c := range r.Forbidden {
				if c.Known&1 != 0 || c.Known>>g.Width != 0 || c.Value&^c.Known != 0 {
					t.Fatalf("invalid or redundant target coordinate in %+v", c)
				}
			}
			for word := range uint64(16) {
				reached := slices.Contains(words, word)
				if (reached || i == len(regions)-1) && regionAdmits(r, word) != reached {
					t.Fatalf("reached %v candidate %d/%d %+v disagrees at %d", words, i+1, len(regions), r, word)
				}
			}
		}
	}
}

func TestRegionsGeneralizeSiblingControls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		words  []uint64
		forbid uint64
	}{
		// Bits 1..3: pending, revoked, next generation. Admit the missing
		// revoked sibling 6, but keep unrevoked stale 2 excluded.
		{"reservation", []uint64{0, 4, 8, 10, 12, 14}, 2},
		// Bits 1..3: closed, pending, invalidated. Only closed and pending
		// without invalidation must be excluded, not the three other holes.
		{"delivery", []uint64{0, 2, 4, 14}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			regions, err := Regions(context.Background(), regionCycle(4, tc.words...), &Work{Limits: DefaultLimits()})
			if err != nil || len(regions) < 2 {
				t.Fatalf("need a generalization and exact fallback: %v, %v", regions, err)
			}
			slices.Reverse(tc.words)
			reversed, err := Regions(context.Background(), regionCycle(4, tc.words...), &Work{Limits: DefaultLimits()})
			if err != nil || !reflect.DeepEqual(regions, reversed) {
				t.Fatalf("changed with row order: %v vs %v, %v", regions, reversed, err)
			}
			for _, r := range regions[:len(regions)-1] {
				if slices.Equal(r.Forbidden, []Cube{{Known: 14, Value: tc.forbid}}) {
					return
				}
			}
			t.Fatalf("missing three-literal guarded implication in %v", regions)
		})
	}
}

func TestRegionsSparseFullWidth(t *testing.T) {
	const high = uint64(1) << 63
	g := regionCycle(64, 0, high, high|2)
	w := &Work{Limits: DefaultLimits()}
	w.Proofs = w.Limits.Proofs - 1
	regions, err := Regions(context.Background(), g, w)
	if err != nil || len(regions) != 1 {
		t.Fatalf("last attempt did not retain exact region: %v, %v", regions, err)
	}
	for _, word := range []uint64{0, 2, 4, high, high | 1, high | 2, high | 4, ^uint64(1)} {
		if regionAdmits(regions[0], word) != slices.Contains(g.Blocks, word) {
			t.Fatalf("sparse complement disagrees at %#x: %v", word, regions)
		}
	}
	w.Proofs++
	if got, err := Regions(context.Background(), g, w); !errors.Is(err, ErrLimit) || got != nil {
		t.Fatalf("exhausted proof budget: %v, %v", got, err)
	}
}

func TestRegionGraphRejectsIncompleteDomains(t *testing.T) {
	ctx := context.Background()
	for _, g := range []Graph{
		{}, regionCycle(0, 0), regionCycle(65, 0), regionCycle(2, 4), regionCycle(3, 0, 0),
		{Width: 2, Blocks: []uint64{0}},
		{Width: 2, Blocks: []uint64{0}, Rows: [][][]uint64{nil}},
		{Width: 2, Blocks: []uint64{0, 2}, Rows: [][][]uint64{{{2}}, {{0}, nil}}},
		{Width: 2, Blocks: []uint64{0}, Rows: [][][]uint64{{{0, 2}}}},
		{Width: 2, Blocks: []uint64{0, 1}, Rows: [][][]uint64{{{0}}, {{2}}}},
	} {
		if got, err := ClosedSafe(ctx, g); err == nil || got != nil {
			t.Fatalf("accepted malformed domain %+v: %v, %v", g, got, err)
		}
		if got, err := Regions(ctx, g, &Work{Limits: DefaultLimits()}); err == nil || got != nil {
			t.Fatalf("extracted from malformed domain %+v: %v, %v", g, got, err)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	g := regionCycle(1, 0)
	if got, err := ClosedSafe(ctx, g); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("closed subset after cancellation: %v, %v", got, err)
	}
	if got, err := Regions(ctx, g, &Work{Limits: DefaultLimits()}); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("extracted after cancellation: %v, %v", got, err)
	}
}
