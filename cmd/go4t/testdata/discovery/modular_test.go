package discovery

import (
	"math"
	"math/bits"
	"slices"
	"strings"
	"testing"
)

// modular returns one generator per changing field with a nonzero conserved
// multiple. The OR has the minimum trailing-zero count k across all events.
// Some delta is 2^k times an odd unit, so c*delta vanishes for every event
// modulo 2^64 exactly when c is a multiple of 2^(64-k).
func modular(m model) []vector {
	var laws []vector
	for j := range m.fields {
		var changed uint64
		for _, d := range m.deltas {
			changed |= uint64(d[j])
		}
		k := bits.TrailingZeros64(changed)
		if k == 0 || k == 64 { // odd stride, or unchanged even over the integers
			continue
		}
		c := make(vector, len(m.fields))
		c[j] = int64(uint64(1) << (64 - k))
		laws = append(laws, c)
	}
	return laws
}

func TestModular(t *testing.T) {
	m := model{
		fields: []string{"a", "b", "c", "d", "f"},
		start:  vector{5, math.MaxInt64, -9, 1, 3},
		events: []string{"Idle", "Jump", "Back", "Move"},
		deltas: []vector{
			{0, 0, 0, 0, 0},
			{1, 8, 0, 0, 16},
			{2, -12, 0, 0, -12},
			{0, 2, 0, math.MinInt64, 0},
		},
	}
	laws := modular(m)
	want := []vector{
		{0, math.MinInt64, 0, 0, 0}, // b mod 2
		{0, 0, 0, 2, 0},             // d mod 2^63
		{0, 0, 0, 0, 1 << 62},       // f mod 4
	}
	if !slices.EqualFunc(laws, want, slices.Equal[vector]) {
		t.Fatalf("generators %v, want %v (a has an odd stride, c never moves)", laws, want)
	}
	t.Logf("single-field multiples mod 2^64 only; %d delta cells scanned, %d generators, no coefficient enumeration or cross-field search", len(m.fields)*len(m.deltas), len(laws))

	// Replay the last event directly from initial(), including signed overflow.
	last := len(m.events) - 1
	move := func() vector {
		next := slices.Clone(m.start)
		for j, d := range m.deltas[last] {
			next[j] += d
		}
		return next
	}
	next := move()
	if next[1] != math.MinInt64+1 || next[3] != math.MinInt64+1 {
		t.Fatalf("unexpected boundary step: %v -> %v", m.start, next)
	}
	for _, c := range laws {
		level := dot(c, m.start)
		if dot(c, next) != level {
			t.Fatalf("%v lost on %v -> %v", c, m.start, next)
		}
		text := m.certificate(c)
		if out, status := checkGT(t, text); status != 0 {
			t.Fatalf("checking %v: %s", c, out)
		}
		t.Logf("checked %v at level %d: %d bytes, %d event branches", c, level, len(text), len(m.events))
	}

	// A failed proof alone is not a counterexample. Require a one-step loss.
	reject := func(c, after vector) {
		t.Helper()
		x, y := dot(c, m.start), dot(c, after)
		if x == y {
			t.Fatalf("no witness for %v on %v -> %v", c, m.start, after)
		}
		out, status := checkGT(t, m.certificate(c))
		if status != 1 || !strings.Contains(out, "law conserved: stuck normal forms differ") || strings.Contains(out, "law level:") {
			t.Fatalf("expected conservation failure for %v: %s", c, out)
		}
		t.Logf("rejected %v: %v --%s--> %v changes measure %d -> %d", c, m.start, m.events[last], after, x, y)
	}
	cancelled := slices.Clone(laws[1])
	cancelled[3] /= 2 // 2*d is conserved, but d is not.
	reject(cancelled, next)

	m.fields = []string{"p", "q", "r", "u", "v"}
	if renamed := modular(m); !slices.EqualFunc(renamed, laws, slices.Equal[vector]) {
		t.Fatalf("renaming changed generators: %v", renamed)
	}
	m.deltas[last][1]++ // +2 becomes +3; only parity is lost.
	if mutant := modular(m); !slices.EqualFunc(mutant, laws[1:], slices.Equal[vector]) {
		t.Fatalf("odd-stride generators: %v, want %v", mutant, laws[1:])
	}
	reject(laws[0], move())
}
