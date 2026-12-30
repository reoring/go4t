package symbolic

import (
	"context"
	"errors"

	v "github.com/reoring/go4t/verify/symbolic"
)

// A group's removal is atomic. Neither a failed planning branch nor a
// diagnostic about one destination gives permission to drop any of them.
func exclude(ctx context.Context, m *Model, active []Predicate, from uint64, event int, targets []uint64, w *v.Work) (bool, error) {
	err := checkExclusion(ctx, m, active, from, event, targets, w)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, v.ErrLimit) {
		return false, err
	}
	return err == nil, nil
}

func checkExclusion(ctx context.Context, m *Model, active []Predicate, from uint64, event int, targets []uint64, w *v.Work) error {
	width := len(active)
	if err := simulationAttempt(ctx, width, w); err != nil {
		return err
	}
	if event < 0 || event >= len(m.Events) || from>>width != 0 || len(targets) == 0 {
		return errors.New("invalid exclusion row")
	}
	if len(targets) > maxSimulationRows || len(targets) > w.Limits.Edges {
		return cut("SIMULATION_LIMIT")
	}
	bad := simplify(m, m.op("!", "Bool", m.Safe, nil, nil))
	if active[0].Expr == nil || active[0].Expr != bad && simplify(m, active[0].Expr) != bad {
		return errors.New("exclusion projection does not match the target")
	}
	predicates := make([]string, width)
	for i, pred := range active {
		if i != 0 {
			if pred.Expr == nil || pred.Expr.Type != "Bool" {
				return errors.New("invalid exclusion predicate")
			}
			predicates[i] = render(m, pred.Expr, "s")
		}
	}
	b, err := newSimulationLaws(m, predicates)
	if err != nil {
		return err
	}
	if err := b.block(from); err != nil {
		return err
	}
	seen := make(map[uint64]bool, len(targets))
	for _, dst := range targets {
		if dst>>width != 0 || seen[dst] {
			return errors.New("invalid exclusion destination")
		}
		seen[dst] = true
		if dst != from {
			if err := b.block(dst); err != nil {
				return err
			}
		}
	}
	if err := b.transition(ctx, m, from, event, targets, true); err != nil {
		return err
	}
	return b.check(ctx, m, nil)
}
