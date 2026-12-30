package discovery

import (
	"context"
	"math"

	v "github.com/reoring/go4t/verify/discovery"
)

// suggest considers changes to one constant increment, not edits to the model.
// A restored equation alone says nothing about the intended event semantics.
func suggest(ctx context.Context, a *analysis, claims []v.Law, event int, w *v.Work) ([]repair, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.Allowed != "" || len(claims) == 0 || event < 0 || event >= len(a.Events) ||
		len(a.Deltas) != len(a.Events) || len(a.Initial) != len(a.Fields) {
		return nil, nil
	}
	for _, delta := range a.Deltas {
		if len(delta) != len(a.Fields) {
			return nil, nil
		}
	}

	// For a translation, the change in each observation is state independent.
	// This also covers affine preservation: the initial state witnesses its premise.
	type constraint struct {
		fixed bool   // a currently satisfied equation would be broken by either sign
		hits  [2]int // number of broken equations restored by each sign
	}
	changes := [...]int64{-1, 1}
	constraints := make([]constraint, len(a.Fields))
	broken := 0
	for _, l := range claims {
		if !repairApplicable(a, l) || l.Measure(a.Initial) != l.Level {
			return nil, nil
		}
		var drift int64
		for i, delta := range a.Deltas {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			d := l.Measure(delta)
			if l.Kind == v.Balance {
				d -= l.Flow[i]
			}
			if i == event {
				drift = d
			} else if d != 0 {
				return nil, nil
			}
		}
		if drift != 0 {
			broken++
		}
		// Accumulate the sparse constraints once. An absent term cannot
		// repair a broken equation. Both signs can work in wrapping Int.
		for _, term := range l.Terms {
			c := &constraints[term.Field]
			if drift == 0 {
				c.fixed = true
				continue
			}
			for j, change := range changes {
				if drift+change*term.Coefficient == 0 {
					c.hits[j]++
				}
			}
		}
	}
	if broken == 0 {
		return nil, nil
	}

	var out []repair
	for _, field := range a.Ints {
		c := &constraints[field]
		d := a.Deltas[event][field]
		for j, change := range changes {
			if err := w.Candidate(ctx); err != nil {
				return nil, err
			}
			// The equations wrap, but the replacement literal must fit.
			if c.fixed || c.hits[j] != broken ||
				(d == math.MinInt64 && change < 0) || (d == math.MaxInt64 && change > 0) {
				continue
			}
			out = append(out, repair{Event: a.Events[event], Field: a.Fields[field].Name, Adjustment: change})
		}
	}
	return out, nil
}

func repairApplicable(a *analysis, l v.Law) bool {
	if len(l.Guard) != 0 || len(l.Terms) == 0 {
		return false
	}
	prev := -1
	for _, t := range l.Terms {
		if t.Field <= prev || t.Field >= len(a.Fields) || a.Fields[t.Field].Type != "Int" || t.Coefficient == 0 {
			return false
		}
		prev = t.Field
	}
	switch l.Kind {
	case v.Conservation, v.Modular, v.Affine:
		return len(l.Flow) == 0
	case v.Balance:
		return len(l.Flow) == len(a.Events)
	default:
		return false
	}
}
