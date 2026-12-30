package discovery

import (
	"math"
	"slices"
	"testing"

	v "github.com/reoring/go4t/verify/discovery"
)

func TestRankingFront(t *testing.T) {
	p := func(text string, branches int) plan {
		return plan{Source: []byte(text), Cost: cost{Branches: branches, Bytes: len(text)}}
	}
	plans := []plan{
		p("z", 3), p("bb", 1), p("ccc", 1), p("aa", 1), p("x", 2), p("dddd", 4),
	}
	// aa and bb tie. x is smaller but branches more. ccc, dddd and z lose
	// on bytes alone, both dimensions, and branches alone respectively.
	want := []string{"aa", "bb", "x"}
	for range 2 {
		got := front(plans)
		if !slices.EqualFunc(got, want, func(p plan, text string) bool { return string(p.Source) == text }) {
			t.Fatalf("front = %v, want %v", got, want)
		}
		slices.Reverse(plans)
	}
}

func TestRankingDescribe(t *testing.T) {
	s := v.Schema{
		Fields: []v.Field{
			{Name: "issued", Type: "Int"}, {Name: "pending", Type: "Int"},
			{Name: "completed", Type: "Int"}, {Name: "cancelled", Type: "Int"},
			{Name: "ready", Type: "Bool"}, {Name: "phase", Type: "Phase"}, {Name: "paused", Type: "Bool"},
		},
		Enums:  map[string][]string{"Phase": {"Recovery", "Serving"}},
		Events: []string{"Issue", "Complete", "Wait"},
	}
	for _, tc := range []struct {
		name string
		law  v.Law
		want string
	}{
		{
			"total",
			v.Law{Kind: v.Conservation, Terms: terms([]int64{1, -1, -1, -1})},
			"issued == pending + completed + cancelled",
		},
		{
			"total follows its parts",
			v.Law{Kind: v.Conservation, Terms: terms([]int64{0, 1, 1, -1})},
			"cancelled == pending + completed",
		},
		{
			"reversed total with offset",
			v.Law{Kind: v.Affine, Terms: terms([]int64{-1, 1, 1, 1}), Level: 3},
			"issued == pending + completed + cancelled - 3",
		},
		{
			"guard applies to entire relation",
			v.Law{
				Kind: v.Guarded, Terms: terms([]int64{2, -1}), Level: -5,
				Guard: []v.Literal{{Field: 4, Value: 1}, {Field: 5, Value: 1}, {Field: 6, Value: 0}},
			},
			"(ready && phase == Serving && !paused) => (pending == 2 * issued + 5)",
		},
		{
			"even factors cannot cancel",
			v.Law{Kind: v.Modular, Terms: terms([]int64{2, -2}), Level: 4},
			"2 * issued == 2 * pending + 4",
		},
		{
			"minimum is its own inverse",
			v.Law{Kind: v.Modular, Terms: terms([]int64{math.MinInt64}), Level: math.MinInt64},
			"(-9223372036854775808) * issued == -9223372036854775808",
		},
		{
			"minimum offset after reorientation",
			v.Law{Kind: v.Affine, Terms: terms([]int64{math.MaxInt64, -1}), Level: math.MinInt64},
			"pending == 9223372036854775807 * issued + (-9223372036854775808)",
		},
		{
			"signed flow preserves observation and event order",
			v.Law{
				Kind: v.Balance, Terms: terms([]int64{-1, 2, 0, -1}), Level: math.MaxInt64,
				Flow: []int64{3, math.MinInt64, 0},
			},
			"initial(-issued + 2 * pending - cancelled) == 9223372036854775807; change per allowed event: Issue +3, Complete -9223372036854775808, Wait 0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describe(s, tc.law); got != tc.want {
				t.Errorf("describe = %q, want %q", got, tc.want)
			}
		})
	}
}
