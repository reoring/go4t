package machinesynth

import (
	"context"
	"slices"
)

// A complete traversal visits every event at each reachable source. Thus
// a source mask plus the table ID identifies every tested edge. Even with
// just one event, 8 states require 8^8 > MaxTables, so 2*S bits suffice.
type footprint struct {
	products uint16 // bit prior*S + state; zero iff the goal was not reached
	states   uint8
	valid    bool // goal and monitor passed, before transition requirements
}

// Immutable once a revision is complete. Rejected tables have dependencies
// too: a weaker predicate can revive them on the next edit.
type searchIndex struct {
	model     *oracle
	tables    []footprint
	valid     []uint32
	reachPass int
}

// A change can affect only the tables selecting this destination at the row
// and visiting the corresponding (prior, state) pair.
type edgeChange struct {
	product   uint16
	row, next int
}

type delta struct {
	goals uint8
	edges []edgeChange
}

func changes(old, now *oracle) delta {
	var d delta
	for s, goal := range now.Goal {
		if goal != old.Goal[s] {
			d.goals |= 1 << s
		}
	}
	n, width := len(now.States), len(now.Events)
	for i, safe := range now.Safe {
		product := i / n / width
		state, next := product%n, i%n
		retain := state*n + next
		if (safe && now.Retain[retain]) != (old.Safe[i] && old.Retain[retain]) || now.Receipt[i] != old.Receipt[i] {
			d.edges = append(d.edges, edgeChange{1 << product, i / n % (n * width), next})
		}
	}
	return d
}

func (d delta) touches(f footprint, table []int) bool {
	if f.states&d.goals != 0 {
		return true
	}
	for _, e := range d.edges {
		if f.products&e.product != 0 && table[e.row] == e.next {
			return true
		}
	}
	return false
}

// Observe the existing engines, not a second evaluator. Step records sources
// even for a goal miss. Valid sees the pre-update bit on every admitted edge,
// including stutters and the edges of a rejected history.
func (c *machineCheck) observe(f *footprint, states int) {
	step, valid := c.model.Step, c.monitor.Valid
	c.model.Step = func(s, event int) int {
		f.states |= 1 << s
		return step(s, event)
	}
	c.monitor.Valid = func(prior bool, s, event, next int) bool {
		p := s
		if prior {
			p += states
		}
		f.products |= 1 << p
		return valid(prior, s, event, next)
	}
}

func scanRevision(ctx context.Context, previous *searchIndex, o *oracle) (*searchIndex, Counts, []uint32, Reuse, error) {
	states, width := len(o.States), len(o.Events)
	total, err := tableCount(states, width)
	if err != nil {
		return nil, Counts{}, nil, Reuse{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, Counts{}, nil, Reuse{}, err
	}
	work := Reuse{Mode: "FULL", Reason: "cold"}
	var d delta
	var prior []footprint
	switch {
	case previous == nil:
	case !slices.Equal(o.States, previous.model.States) || !slices.Equal(o.Events, previous.model.Events):
		work.Reason = "domain"
	case o.Initial != previous.model.Initial:
		work.Reason = "initial"
	default:
		work.Mode = "INCREMENTAL"
		prior = previous.tables
		d = changes(previous.model, o)
		if d.goals == 0 && len(d.edges) == 0 {
			work.Reason = "unchanged-observations"
			if !slices.Equal(o.transitions, previous.model.transitions) {
				work.Reason = "transitions"
			}
			work.Reused = total
			// The monitor survivor set is deliberately independent of answers.
			current := *previous
			current.model = o
			return current.filter(ctx, work)
		}
		work.Reason = "observations"
	}
	candidate := implementation{Initial: o.Initial, Next: make([]int, states*width)}
	check, err := newMachineCheck(o, candidate)
	if err != nil {
		return nil, Counts{}, nil, Reuse{}, err
	}
	var trace footprint
	check.observe(&trace, states)
	current := &searchIndex{model: o, tables: make([]footprint, total)}
	for id := range total {
		if id != 0 {
			advanceTable(candidate.Next, states)
		}
		if err := ctx.Err(); err != nil {
			return nil, Counts{}, nil, Reuse{}, err
		}
		if prior != nil && !d.touches(prior[id], candidate.Next) {
			trace = prior[id]
			work.Reused++
		} else {
			trace = footprint{}
			_, history, err := check.check(ctx)
			if err != nil {
				return nil, Counts{}, nil, Reuse{}, err
			}
			trace.valid = history.Success()
			work.Rechecked++
		}
		current.tables[id] = trace
		if trace.products != 0 {
			current.reachPass++
		}
		if trace.valid {
			current.valid = append(current.valid, uint32(id))
		}
	}
	return current.filter(ctx, work)
}

// Return borrowed IDs in the same order as enumerate. Never filter the
// retained slice in place: the next revision can retract any or all answers.
func (s *searchIndex) filter(ctx context.Context, work Reuse) (*searchIndex, Counts, []uint32, Reuse, error) {
	ids := s.valid
	if len(s.model.transitions) != 0 {
		ids = nil
		base := len(s.model.States)
		for _, id := range s.valid {
			n := int(id)
			matched := true
			for _, next := range s.model.transitions {
				if next >= 0 && n%base != next {
					matched = false
					break
				}
				n /= base
			}
			if matched {
				ids = append(ids, id)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, Counts{}, nil, Reuse{}, err
	}
	return s, Counts{Tables: len(s.tables), ReachPass: s.reachPass, Solutions: len(ids)}, ids, work, nil
}
