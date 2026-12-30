package discovery

import (
	"context"
	"math"
	"slices"
	"testing"
)

func TestLinearIndependentDirections(t *testing.T) {
	// Completed, cancelled, pending and issued are permuted around an
	// independent moving field. Fields 1 and 9 are outside the projection.
	deltas := [][]int64{
		{0, 0, 0, 0, 1, 1, 0, 0, 0, 0},
		{1, 0, 0, 0, -1, 0, 0, 0, 0, 0},
		{0, 0, 0, 1, -1, 0, 0, 0, 0, 0},
		{0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		{0, 0, 1, 0, 0, 0, 0, 0, 0, 0},
		{0, 0, 0, 0, 0, 0, 2, 0, 1, 0},
		{0, 0, 0, 0, 0, 0, 0, 3, 1, 0},
	}
	fields := []int{0, 2, 3, 4, 5, 6, 7, 8}
	want := [][]int64{
		{1, 0, 0, 1, 1, -1, 0, 0, 0, 0},
		{0, 0, 0, 0, 0, 0, 3, 2, -6, 0},
	}
	w := Work{Limits: DefaultLimits()}
	got, err := Linear(context.Background(), deltas, fields, &w)
	if err != nil || !slices.EqualFunc(got, want, slices.Equal[[]int64]) {
		t.Fatalf("directions = %v, %v; want %v", got, err, want)
	}
	if w.Rows != 7 || w.Columns != 8 || w.Rank != 6 || w.Candidates != 2 {
		t.Fatalf("unexpected work: %+v", w)
	}

	// A retry that increments completed destroys only the first relation.
	deltas[3][0]++
	slices.Reverse(deltas)
	got, err = Linear(context.Background(), deltas, fields, &w)
	if err != nil || !slices.EqualFunc(got, want[1:], slices.Equal[[]int64]) || w.Rank != 7 || w.Candidates != 3 {
		t.Fatalf("after retry change: %v, %v, work %+v", got, err, w)
	}
}

func TestLinearSignedLimits(t *testing.T) {
	// The first direction would start with +2^63. Skip it, but charge it
	// and still find directions that use both legal endpoints.
	deltas := [][]int64{
		{1, math.MinInt64, 0, 0, 0, 0},
		{0, 0, math.MinInt64, -1, 0, 0},
		{0, 0, 0, 0, 1, -math.MaxInt64},
	}
	want := [][]int64{
		{0, 0, 1, math.MinInt64, 0, 0},
		{0, 0, 0, 0, math.MaxInt64, 1},
	}
	w := Work{Limits: DefaultLimits()}
	got, err := Linear(context.Background(), deltas, []int{0, 1, 2, 3, 4, 5}, &w)
	if err != nil || !slices.EqualFunc(got, want, slices.Equal[[]int64]) || w.Candidates != 3 || w.Rank != 3 {
		t.Fatalf("directions = %v, %v; want %v, work %+v", got, err, want, w)
	}
}

func TestLinearDegenerate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		deltas [][]int64
		fields []int
		want   [][]int64
		rank   int
	}{
		{"no events", nil, []int{0, 1}, nil, 0},
		{"no integer fields", [][]int64{{0}, {0}}, nil, nil, 0},
		{"zero matrix", [][]int64{{0, 0, 0}}, []int{2, 0}, [][]int64{{1, 0, 0}, {0, 0, 1}}, 0},
		// 2 * MinInt64 wraps to zero, but there is no rational nullspace.
		{"modular only", [][]int64{{2}}, []int{0}, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := Work{Limits: DefaultLimits()}
			got, err := Linear(context.Background(), tc.deltas, tc.fields, &w)
			if err != nil || !slices.EqualFunc(got, tc.want, slices.Equal[[]int64]) || w.Rank != tc.rank || w.Candidates != len(tc.want) {
				t.Fatalf("directions = %v, %v; want %v, work %+v", got, err, tc.want, w)
			}
		})
	}
}

func TestLinearWide(t *testing.T) {
	const n = 129
	fields := make([]int, n)
	deltas := make([][]int64, n-1)
	want := make([]int64, n)
	for i := range fields {
		fields[i], want[i] = i, 1
		if i > 0 {
			d := make([]int64, n)
			d[i-1], d[i] = 1, -1
			deltas[i-1] = d
		}
	}
	w := Work{Limits: DefaultLimits()}
	got, err := Linear(context.Background(), deltas, fields, &w)
	if err != nil || len(got) != 1 || !slices.Equal(got[0], want) || w.Rank != n-1 {
		t.Fatalf("chain lost its conserved sum: %v, %v, work %+v", got, err, w)
	}
}

func TestLinearBounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := Work{Limits: DefaultLimits()}
	if _, err := Linear(ctx, [][]int64{{1}}, []int{0}, &w); err != context.Canceled {
		t.Fatalf("canceled full-rank matrix: %v", err)
	}
	w.Limits.Candidates = 1
	_, err := Linear(context.Background(), [][]int64{{1, math.MinInt64, 0}}, []int{0, 1, 2}, &w)
	if err != ErrLimit || w.Candidates != 1 {
		t.Fatalf("skipped direction failed to consume budget: %v, work %+v", err, w)
	}

	w = Work{Limits: DefaultLimits()}
	const n = linearMaxBits/62 + 2
	fields := make([]int, n)
	deltas := make([][]int64, n-1)
	for i := range fields {
		fields[i] = i
		if i > 0 {
			d := make([]int64, n)
			d[i-1], d[i] = 1, -math.MaxInt64
			deltas[i-1] = d
		}
	}
	if _, err := Linear(context.Background(), deltas, fields, &w); err != ErrLimit || w.Candidates != 0 {
		t.Fatalf("coefficient growth: %v, work %+v", err, w)
	}
	oversized := make([][]int64, linearMaxCells/n+1)
	for i := range oversized {
		oversized[i] = deltas[0]
	}
	if _, err := Linear(context.Background(), oversized, fields, &w); err != ErrLimit {
		t.Fatalf("oversized matrix: %v", err)
	}
}

func TestLinearMalformedProjection(t *testing.T) {
	for _, fields := range [][]int{{-1}, {1}, {0, 0}} {
		w := Work{Limits: DefaultLimits()}
		if _, err := Linear(context.Background(), [][]int64{{1}}, fields, &w); err == nil {
			t.Fatalf("accepted fields %v for one column", fields)
		}
	}
	w := Work{Limits: DefaultLimits()}
	if _, err := Linear(context.Background(), [][]int64{{1}, {}}, []int{0}, &w); err == nil {
		t.Fatal("accepted ragged event matrix")
	}
}
