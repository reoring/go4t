package discovery

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"testing"
)

func TestModularDirectionsWrap(t *testing.T) {
	ctx := context.Background()
	deltas := [][]int64{
		{0, 8, 0, 1, 0, 16, 0},
		{0, -12, 0, 2, 0, -12, 0},
		{0, 2, 0, 0, math.MinInt64, 0, 2},
	}
	// Field 2 never changes, 3 has an odd stride, and 6 is not selected.
	fields := []int{1, 2, 3, 4, 5}
	want := [][]int64{
		{0, math.MinInt64, 0, 0, 0, 0, 0},
		{0, 0, 0, 0, 2, 0, 0},
		{0, 0, 0, 0, 0, 1 << 62, 0},
	}
	w := &Work{Limits: DefaultLimits()}
	got, err := ModularDirections(ctx, deltas, fields, w)
	if err != nil || !slices.EqualFunc(got, want, slices.Equal[[]int64]) || w.Candidates != len(want) {
		t.Fatalf("directions %v, candidates %d, err %v; want %v", got, w.Candidates, err, want)
	}
	start := []int64{0, math.MaxInt64, -9, 5, 1, 3, 1}
	for _, c := range got {
		for j, coefficient := range c {
			if coefficient == 0 {
				continue
			}
			lost := false
			for _, delta := range deltas {
				before, after := start[j], start[j]+delta[j]
				if coefficient*before != coefficient*after {
					t.Fatalf("%v lost on %d -> %d", c, before, after)
				}
				if (coefficient/2)*before != (coefficient/2)*after {
					lost = true
				}
			}
			if !lost {
				t.Fatalf("dividing %v by two did not lose a reachable level", c)
			}
		}
	}
	deltas[2][1]++ // +2 becomes +3; only parity is lost.
	got, err = ModularDirections(ctx, deltas, fields, w)
	if err != nil || !slices.EqualFunc(got, want[1:], slices.Equal[[]int64]) {
		t.Fatalf("odd stride: %v, %v", got, err)
	}
}

func TestModularDirectionsWideBudget(t *testing.T) {
	const n = 129
	ctx := context.Background()
	delta := make([]int64, n)
	fields := make([]int, n)
	for j := range fields {
		delta[j], fields[j] = 2, j
	}
	w := &Work{Limits: Limits{Candidates: n}, Candidates: 1}
	if _, err := ModularDirections(ctx, [][]int64{delta}, fields, w); !errors.Is(err, ErrLimit) || w.Candidates != n {
		t.Fatalf("candidate cutoff: %d, %v", w.Candidates, err)
	}
	w.Limits.Candidates += n
	rows, err := ModularDirections(ctx, [][]int64{delta}, fields, w)
	if err != nil || len(rows) != n || w.Candidates != 2*n {
		t.Fatalf("got %d rows, %d candidates, %v", len(rows), w.Candidates, err)
	}
	got, err := Generators(ctx, rows)
	if err != nil || len(got) != n {
		t.Fatalf("independent parity observations: got %d, %v", len(got), err)
	}
	for i, row := range got {
		if len(row) != n || row[i] != math.MinInt64 || delta[i] != 2 || fields[i] != i {
			t.Fatalf("field %d: %v, stride %d, index %d", i, row, delta[i], fields[i])
		}
	}
}

// Exhaust each cyclic subgroup by addition, independent of the pivot method.
func generatorSpan4(rows [][]int64) map[[2]int64]bool {
	span := map[[2]int64]bool{{}: true}
	for _, row := range rows {
		next := make(map[[2]int64]bool)
		for p := range span {
			for range 4 {
				next[p] = true
				p[0] += row[0]
				p[1] += row[1]
			}
		}
		span = next
	}
	return span
}

func TestGeneratorsScaledExhaustive(t *testing.T) {
	const q int64 = 1 << 62
	var points [][]int64
	for i := range int64(16) {
		points = append(points, []int64{(i / 4) * q, (i % 4) * q})
	}
	for _, x := range points {
		for _, y := range points {
			rows := [][]int64{{0, 0}, {2 * x[0], 2 * x[1]}, {x[0] + y[0], x[1] + y[1]}, x, y, x}
			before := make([][]int64, len(rows))
			for i, row := range rows {
				before[i] = slices.Clone(row)
			}
			want := generatorSpan4([][]int64{x, y})
			got, err := Generators(context.Background(), rows)
			if err != nil || !slices.EqualFunc(rows, before, slices.Equal[[]int64]) {
				t.Fatalf("%v -> %v, err %v", before, rows, err)
			}
			for _, c := range got {
				if !slices.ContainsFunc(rows, func(row []int64) bool { return slices.Equal(row, c) }) {
					t.Fatalf("%v not supplied in %v", c, rows)
				}
			}
			// In a finite module |M/2M| equals the size of the kernel of doubling.
			killed := 0
			for p := range want {
				if 2*p[0] == 0 && 2*p[1] == 0 {
					killed++
				}
			}
			if 1<<len(got) != killed || !maps.Equal(generatorSpan4(got), want) {
				t.Fatalf("rows %v, got %v, want span %v and |M/2M|=%d", rows, got, want, killed)
			}
		}
	}
}

func TestGeneratorsMixedTorsion(t *testing.T) {
	// a has order 2^64, b=(0,q,q) order four, c=(0,0,MinInt64) order two.
	// The earlier rows 2a and 2b cannot replace any of a, a+b, a+b+c.
	const q int64 = 1 << 62
	rows := [][]int64{
		{-2, 2, -6},
		{0, math.MinInt64, math.MinInt64},
		{math.MaxInt64, 1, -3},
		{math.MaxInt64, 1 + q, q - 3},
		{math.MaxInt64, 1 + q, -q - 3},
	}
	got, err := Generators(context.Background(), rows)
	if err != nil || !slices.EqualFunc(got, rows[2:], slices.Equal[[]int64]) {
		t.Fatalf("mixed orders: got %v, %v; want %v", got, err, rows[2:])
	}
}

func TestGeneratorInvalidInputsAndCancellation(t *testing.T) {
	ctx := context.Background()
	w := &Work{Limits: DefaultLimits()}
	ragged := [][]int64{{2}, {2, 4}}
	if _, err := Generators(ctx, ragged); err == nil {
		t.Fatal("reduced rows of different widths")
	}
	if _, err := ModularDirections(ctx, ragged, []int{0}, w); err == nil {
		t.Fatal("used a ragged delta table")
	}
	for _, j := range []int{-1, 1} {
		if _, err := ModularDirections(ctx, ragged[:1], []int{0, j}, w); err == nil || w.Candidates != 0 {
			t.Fatalf("invalid field %d: %d candidates, %v", j, w.Candidates, err)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Generators(ctx, ragged[:1]); !errors.Is(err, context.Canceled) {
		t.Fatalf("reduction after cancellation: %v", err)
	}
	if _, err := ModularDirections(ctx, ragged[:1], []int{0}, w); !errors.Is(err, context.Canceled) || w.Candidates != 0 {
		t.Fatalf("search after cancellation: %d candidates, %v", w.Candidates, err)
	}
}
