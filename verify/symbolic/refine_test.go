package symbolic

import (
	"context"
	"errors"
	"testing"
)

func TestSurvivesDistinguishesPathsWithSameEvents(t *testing.T) {
	// The first lift of 2 is a dead end; only its other lift 6 reaches 1.
	// The word and final block alone cannot distinguish the path via 0.
	post := func(_ context.Context, from uint64, event int) ([]Cube, error) {
		if event == 0 {
			return []Cube{{Known: 7}, {Known: 3, Value: 2}, {Known: 7, Value: 6}}, nil
		}
		if from == 6 {
			return []Cube{{Known: 7, Value: 1}}, nil
		}
		return nil, nil
	}
	ctx := context.Background()
	w := Work{Limits: Limits{States: 6, Edges: 4}}
	old := Trace{Blocks: []uint64{0, 2, 1}, Events: []int{0, 1}}
	if ok, err := Survives(ctx, old, 2, 3, 0, post, &w); err != nil || !ok {
		t.Fatalf("lost nondeterministic lift: %v, %v", ok, err)
	}
	old.Blocks[1] = 0
	if ok, err := Survives(ctx, old, 2, 3, 0, post, &w); err != nil || ok {
		t.Fatalf("accepted a different intermediate block: %v, %v", ok, err)
	}
	if w.States != 6 || w.Edges != 4 {
		t.Fatalf("trials not charged once per lifted state and edge: %+v", w)
	}
	if _, err := Explore(ctx, 0, 3, 2, post, &w); !errors.Is(err, ErrLimit) {
		t.Fatalf("exploration reset trial costs: %v", err)
	}
}

func TestSurvivesConstrainsFreeBitsBeforeExpansion(t *testing.T) {
	const high uint64 = 1 << 63
	const low = high - 2
	post := func(_ context.Context, from uint64, event int) ([]Cube, error) {
		if event == 0 {
			return []Cube{{Known: 1}}, nil
		}
		if from == high|low {
			return []Cube{{}}, nil
		}
		return nil, nil
	}
	old := Trace{Blocks: []uint64{0, low, 1}, Events: []int{0, 1}}
	w := Work{Limits: Limits{States: 4, Edges: 3}}
	if ok, err := Survives(context.Background(), old, 63, 64, 0, post, &w); err != nil || !ok {
		t.Fatalf("lost high-bit lift: %v, %v, work = %+v", ok, err, w)
	}
	old.Blocks[1] |= high
	old.Blocks[2] = ^uint64(0)
	w = Work{Limits: Limits{States: 3, Edges: 2}}
	if ok, err := Survives(context.Background(), old, 64, 64, 0, post, &w); err != nil || !ok {
		t.Fatalf("identity projection: %v, %v, work = %+v", ok, err, w)
	}
}

func TestSurvivesValidatesEmptyAndMalformedPaths(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	denied := func(context.Context, uint64, int) ([]Cube, error) { return nil, nil }
	w := Work{Limits: DefaultLimits()}
	initial := Trace{Blocks: []uint64{1}}
	for _, start := range []uint64{2, 3} {
		if ok, err := Survives(ctx, initial, 1, 2, start, denied, &w); err != nil || ok != (start == 3) {
			t.Fatalf("empty path at %d: %v, %v", start, ok, err)
		}
	}
	for _, malformed := range []Trace{
		{},
		{Blocks: []uint64{1, 0}},
		{Blocks: []uint64{1, 2}, Events: []int{0}},
		{Blocks: []uint64{1, 0}, Events: []int{-1}},
	} {
		if _, err := Survives(ctx, malformed, 1, 2, 1, denied, &w); err == nil {
			t.Fatalf("accepted malformed path %+v", malformed)
		}
	}
	cancel()
	if _, err := Survives(ctx, initial, 1, 2, 3, denied, &w); !errors.Is(err, context.Canceled) {
		t.Fatalf("accepted canceled initial trace: %v", err)
	}
}
