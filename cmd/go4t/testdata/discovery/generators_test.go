package discovery

import (
	"maps"
	"math"
	"math/bits"
	"slices"
	"strings"
	"testing"
)

// generators selects a minimum-count subset spanning the supplied observations,
// not necessarily the sparsest one or the entire kernel of a transition table.
// Each residual pivot has maximum order in its row at the pivot coordinate.
// Thus a multiple zero there kills the whole row, and later rows vanish there:
// the residual pivots give a direct sum of nonzero cyclic 2-groups. Each adds
// one dimension to M/2M, a lower bound on the number of generators of M.
func generators(rows []vector) []vector {
	type candidate struct{ original, residual vector }
	work := make([]candidate, len(rows))
	for i, r := range rows {
		if len(r) != len(rows[0]) {
			panic("dimension mismatch")
		}
		work[i] = candidate{r, slices.Clone(r)}
	}
	var kept []vector
	for len(work) > 0 {
		shift, best, col := 64, 0, 0
		for i, w := range work {
			for j, x := range w.residual {
				if v := bits.TrailingZeros64(uint64(x)); v < shift {
					shift, best, col = v, i, j
				}
			}
		}
		if shift == 64 {
			break
		}
		// Each residual is its original times a unit plus earlier pivots.
		p := work[best].residual
		kept = append(kept, work[best].original)
		work[best] = work[len(work)-1]
		work = work[:len(work)-1]

		// p[col] = 2^shift * u, r[col] = 2^shift * a. Only use the
		// high bits as multipliers: r <- u*r - a*p is invertible since
		// u is odd. Never cancel 2^shift from an observation.
		u := p[col] >> shift
		for _, w := range work {
			r := w.residual
			if r[col] == 0 {
				continue
			}
			a := r[col] >> shift
			for j, x := range p {
				r[j] = u*r[j] - a*x
			}
		}
	}
	return kept
}

// Independent oracle: four additions exhaust each scaled row's cyclic group.
func generatorsSpan4(rows []vector) map[[2]int64]bool {
	span := map[[2]int64]bool{{}: true}
	for _, r := range rows {
		next := make(map[[2]int64]bool)
		for p := range span {
			for range 4 {
				next[p] = true
				p[0] += r[0]
				p[1] += r[1]
			}
		}
		span = next
	}
	return span
}

func TestGeneratorsSpan(t *testing.T) {
	const q int64 = 1 << 62
	var points []vector
	for i := range int64(16) {
		points = append(points, vector{(i / 4) * q, (i % 4) * q})
	}
	for _, x := range points {
		for _, y := range points {
			rows := []vector{{0, 0}, {2 * x[0], 2 * x[1]}, {x[0] + y[0], x[1] + y[1]}, x, y, x}
			before := make([]vector, len(rows))
			for i, r := range rows {
				before[i] = slices.Clone(r)
			}
			want := generatorsSpan4([]vector{x, y})
			got := generators(rows)
			if !slices.EqualFunc(rows, before, slices.Equal[vector]) {
				t.Fatalf("input changed: %v -> %v", before, rows)
			}
			// For finite M, |M/2M| = |ker(2: M -> M)|.
			killed := 0
			for p := range want {
				if 2*p[0] == 0 && 2*p[1] == 0 {
					killed++
				}
			}
			if 1<<len(got) != killed || !maps.Equal(generatorsSpan4(got), want) {
				t.Fatalf("rows=%v got=%v want span=%v |M/2M|=%d", rows, got, want, killed)
			}
		}
	}
	t.Logf("compared all %d ordered pairs in (2^62 Int)^2 with combinations, duplicates and zero", len(points)*len(points))
}

func TestGeneratorsCertificates(t *testing.T) {
	m := model{[]string{"u", "v", "w"}, vector{math.MaxInt64, 2, 1},
		[]string{"Move", "Tick"}, []vector{{1, -1, 0}, {0, 0, 2}}}
	values := []int64{0, math.MinInt64, 2, -3, 1}
	var rows []vector
	for _, a := range values {
		for _, b := range values {
			for _, c := range values {
				r := vector{a, b, c}
				if dot(r, m.deltas[0]) == 0 && dot(r, m.deltas[1]) == 0 {
					rows = append(rows, r)
				}
			}
		}
	}
	got := generators(rows)
	if len(got) != 2 {
		t.Fatalf("expected two generators including even torsion, got %v", got)
	}
	for _, c := range got {
		if out, code := checkGT(t, m.certificate(c)); code != 0 {
			t.Fatalf("generator %v: %s", c, out)
		}
	}
	m.deltas[1][2]++
	next := slices.Clone(m.start)
	next[2] += m.deltas[1][2]
	lost := 0
	for _, c := range got {
		out, code := checkGT(t, m.certificate(c))
		if dot(c, next) == dot(c, m.start) {
			if code != 0 {
				t.Fatalf("unchanged %v: %s", c, out)
			}
			continue
		}
		if code != 1 || !strings.Contains(out, "law conserved: stuck normal forms differ") {
			t.Fatalf("expected Tick to break %v: %s", c, out)
		}
		lost++
	}
	if lost == 0 {
		t.Fatal("no generator detected the odd Tick from initial")
	}
	t.Logf("bounded search: %d conserved rows -> %v; %d lost on first Tick (+2 to +3)", len(rows), got, lost)
}
