package linear

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// CoreEvidence describes a conflict among observed responses, not a shorter
// history. Required lists call IDs in response order. For each, Necessity gives
// a legal order with that one additional response relaxed. An empty order
// is distinct from a missing order.
type CoreEvidence struct {
	Required  []uint64            `json:"required,omitempty"`
	Necessity map[uint64][]uint64 `json:"necessity,omitempty"`
	Minimal   bool                `json:"minimal"`
}

// Core keeps the original outcome and cumulative work. If reduction stops
// after a violation, Required still conflicts, but Reason explains the stop
// and no minimality or necessity evidence is claimed.
type Core struct {
	Result
	CoreEvidence
}

// ConflictCore finds an inclusion-minimal (not necessarily smallest) set of
// responses. It preserves all invocations, including previously pending ones.
// All searches and necessity replays share the same configuration budget.
func ConflictCore[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], limits Limits) Core {
	s, full := checkFull(ctx, m, h, limits)
	c := Core{Result: full}
	if full.Outcome != NonLinearizable {
		return c
	}
	cut := s.firstBad(full)
	if cut.Outcome != NonLinearizable {
		c.Reason = cut.Reason
	} else {
		for *s.calls[s.ends[len(s.ends)-1]].Return > cut.Prefix {
			s.ends = s.ends[:len(s.ends)-1]
		}
		orders, err := s.reduceCore(cut.Prefix)
		if err != nil {
			c.Reason = err.Error()
		} else {
			c.Minimal, c.Necessity = true, orders
		}
	}
	c.Work = s.work
	c.Required = make([]uint64, len(s.ends))
	for j, i := range s.ends {
		c.Required[j] = s.calls[i].ID
	}
	return c
}

func (s *search[S, Op, Reply]) reduceCore(cut uint64) (map[uint64][]uint64, error) {
	if s.work == s.limit {
		return nil, errors.New("configuration budget exhausted")
	}
	// Keep the validated invocation order, privately relaxing only return
	// boundaries and their replies. ends always indexes the retained replies.
	probe := make([]Call[Op, Reply], len(s.calls))
	for i, c := range s.calls {
		probe[i] = *c
		if c.Return != nil && *c.Return > cut {
			probe[i].Return, probe[i].Output = nil, nil
		}
		s.calls[i] = &probe[i]
	}
	orders := make(map[uint64][]uint64)
	for j := 0; j < len(s.ends); {
		i := s.ends[j]
		call := probe[i]
		if len(s.ends) == 1 {
			// With no required responses the empty order always suffices.
			orders[call.ID] = []uint64{}
			break
		}
		probe[i].Return, probe[i].Output = nil, nil
		s.ends = slices.Delete(s.ends, j, j+1)
		r := s.run(len(s.ends))
		if r.Outcome == NonLinearizable {
			continue
		}
		probe[i] = call
		s.ends = slices.Insert(s.ends, j, i)
		if r.Outcome != Linearizable {
			return nil, errors.New(r.Reason)
		}
		// Further relaxations preserve this legal order. A single pass
		// suffices, but replay each order against the final constraints.
		orders[call.ID] = r.Order
		j++
	}
	work, err := replayNecessity(s.ctx, s.model, probe, orders, s.limit-s.work)
	s.work += work
	return orders, err
}

// ValidateCore independently checks the original history, the claimed
// conflict and every single relaxation. It does not rerun the extractor or
// trust its work count. The validation budget is fresh and cumulative.
func ValidateCore[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], c Core, limits Limits) error {
	if c.Outcome != NonLinearizable || !c.Minimal || c.Order != nil || c.Prefix != 0 || c.Reason != "" {
		return errors.New("not a completed conflict core")
	}
	if len(c.Required) == 0 || len(c.Required) > len(h) || len(c.Necessity) != len(c.Required) {
		return errors.New("expected one order per required response")
	}
	s, full := checkFull(ctx, m, h, limits)
	if full.Outcome != NonLinearizable {
		return fmt.Errorf("original history: %s %s", full.Outcome, full.Reason)
	}
	// Rebuild the probe from the original observation, not the reducer's
	// sorted frontier. An invalid suffix cannot be hidden by a relaxation.
	probe := slices.Clone(h)
	index := make(map[uint64]int, len(s.ends))
	for i, call := range h {
		if call.Return != nil {
			index[call.ID] = i
			probe[i].Return, probe[i].Output = nil, nil
		}
	}
	for _, id := range c.Required {
		i, ok := index[id]
		if !ok || probe[i].Return != nil {
			return fmt.Errorf("unknown, pending or repeated response ID %d", id)
		}
		if c.Necessity[id] == nil {
			return fmt.Errorf("missing necessity order for %d", id)
		}
		probe[i] = h[i]
	}
	remaining := limits.Configs - full.Work
	if len(c.Required) != len(s.ends) {
		final := Check(ctx, m, probe, Limits{Configs: remaining})
		if final.Outcome != NonLinearizable {
			return fmt.Errorf("relaxed history: %s %s", final.Outcome, final.Reason)
		}
		remaining -= final.Work
	}
	_, err := replayNecessity(ctx, m, probe, c.Necessity, remaining)
	return err
}

func replayNecessity[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], probe []Call[Op, Reply], orders map[uint64][]uint64, budget int) (int, error) {
	work := 0
	for i, call := range probe {
		if call.Return == nil {
			continue
		}
		order := orders[call.ID]
		if len(order) >= budget-work { // reserve the root and each step
			return work, errors.New("configuration budget exhausted during necessity replay")
		}
		work += 1 + len(order)
		probe[i].Return, probe[i].Output = nil, nil
		err := replay(ctx, m, probe, order)
		probe[i] = call
		if err != nil {
			return work, fmt.Errorf("relaxing %d: %w", call.ID, err)
		}
	}
	return work, ctx.Err()
}
