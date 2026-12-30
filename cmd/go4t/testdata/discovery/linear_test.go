package discovery

import (
	"math"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

// linear solves D*c = 0 over Q using only the event deltas. Each free
// column yields one independent direction, not a generating set over Z/2^64.
func linear(m model) []vector {
	n := len(m.fields)
	a := make([][]big.Rat, len(m.deltas))
	for i, d := range m.deltas {
		a[i] = make([]big.Rat, n)
		for j, x := range d {
			a[i][j].SetInt64(x)
		}
	}

	var pivots, free []int
	var factor, product big.Rat
	for col := range n {
		r := len(pivots)
		p := r
		for p < len(a) && a[p][col].Sign() == 0 {
			p++
		}
		if p == len(a) {
			free = append(free, col)
			continue
		}
		pivots = append(pivots, col)
		a[r], a[p] = a[p], a[r]
		factor.Set(&a[r][col])
		for j := col; j < n; j++ {
			a[r][j].Quo(&a[r][j], &factor)
		}
		for i, row := range a {
			if i == r || row[col].Sign() == 0 {
				continue
			}
			factor.Set(&row[col])
			for j := col; j < n; j++ {
				product.Mul(&factor, &a[r][j])
				row[j].Sub(&row[j], &product)
			}
		}
	}

	var laws []vector
	for _, col := range free {
		v := make([]big.Rat, n)
		v[col].SetInt64(1)
		for i, pivot := range pivots {
			v[pivot].Neg(&a[i][col])
		}
		if c := linearPrimitive(v); c != nil {
			laws = append(laws, c)
		}
	}
	return laws
}

// The free coordinate is 1, so the least common denominator gives a
// primitive vector. Orient it before checking the asymmetric int64 limits.
func linearPrimitive(v []big.Rat) vector {
	scale := big.NewInt(1)
	var gcd, x big.Int
	sign := 0
	for i := range v {
		if sign == 0 {
			sign = v[i].Sign()
		}
		d := v[i].Denom()
		gcd.GCD(nil, nil, scale, d)
		scale.Quo(scale, &gcd).Mul(scale, d)
	}
	if sign < 0 {
		scale.Neg(scale)
	}
	c := make(vector, len(v))
	for i := range v {
		x.Quo(scale, v[i].Denom()).Mul(&x, v[i].Num())
		if !x.IsInt64() {
			return nil
		}
		c[i] = x.Int64()
	}
	return c
}

func linearCheck(t *testing.T, m model, c vector) {
	t.Helper()
	text := m.certificate(c)
	start := time.Now()
	if out, status := checkGT(t, text); status != 0 {
		t.Fatalf("checking %v: %s", c, out)
	}
	t.Logf("checked %v at level %d: %d bytes, %d event branches, recheck %s", c, dot(c, m.start), len(text), len(m.events), time.Since(start))
}

// Permute completed, cancelled, pending, issued; interleave an independent
// moving field and add a subsystem with two distinct pivot denominators.
func linearMixed(broken bool) model {
	m := model{
		fields: []string{"a", "b", "c", "d", "e", "f", "g", "h"},
		start:  vector{math.MaxInt64, 13, 0, 0, 0, 4, -2, 1},
		events: []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta", "Eta"},
	}
	for _, d := range requests(broken).deltas {
		m.deltas = append(m.deltas, vector{d[2], 0, d[3], d[1], d[0], 0, 0, 0})
	}
	m.deltas = append(m.deltas, vector{0, 1, 0, 0, 0, 0, 0, 0},
		vector{0, 0, 0, 0, 0, 2, 0, 1}, vector{0, 0, 0, 0, 0, 0, 3, 1})
	return m
}

func TestLinear(t *testing.T) {
	for _, tc := range []struct {
		fixture func(bool) model
		want    []vector
	}{
		{requests, []vector{{1, -1, -1, -1}}},
		{linearMixed, []vector{{1, 0, 1, 1, -1, 0, 0, 0}, {0, 0, 0, 0, 0, 3, 2, -6}}},
	} {
		m, bad := tc.fixture(false), tc.fixture(true)
		laws, left := linear(m), linear(bad)
		t.Logf("exact elimination on %dx%d deltas: %v; after mutation: %v", len(m.deltas), len(m.fields), laws, left)
		if !slices.EqualFunc(laws, tc.want, slices.Equal[vector]) || !slices.EqualFunc(left, tc.want[1:], slices.Equal[vector]) {
			t.Fatalf("expected %v with only the first direction lost", tc.want)
		}
		for _, c := range laws {
			linearCheck(t, m, c)
		}
		for _, c := range left {
			linearCheck(t, bad, c)
		}

		c := laws[0]
		out, status := checkGT(t, bad.certificate(c))
		if status != 1 || !strings.Contains(out, "law conserved: stuck normal forms differ") {
			t.Fatalf("expected preservation failure for %v: %s", c, out)
		}
		next := slices.Clone(bad.start)
		for i, d := range bad.deltas[3] {
			next[i] += d
		}
		before, after := dot(c, bad.start), dot(c, next)
		if before == after {
			t.Fatal("mutation has no one-step witness")
		}
		t.Logf("reachable loss on %s: %d -> %d", bad.events[3], before, after)
	}
}
