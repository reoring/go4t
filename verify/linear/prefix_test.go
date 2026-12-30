package linear

import (
	"context"
	"math"
	"slices"
	"testing"
)

func TestFirstBadKeepsRecordedPredecessors(t *testing.T) {
	ctx := context.Background()
	inc := completed(5, 7, 10, "inc", 0)
	read := completed(3, 11, math.MaxUint64, "get", 1)
	h := []call{read, inc}
	if r := FirstBad(ctx, register(), h, Limits{3}); r.Outcome != Linearizable || r.Prefix != 0 || Replay(register(), h, r.Order) != nil {
		t.Fatalf("must not delete the increment and invent a failure: %+v", r)
	}
	if r := FirstBad(ctx, register(), h[:1], Limits{1}); r.Outcome != NonLinearizable || r.Prefix != math.MaxUint64 || r.Work != 1 {
		t.Fatalf("only response is already known bad: %+v", r)
	}
	badSuffix := []call{completed(1, 1, 2, "get", 1), {ID: 1, Invoke: 3, Input: "inc"}}
	if r := FirstBad(ctx, register(), badSuffix, Limits{8}); r.Outcome != Invalid || r.Work != 0 || r.Prefix != 0 {
		t.Fatalf("malformed suffix must invalidate the whole history: %+v", r)
	}
}

func TestFirstBadCrossingCalls(t *testing.T) {
	// The increment can explain 1 at event 30: it has no observed reply at
	// that cut. Its own wrong reply at 70 must not move the failure to 30.
	// The clear starts too late to explain the subsequent stale read at 50.
	h := []call{
		{ID: 4, Invoke: 90, Input: "clear"},
		completed(3, 40, 50, "get", 0),
		completed(2, 25, 30, "get", 1),
		completed(1, 10, 70, "inc", 99),
	}
	before := slices.Clone(h)
	ctx := context.Background()
	m := register()
	full := checkRegister(t, h, 32, NonLinearizable)
	r := FirstBad(ctx, m, h, Limits{32})
	if r.Outcome != NonLinearizable || r.Prefix != 50 || r.Work <= full.Work || len(r.Order) != 0 {
		t.Fatalf("wrong earliest event or cumulative work: %+v (full %+v)", r, full)
	}
	for _, budget := range []int{0, full.Work, r.Work - 1} {
		got := FirstBad(ctx, m, h, Limits{budget})
		if got.Outcome != Bounded || got.Prefix != 0 || got.Work != budget || len(got.Order) != 0 {
			t.Fatalf("claimed a cut without completing the search at budget %d: %+v", budget, got)
		}
	}

	// State 1 is reachable only while the increment's reply is still pending.
	stopped, cancel := context.WithCancel(ctx)
	defer cancel()
	apply := m.Apply
	m.Apply = func(s int, op string) (int, int) {
		if s == 1 {
			cancel()
		}
		return apply(s, op)
	}
	got := FirstBad(stopped, m, h, Limits{32})
	if got.Outcome != Unknown || got.Prefix != 0 || got.Work <= full.Work || len(got.Order) != 0 {
		t.Fatalf("canceled prefix search: %+v", got)
	}
	if !slices.Equal(h, before) || *h[3].Return != 70 || *h[3].Output != 99 {
		t.Fatal("checking event cuts changed the recorded history")
	}
}
