package discovery

import (
	"context"
	"errors"
	"math/big"
	"slices"
)

// Bound the projected matrix, each reduced numerator and denominator, and
// the dense results separately. A small projection can have a very wide schema.
const (
	linearMaxCells  = 1 << 16
	linearMaxBits   = 4096
	linearMaxOutput = 1 << 20 // int64 coefficients
)

// Linear solves deltas*c = 0 over Q on the selected fields. Each free column
// proposes one primitive direction, oriented first nonzero positive. Directions
// that don't fit int64 are skipped. These are not all solutions modulo 2^64.
// A row supplies the full record width; without rows there are no proposals.
func Linear(ctx context.Context, deltas [][]int64, fields []int, w *Work) ([][]int64, error) {
	rows, cols := len(deltas), len(fields)
	w.Rows, w.Columns, w.Rank = rows, cols, 0
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rows == 0 || cols == 0 {
		return nil, nil
	}
	if rows > linearMaxCells/cols {
		return nil, ErrLimit
	}
	width := len(deltas[0])
	if !slices.IsSorted(fields) {
		fields = slices.Clone(fields)
		slices.Sort(fields)
	}
	for j, field := range fields {
		if field < 0 || field >= width || j > 0 && field == fields[j-1] {
			return nil, errors.New("discovery: invalid linear field selection")
		}
	}

	a := make([][]big.Rat, rows)
	cells := make([]big.Rat, rows*cols)
	for i, d := range deltas {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(d) != width {
			return nil, errors.New("discovery: ragged linear delta matrix")
		}
		a[i] = cells[i*cols : (i+1)*cols]
		for j, field := range fields {
			if x := d[field]; x != 0 {
				a[i][j].SetInt64(x)
			}
		}
	}
	pivots, err := linearReduce(ctx, a)
	if err != nil {
		return nil, err
	}
	w.Rank = len(pivots)
	if w.Rank == cols {
		return nil, ctx.Err()
	}

	var out [][]int64
	coeff := make([]int64, len(pivots))
	used := 0
	for col := range cols {
		if used < len(pivots) && pivots[used] == col {
			used++
			continue
		}
		if err := w.Candidate(ctx); err != nil {
			return out, err
		}
		// Pivots after a free column already have zero in that column.
		free, ok := linearPrimitive(a, col, coeff[:used])
		if !ok {
			continue
		}
		if width > linearMaxOutput/(len(out)+1) {
			return out, ErrLimit
		}
		c := make([]int64, width)
		c[fields[col]] = free
		for i, x := range coeff[:used] {
			c[fields[pivots[i]]] = x
		}
		out = append(out, c)
	}
	return out, ctx.Err()
}

func linearReduce(ctx context.Context, a [][]big.Rat) ([]int, error) {
	cols := len(a[0])
	pivots := make([]int, 0, min(len(a), cols))
	var product big.Rat
	for col := 0; col < cols && len(pivots) < len(a); col++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := len(pivots)
		p := r
		for p < len(a) && a[p][col].Sign() == 0 {
			p++
		}
		if p == len(a) {
			continue
		}
		pivots = append(pivots, col)
		a[r], a[p] = a[p], a[r]
		// Only trailing entries will be read again. Leave the pivot column
		// in place as the factors for normalization and elimination.
		pivot := a[r]
		for j := col + 1; j < cols; j++ {
			if pivot[j].Sign() != 0 {
				pivot[j].Quo(&pivot[j], &pivot[col])
				if linearTooLarge(&pivot[j]) {
					return nil, ErrLimit
				}
			}
		}
		for i, row := range a {
			if i == r || row[col].Sign() == 0 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for j := col + 1; j < cols; j++ {
				if pivot[j].Sign() == 0 {
					continue
				}
				product.Mul(&row[col], &pivot[j])
				row[j].Sub(&row[j], &product)
				if linearTooLarge(&row[j]) {
					return nil, ErrLimit
				}
			}
		}
	}
	return pivots, nil
}

func linearTooLarge(x *big.Rat) bool {
	return x.Num().BitLen() > linearMaxBits || x.Denom().BitLen() > linearMaxBits
}

// With the free coordinate set to 1, the pivot coordinates are -a[i][col].
// Their least common denominator gives the primitive scale. Orient it before
// testing the asymmetric signed limits, since -2^63 is representable.
func linearPrimitive(a [][]big.Rat, col int, coeff []int64) (int64, bool) {
	scale := big.NewInt(1)
	var gcd, x big.Int
	first := 0
	for i := range coeff {
		q := &a[i][col]
		if q.Sign() == 0 {
			continue
		}
		if first == 0 {
			first = -q.Sign()
		}
		d := q.Denom()
		gcd.GCD(nil, nil, scale, d)
		scale.Quo(scale, &gcd).Mul(scale, d)
		if scale.BitLen() > 64 {
			return 0, false
		}
	}
	if first < 0 {
		scale.Neg(scale)
	}
	if !scale.IsInt64() {
		return 0, false
	}
	for i := range coeff {
		q := &a[i][col]
		if q.Sign() == 0 {
			coeff[i] = 0
			continue
		}
		x.Quo(scale, q.Denom()).Mul(&x, q.Num()).Neg(&x)
		if !x.IsInt64() {
			return 0, false
		}
		coeff[i] = x.Int64()
	}
	return scale.Int64(), true
}
