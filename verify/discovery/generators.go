package discovery

import (
	"context"
	"fmt"
	"math/bits"
)

// Limit dense output or residual storage to 32 MiB of int64 coefficients.
// Check by division, before allocating a row, even with a large candidate limit.
const generatorMaxCells = 4 << 20

func generatorWidth(ctx context.Context, rows [][]int64) (int, error) {
	if err := ctx.Err(); err != nil || len(rows) == 0 {
		return 0, err
	}
	width := len(rows[0])
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if len(row) != width {
			return 0, fmt.Errorf("discovery: row %d has width %d, want %d", i, len(row), width)
		}
	}
	return width, nil
}

// ModularDirections returns one full-width congruence per selected changing
// field with a nonzero conserved multiple. It does not search combinations of
// fields. Each generated direction costs one candidate, regardless of stride.
func ModularDirections(ctx context.Context, deltas [][]int64, fields []int, w *Work) ([][]int64, error) {
	width, err := generatorWidth(ctx, deltas)
	if err != nil {
		return nil, err
	}
	for _, field := range fields {
		if field < 0 || field >= width {
			return nil, fmt.Errorf("discovery: field %d outside delta width %d", field, width)
		}
	}
	var out [][]int64
	for _, field := range fields {
		var changed uint64
		for i, delta := range deltas {
			if i%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			changed |= uint64(delta[field])
			if changed&1 != 0 {
				break
			}
		}
		// The OR has the minimum valuation k of the strides. Some stride
		// is 2^k times an odd unit, so the annihilator is (2^(64-k)).
		k := bits.TrailingZeros64(changed)
		if k == 0 || k == 64 { // odd stride or unchanged field
			continue
		}
		if len(out) >= generatorMaxCells/width {
			return nil, ErrLimit
		}
		if err := w.Candidate(ctx); err != nil {
			return nil, err
		}
		c := make([]int64, width)
		c[field] = int64(uint64(1) << (64 - k))
		out = append(out, c)
	}
	return out, nil
}

// Generators selects a minimum-count subset spanning the supplied observations
// over Z/(2^64). The returned rows refer to the originals, not their reductions.
// Only observations with the same semantics should be reduced together.
func Generators(ctx context.Context, rows [][]int64) ([][]int64, error) {
	width, err := generatorWidth(ctx, rows)
	if err != nil || width == 0 {
		return nil, err
	}
	type pivot struct {
		row        []int64
		col, shift int
	}
	var pivots []pivot
	var kept [][]int64
	var scratch []int64
	maxRows := generatorMaxCells / width

	// Revisit the input by increasing 2-adic valuation rather than copying
	// the whole matrix. A reduction cannot decrease a row's valuation, so a
	// skipped row cannot become eligible later in this pass. At most 64 passes.
	for level := 0; level < 64; {
		next := 64
		for _, original := range rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(pivots) >= maxRows {
				return nil, ErrLimit
			}
			r := original
			reduced := false
			for _, p := range pivots {
				if r[p.col] == 0 {
					continue
				}
				// p[col] = 2^shift * u, r[col] = 2^shift * a. The
				// multiplier u is odd: u*r - a*p clears this coordinate
				// invertibly, without dividing either observation by 2.
				u, a := p.row[p.col]>>p.shift, r[p.col]>>p.shift
				if scratch == nil {
					scratch = make([]int64, width)
				}
				for j, x := range p.row {
					scratch[j] = u*r[j] - a*x
				}
				r = scratch
				reduced = true
			}
			shift, col := 64, 0
			for j, x := range r {
				if k := bits.TrailingZeros64(uint64(x)); k < shift {
					shift, col = k, j
					if shift == level {
						break
					}
				}
			}
			if shift > level {
				next = min(next, shift)
				continue
			}
			// The pivot coordinate has the order of the whole residual.
			// Later residuals vanish there, so these cyclic summands are
			// independent. Each contributes one dimension to M/2M.
			kept = append(kept, original)
			if len(kept) == width {
				return kept, nil
			}
			pivots = append(pivots, pivot{r, col, shift})
			if reduced {
				scratch = nil // now owned by the pivot
			}
		}
		level = next
	}
	return kept, nil
}
