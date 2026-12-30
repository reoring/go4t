package discovery

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

func TestGuardedAllocation(t *testing.T) {
	a := &analysis{
		Model: &symbolic.Model{Fields: []symbolic.Field{
			{Name: "p", Type: "Bool"}, {Name: "available", Type: "Int"},
			{Name: "allocated", Type: "Int"}, {Name: "q", Type: "Bool"},
			{Name: "capacity", Type: "Int"}, {Name: "noise", Type: "Int"},
			{Name: "reserved", Type: "Int"}, {Name: "toggle", Type: "Bool"},
			{Name: "unseen", Type: "Bool"}, {Name: "independent", Type: "Int"},
		}},
		Ints:   []int{1, 2, 4, 5, 6, 9},
		Groups: [][]int{{1, 2, 4, 5, 6}, {9}},
	}
	// Representatives at start, boot, fault and resume. Take, grow, tick
	// and reserve flip an unrelated bit; grow wraps right after boot.
	for _, base := range [][4]int64{{0, 0, 0, 7}, {1, 0, math.MaxInt64, math.MaxInt64}, {1, 1, 0, 7}, {1, 0, 7, 7}} {
		for take := int64(0); take <= 1; take++ {
			for _, d := range [][5]int64{{}, {-1, 1}, {1, 0, 1}, {0, 0, 0, 1}, {-1, 0, 0, 0, 1}} {
				toggle := take
				if d != [5]int64{} {
					toggle ^= 1
				}
				a.Samples = append(a.Samples, sample{State: []int64{
					base[0], base[2] - take + d[0], take + d[1], base[1],
					base[3] + d[2], d[3], d[4], toggle, 0, int64(len(a.Samples)),
				}})
			}
		}
	}
	w := &v.Work{Limits: v.DefaultLimits()}
	w.Limits.Candidates = 116 // All five-field ternary directions of support >= 2, once.
	got, err := guarded(context.Background(), a, w)
	if err != nil {
		t.Fatal(err)
	}
	want := []v.Term{{Field: 1, Coefficient: 1}, {Field: 2, Coefficient: 1}, {Field: 4, Coefficient: -1}, {Field: 6, Coefficient: 1}}
	when := []v.Literal{{Field: 0, Value: 1}, {Field: 3, Value: 0}}
	found := 0
	for _, l := range got {
		if !slices.ContainsFunc(a.Samples, func(s sample) bool { return l.Active(s.State) }) {
			t.Fatalf("unseen guard: %+v", l)
		}
		for i := range l.Guard {
			weaker := l
			weaker.Guard = slices.Delete(slices.Clone(l.Guard), i, i+1)
			if !slices.ContainsFunc(a.Samples, func(s sample) bool {
				return weaker.Active(s.State) && weaker.Measure(s.State) != weaker.Level
			}) {
				t.Fatalf("unnecessary literal %d in %+v", i, l)
			}
		}
		if slices.Equal(l.Terms, want) && l.Level == 0 {
			if l.Kind != v.Guarded || !slices.Equal(l.Guard, when) {
				t.Fatalf("wrong allocation phase: %+v", l)
			}
			found++
		}
	}
	if found != 1 {
		t.Fatalf("want one allocation law under p && !q, got %+v", got)
	}
}

func TestGuardedEnumLevelAndBudgets(t *testing.T) {
	a := &analysis{
		Model: &symbolic.Model{
			Fields: []symbolic.Field{{Name: "x", Type: "Int"}, {Name: "phase", Type: "Mode"}, {Name: "y", Type: "Int"}},
			Enums:  map[string][]string{"Mode": {"Off", "Ready", "Idle", "Never"}},
		},
		Ints:   []int{0, 2},
		Groups: [][]int{{0, 2}},
		Samples: []sample{
			{State: []int64{1, 0, 1}}, {State: []int64{2, 0, 4}}, {State: []int64{3, 0, 9}},
			{State: []int64{1, 1, 3}}, {State: []int64{3, 1, 2}}, {State: []int64{5, 1, 1}},
			{State: []int64{8, 2, 3}}, {State: []int64{8, 2, 3}},
		},
	}
	limits := v.Limits{Terms: 2, Bound: 2, Candidates: 8, Guards: 3}
	got, err := guarded(context.Background(), a, &v.Work{Limits: limits})
	if err != nil || len(got) != 1 || got[0].Level != 7 ||
		!slices.Equal(got[0].Guard, []v.Literal{{Field: 1, Value: 1}}) ||
		!slices.Equal(got[0].Terms, []v.Term{{Field: 0, Coefficient: 1}, {Field: 2, Coefficient: 2}}) {
		t.Fatalf("want only Ready => x + 2*y == 7, got %+v, %v", got, err)
	}
	for _, w := range []*v.Work{{Limits: limits, Guards: 1}, {Limits: limits, Candidates: 1}} {
		if _, err := guarded(context.Background(), a, w); err != v.ErrLimit {
			t.Fatalf("work %+v: want exhaustion, got %v", w, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := guarded(ctx, a, &v.Work{Limits: limits}); err != context.Canceled {
		t.Fatalf("want cancellation, got %v", err)
	}
}

func TestGuardedRejectsFixedContributionsAndGlobalFits(t *testing.T) {
	a := &analysis{
		Model: &symbolic.Model{Fields: []symbolic.Field{
			{Name: "x", Type: "Int"}, {Name: "y", Type: "Int"},
			{Name: "fixed", Type: "Int"}, {Name: "flag", Type: "Bool"},
		}},
		Ints:   []int{0, 1, 2},
		Groups: [][]int{{0, 1, 2}},
		Samples: []sample{
			{State: []int64{1, 4, 0, 0}}, {State: []int64{2, 3, 0, 0}},
			{State: []int64{3, 2, 10, 1}}, {State: []int64{4, 1, 10, 1}},
		},
	}
	got, err := guarded(context.Background(), a, &v.Work{Limits: v.DefaultLimits()})
	if err != nil || len(got) != 0 {
		t.Fatalf("x+y is global and fixed only restates the guard: %+v, %v", got, err)
	}
}
