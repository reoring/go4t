package discovery

import (
	"context"
	"slices"

	v "github.com/reoring/go4t/verify/discovery"
)

// A region is a sample partition, not evidence of reachability.
type guardRegion struct {
	when []v.Literal
	rows []int
}

// Split only observed Bool/enum values. Extending the existing regions one
// field at a time puts every sub-conjunction before its refinements, without
// constructing the Cartesian product of the fields' domains.
func guardRegions(ctx context.Context, a *analysis, w *v.Work) ([]guardRegion, error) {
	rows := make([]int, len(a.Samples))
	for i := range rows {
		rows[i] = i
	}
	regions := []guardRegion{{rows: rows}}
	for field, f := range a.Fields {
		if f.Type != "Bool" && len(a.Enums[f.Type]) == 0 {
			continue
		}
		for _, parent := range regions {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !guardVaries(a, parent.rows, field, 1) {
				continue // A literal fixed by the prefix is redundant.
			}
			var order []int64
			parts := make(map[int64][]int)
			for _, i := range parent.rows {
				x := a.Samples[i].State[field]
				if parts[x] == nil {
					if w.Guards >= w.Limits.Guards {
						return nil, v.ErrLimit
					}
					w.Guards++
					order = append(order, x)
				}
				parts[x] = append(parts[x], i)
			}
			for _, x := range order {
				if len(parts[x]) < 2 {
					continue
				}
				when := append(slices.Clip(parent.when), v.Literal{Field: field, Value: x})
				regions = append(regions, guardRegion{when: when, rows: parts[x]})
			}
		}
	}
	return regions[1:], nil
}

func guardVaries(a *analysis, rows []int, field int, coefficient int64) bool {
	first := a.Samples[rows[0]].State[field] * coefficient
	for _, i := range rows[1:] {
		if a.Samples[i].State[field]*coefficient != first {
			return true
		}
	}
	return false
}

func guardSubsumes(weak, strong []v.Literal) bool {
	for _, literal := range weak {
		if !slices.Contains(strong, literal) {
			return false
		}
	}
	return true
}

func guarded(ctx context.Context, a *analysis, w *v.Work) ([]v.Law, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(a.Samples) < 2 || w.Limits.Terms < 2 || w.Limits.Bound < 1 ||
		!slices.ContainsFunc(a.Groups, func(g []int) bool { return len(g) >= 2 }) {
		return nil, nil
	}
	regions, err := guardRegions(ctx, a, w)
	if err != nil || len(regions) == 0 {
		return nil, err
	}

	// Measure each direction once. Infer its level from an active sample,
	// never from the (possibly inactive) initial state.
	var laws []v.Law
	values := make([]int64, len(a.Samples))
	fit := func(ts []v.Term) error {
		l := v.Law{Kind: v.Guarded, Terms: ts}
		constant := true
		for i, s := range a.Samples {
			values[i] = l.Measure(s.State)
			constant = constant && values[i] == values[0]
		}
		if constant {
			return ctx.Err() // No guard needed.
		}
		start := len(laws)
	region:
		for _, r := range regions {
			if err := ctx.Err(); err != nil {
				return err
			}
			l.Level = values[r.rows[0]]
			for _, i := range r.rows[1:] {
				if values[i] != l.Level {
					continue region
				}
			}
			for _, prior := range laws[start:] {
				if prior.Level == l.Level && guardSubsumes(prior.Guard, r.when) {
					continue region
				}
			}
			// A fixed contribution can be folded into the level. This also
			// rejects repeated copies of one numeric state under other flags.
			for _, t := range ts {
				if !guardVaries(a, r.rows, t.Field, t.Coefficient) {
					continue region
				}
			}
			if len(laws) == start {
				l.Terms = slices.Clone(ts) // Directions lends its buffer.
			}
			l.Guard = r.when
			laws = append(laws, l)
		}
		return nil
	}

	// Prefer ternary relations in every connected component. Widen only
	// components with no such fit, reusing the visited signed supports.
	var widen [][]v.Term
	for _, group := range a.Groups {
		if len(group) < 2 {
			continue
		}
		base, pending := len(laws), len(widen)
		err := v.Directions(ctx, w, group, 2, 1, func(ts []v.Term) error {
			if err := fit(ts); err != nil {
				return err
			}
			if len(laws) == base && w.Limits.Bound > 1 {
				widen = append(widen, slices.Clone(ts))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(laws) != base {
			widen = slices.Delete(widen, pending, len(widen))
		}
	}
	for _, ts := range widen {
		for guardNextWeights(ts, int64(w.Limits.Bound)) {
			if err := w.Candidate(ctx); err != nil {
				return nil, err
			}
			if err := fit(ts); err != nil {
				return nil, err
			}
		}
	}
	return laws, ctx.Err()
}

// Advance magnitudes in place, preserving signs and skipping the already
// charged all-unit vector. Even coefficients are not cancellable.
func guardNextWeights(ts []v.Term, bound int64) bool {
	for i := len(ts) - 1; i >= 0; i-- {
		step := int64(1)
		if ts[i].Coefficient < 0 {
			step = -1
		}
		if ts[i].Coefficient != step*bound {
			ts[i].Coefficient += step
			return true
		}
		ts[i].Coefficient = step
	}
	return false
}
