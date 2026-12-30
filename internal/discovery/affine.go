package discovery

import (
	"context"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

// affine searches primitive links, not proofs. Sample differences constrain
// the coefficients; the simultaneous symbolic assignments constrain how a
// proposed level can be preserved even away from the sampled states.
func affine(ctx context.Context, a *analysis, w *v.Work) ([]v.Law, error) {
	if w.Limits.Terms < 2 || ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var laws []v.Law
	var ts []v.Term
	coeff := make([]int64, len(a.Initial))
	linked := make([]bool, len(a.Initial))
	form := make(map[int]int64)
	for _, group := range a.Groups {
		if len(group) < 2 {
			continue
		}
		fields, err := affineFields(ctx, a, group, linked, form)
		if err != nil {
			return nil, err
		}
		if len(fields) < 2 {
			continue
		}
		pivots, free, err := affinePivots(ctx, a, fields, linked, coeff)
		if err != nil {
			return nil, err
		}
		minTerms := 2
		if len(pivots) != 0 {
			minTerms = 1 // Back substitution can supply the other terms.
		}
		err = v.Directions(ctx, w, free, minTerms, w.Limits.Bound, func(direction []v.Term) error {
			for _, f := range free {
				coeff[f] = 0
			}
			for _, t := range direction {
				coeff[t.Field] = t.Coefficient
			}
			for i := len(pivots) - 1; i >= 0; i-- {
				p := pivots[i]
				coeff[p.field] = -(v.Law{Terms: p.rest}).Measure(coeff)
			}
			ts = affineTerms(ts[:0], fields, coeff, w.Limits)
			if len(ts) == 0 {
				return nil
			}
			l := v.Law{Kind: v.Affine, Terms: ts}
			l.Level = l.Measure(a.Initial)
			for _, s := range a.Samples {
				if l.Measure(s.State) != l.Level {
					return nil
				}
			}
			if affinePreserved(a, l, form) {
				laws = append(laws, observation(v.Affine, ts, a.Initial))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return laws, ctx.Err()
}

// Back substitution can change both the leading sign and the support.
// Search primitive vectors; never divide an even modular equality.
func affineTerms(ts []v.Term, fields []int, coeff []int64, limits v.Limits) []v.Term {
	bound, sign := int64(limits.Bound), int64(1)
	var gcd int64
	for _, f := range fields {
		c := coeff[f]
		if c == 0 {
			continue
		}
		if c < -bound || c > bound || len(ts) == limits.Terms {
			return ts[:0]
		}
		if len(ts) == 0 && c < 0 {
			sign = -1
		}
		ts = append(ts, v.Term{Field: f, Coefficient: sign * c})
		if c < 0 {
			c = -c
		}
		for c != 0 {
			gcd, c = c, gcd%c
		}
	}
	if len(ts) < 2 || gcd != 1 {
		return ts[:0]
	}
	return ts
}

// affineAdd accumulates scale*x in old-state coordinates, with -1 for the
// constant. A phase choice is not a linear assignment.
func affineAdd(row map[int]int64, x *symbolic.Expr, scale int64) bool {
	switch x.Op {
	case "field":
		row[int(x.N)] += scale
	case "const":
		row[-1] += scale * x.N
	case "+":
		return affineAdd(row, x.A, scale) && affineAdd(row, x.B, scale)
	case "-":
		return affineAdd(row, x.A, scale) && affineAdd(row, x.B, -scale)
	case "*":
		if x.A.Op == "const" {
			return affineAdd(row, x.B, scale*x.A.N)
		}
		return x.B.Op == "const" && affineAdd(row, x.A, scale*x.B.N)
	default:
		return false
	}
	return true
}

// Mark the inputs and outputs of non-translation assignments. In a mixed
// group these seed the search, rather than incidental additive counters.
func affineFields(ctx context.Context, a *analysis, group []int, linked []bool, form map[int]int64) ([]int, error) {
	var fields, inputs []int
	mixed := false
field:
	for _, f := range group {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		varies := false
		for _, s := range a.Samples {
			if s.State[f] != a.Initial[f] {
				varies = true
				break
			}
		}
		if !varies {
			continue
		}
		inputs = inputs[:0]
		translation := true
		for e, row := range a.Next {
			if a.Permit[e].Op == "const" && a.Permit[e].N == 0 {
				continue
			}
			clear(form)
			if !affineAdd(form, row[f], 1) {
				continue field
			}
			translation = translation && form[f] == 1
			for j, c := range form {
				if j >= 0 && j != f && c != 0 {
					inputs = append(inputs, j)
				}
			}
		}
		fields = append(fields, f)
		if !translation || len(inputs) != 0 {
			mixed, linked[f] = true, true
			for _, j := range inputs {
				linked[j] = true
			}
		}
	}
	if !mixed {
		for _, f := range fields {
			linked[f] = true
		}
	}
	return fields, nil
}

// For an unrestricted event x' = A*x+b and a primitive c, preservation of
// c*x=L requires c*A=k*c and c*b=(1-k)*L. This covers resets (k=0) and
// translations (k=1) without assuming the initial level holds everywhere.
func affinePreserved(a *analysis, l v.Law, form map[int]int64) bool {
	var unit v.Term
	for _, t := range l.Terms {
		if t.Coefficient&1 != 0 {
			unit = t
			break
		}
	}
	inv := affineInverse(unit.Coefficient)
	for e, row := range a.Next {
		if a.Permit[e].Op != "const" || a.Permit[e].N == 0 {
			continue // A restricted domain need not satisfy the global identity.
		}
		clear(form)
		for _, t := range l.Terms {
			affineAdd(form, row[t.Field], t.Coefficient)
		}
		k := form[unit.Field] * inv
		form[-1] += (k - 1) * l.Level
		for _, t := range l.Terms {
			form[t.Field] -= k * t.Coefficient
		}
		for _, c := range form {
			if c != 0 {
				return false
			}
		}
	}
	return true
}

// In wrapping Int only odd numbers are units. Each iteration squares the
// error 1-x*y, doubling the number of correct low bits.
func affineInverse(x int64) int64 {
	y := int64(1)
	for range 6 {
		y *= 2 - x*y
	}
	return y
}

type affinePivot struct {
	field int
	rest  []v.Term
}

// Each sample gives (s-initial)*c=0. Prefer eliminating unlinked counters:
// they can still supply a necessary offset, but free ones don't generate
// combinations of unrelated observations. Even-only rows are never divided;
// they still participate in the final sample filter.
func affinePivots(ctx context.Context, a *analysis, fields []int, linked []bool, row []int64) ([]affinePivot, []int, error) {
	var pivots []affinePivot
	for _, s := range a.Samples {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		for _, f := range fields {
			row[f] = s.State[f] - a.Initial[f]
		}
		for _, p := range pivots {
			if x := row[p.field]; x != 0 {
				row[p.field] = 0
				for _, t := range p.rest {
					row[t.Field] -= x * t.Coefficient
				}
			}
		}
		unit := -1
		for _, f := range fields {
			if row[f]&1 != 0 {
				unit = f
				if !linked[f] {
					break
				}
			}
		}
		if unit < 0 {
			continue
		}
		inv := affineInverse(row[unit])
		p := affinePivot{field: unit}
		for _, j := range fields {
			if j != unit && row[j] != 0 {
				p.rest = append(p.rest, v.Term{Field: j, Coefficient: inv * row[j]})
			}
		}
		pivots = append(pivots, p)
		if len(pivots) == len(fields) {
			return nil, nil, nil
		}
	}
	for _, f := range fields {
		row[f] = 0
	}
	for _, p := range pivots {
		row[p.field] = 1
	}
	var free []int
	for _, f := range fields {
		if row[f] == 0 && linked[f] {
			free = append(free, f)
		}
	}
	return pivots, free, nil
}
