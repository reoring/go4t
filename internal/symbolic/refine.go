package symbolic

import (
	"context"
	"errors"
	"math/bits"
	"slices"

	v "github.com/reoring/go4t/verify/symbolic"
)

// Earlier predicate coordinates stay at the same low bits. A checked
// exclusion for a coarse transition also rules out every finer lift.
type restriction struct {
	mask, from, to uint64
	event          int
}

// Subtract one subcube: split only where a known excluded bit is free.
func (r restriction) without(dst []v.Cube, c v.Cube) []v.Cube {
	if (c.Value^r.to)&c.Known&r.mask != 0 {
		return append(dst, c)
	}
	for free := r.mask &^ c.Known; free != 0; free &= free - 1 {
		bit := uint64(1) << bits.TrailingZeros64(free)
		c.Known |= bit
		c.Value |= r.to & bit
		dst = append(dst, v.Cube{Known: c.Known, Value: c.Value ^ bit})
	}
	return dst
}

func (p *process) post(active []Predicate, relational bool) v.Post {
	native := nativePost(p.model, active, relational, p.work)
	if p.req.Backend == "hybrid" {
		native = hybridPost(p.model, active, native, p.work)
	}
	if len(p.cuts) == 0 {
		return native
	}
	return func(ctx context.Context, from uint64, event int) ([]v.Cube, error) {
		row, err := native(ctx, from, event)
		if err != nil {
			return nil, err
		}
		for _, r := range p.cuts {
			if r.event != event || r.from != from&r.mask {
				continue
			}
			var kept []v.Cube
			for _, c := range row {
				kept = r.without(kept, c)
				if len(kept) > p.work.Limits.Edges {
					return nil, cut("ABSTRACT_EDGE_LIMIT")
				}
			}
			row = kept
		}
		return row, nil
	}
}

func (p *process) refine(ctx context.Context, path v.Trace, actual Replay) error {
	at := actual.Refused
	for i, s := range actual.States {
		if project(p.active, s) != path.Blocks[i] {
			at = i - 1
			break
		}
	}
	if at < 0 || at >= len(path.Events) {
		return errors.New("INCONSISTENT_EVIDENCE: nonviolating Bad path")
	}
	oldWidth := len(p.active)
	d := &p.report.Discovery
	accept := func(kind string, active []Predicate) {
		p.active = active
		d.Predicates = p.describe(active)
		d.Refinements = append(d.Refinements, Refinement{Kind: kind, Path: path, Width: oldWidth, Added: d.Predicates[oldWidth:], At: at})
	}
	progress := func(active []Predicate) (bool, error) {
		start := project(active, p.model.Initial)
		still, err := v.Survives(ctx, path, oldWidth, len(active), start, p.post(active, true), p.work)
		return !still, err
	}
	// Restore correlations before growing the state vector. Keep this more
	// precise transfer for all later candidate trials, even if insufficient.
	if !p.relational {
		p.relational = true
		if ok, err := progress(p.active); err != nil {
			return err
		} else if ok {
			accept("relation", p.active)
			return nil
		}
	}
	from, e, to := path.Blocks[at], path.Events[at], path.Blocks[at+1]
	// Probe removals only after replay; the absence of a concrete witness
	// from this prefix is never itself a reason to delete an abstract edge.
	targets := []uint64{to}
	if to&1 != 0 && at == len(path.Events)-1 {
		// BFS stops at its first Bad successor. Propose a small group
		// of other Bad words sharing the same high coordinates, not
		// just the one encountered edge. Only a universal proof can
		// remove them; retry a singleton if the group is too broad.
		for i := 1; i < min(1<<min(oldWidth-1, 3), p.work.Limits.Edges); i++ {
			targets = append(targets, to^uint64(i<<1))
		}
	}
	for {
		ok, err := exclude(ctx, p.model, p.active, from, e, targets, p.work)
		if err != nil {
			return err
		}
		if ok {
			mask := uint64(1)<<oldWidth - 1
			for _, dst := range targets {
				p.cuts = append(p.cuts, restriction{mask, from, dst, e})
			}
			accept("exclusion", p.active)
			return nil
		}
		if len(targets) == 1 {
			break
		}
		targets = targets[:1]
	}
	left := p.work.Limits.Predicates - oldWidth
	if left == 0 {
		return cut("PREDICATE_LIMIT")
	}
	pool, err := candidates(ctx, p.model, p.active, path, p.work)
	if err != nil {
		return err
	}
	if len(pool) == 0 {
		return errors.New("NO_SEPARATING_PREDICATE")
	}
	// Prefer one split. Try pairs before progressively adding the remainder;
	// a single atom need not suffice to rule out every nondeterministic lift.
	trial := func(add ...Predicate) (bool, error) {
		next := append(slices.Clip(p.active), add...)
		ok, err := progress(next)
		if err != nil {
			return false, err
		}
		if ok {
			accept("predicate", next)
		}
		return ok, nil
	}
	for _, x := range pool {
		if ok, err := trial(x); ok || err != nil {
			return err
		}
	}
	if left >= 2 {
		for j := 1; j < min(len(pool), 16); j++ {
			for _, x := range pool[:j] {
				if ok, err := trial(x, pool[j]); ok || err != nil {
					return err
				}
			}
		}
	}
	for n := 3; n <= min(left, len(pool)); n++ {
		if ok, err := trial(pool[:n]...); ok || err != nil {
			return err
		}
	}
	if len(pool) > left {
		return cut("PREDICATE_LIMIT")
	}
	return errors.New("NO_PROGRESS")
}
