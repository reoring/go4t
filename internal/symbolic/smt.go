package symbolic

import (
	"context"
	"errors"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/smt"
	v "github.com/reoring/go4t/verify/symbolic"
)

func hybridPost(m *Model, active []Predicate, native v.Post, w *v.Work) v.Post {
	return smtPost(m, active, native, w, smt.Solve)
}

func smtPost(m *Model, active []Predicate, native v.Post, w *v.Work, solve func(context.Context, verify.Formula) smt.Result) v.Post {
	all := uint64(1)<<len(active) - 1
	compiled := make([]*smtTransition, len(m.Next))
	return func(ctx context.Context, from uint64, event int) ([]v.Cube, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := native(ctx, from, event)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		permit := m.Permit[event]
		if len(row) == 0 || permit.Op == "const" && permit.N == 0 {
			return nil, nil
		}
		if compiled[event] == nil {
			compiled[event] = encodeSMT(m, active, event)
		}
		q := compiled[event]
		var out []v.Cube
		// Query a whole cube first. UNSAT prunes it and UNKNOWN keeps it.
		// A replayed SAT witness settles just one word: reuse it down one
		// branch and ask about each sibling, without enumerating a powerset.
		var visit func(v.Cube, uint64, bool) error
		visit = func(c v.Cube, witness uint64, have bool) error {
			if !have {
				if err := ctx.Err(); err != nil {
					return err
				}
				if w.Queries >= w.Limits.Queries {
					return cut("SMT_QUERY_LIMIT")
				}
				w.Queries++
				r := solve(ctx, q.formula(from, c))
				if err := ctx.Err(); err != nil {
					return err
				}
				switch r.Status {
				case smt.UNSAT:
					return nil
				case smt.SAT:
					witness, have = smtWitness(m, active, from, event, r.Model)
					if !have || !c.Contains(witness) {
						return errors.New("SMT_WITNESS_MISMATCH")
					}
				default:
					out = append(out, c)
					return nil
				}
			}
			free := all &^ c.Known
			if free == 0 {
				out = append(out, c)
				return nil
			}
			bit := free & -free
			left, right := c, c
			left.Known |= bit
			right.Known |= bit
			right.Value |= bit
			i := len(out)
			if err := visit(left, witness, witness&bit == 0); err != nil {
				return err
			}
			if err := visit(right, witness, witness&bit != 0); err != nil {
				return err
			}
			if len(out) == i+2 && out[i] == left && out[i+1] == right {
				out = append(out[:i], c)
			}
			return nil
		}
		for _, c := range row {
			if (c.Value^from)&c.Known&q.frame != 0 {
				continue
			}
			c.Known |= q.frame
			c.Value |= from & q.frame
			if q.frame == all && permit.Op == "const" {
				return []v.Cube{c}, nil
			}
			if err := visit(c, 0, false); err != nil {
				return nil, err // never expose a truncated row
			}
		}
		return out, nil
	}
}

// This checks a local edge, not reachability from the original start.
func smtWitness(m *Model, active []Predicate, from uint64, event int, model []any) (uint64, bool) {
	if len(model) != len(m.Fields) {
		return 0, false
	}
	state := make([]int64, len(model))
	for i, f := range m.Fields {
		if f.Type == "Bool" {
			b, ok := model[i].(bool)
			if !ok {
				return 0, false
			}
			if b {
				state[i] = 1
			}
			continue
		}
		n, ok := model[i].(int64)
		if !ok || f.Type != "Int" && uint64(n) >= uint64(len(m.Enums[f.Type])) {
			return 0, false
		}
		state[i] = n
	}
	if project(active, state) != from || m.Permit[event].Value(state) == 0 {
		return 0, false
	}
	next := make([]int64, len(state))
	for i, x := range m.Next[event] {
		next[i] = x.Value(state)
	}
	return project(active, next), true
}
