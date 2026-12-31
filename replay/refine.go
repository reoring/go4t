package replay

import (
	"context"
	"errors"
	"maps"
	"slices"

	c "github.com/reoring/go4t/verify/conformance"
)

// Refine searches the same matched prefixes and common legal suffixes as
// Distinguish, reusing snapshots at command boundaries. MaxSnapshots and
// MaxConcretePerRow must be positive and include reset. A full row skips
// further prefixes for that row; a full store stops prefix growth, not
// comparisons. Each reset or restored probe, including each of two fresh
// confirmations per candidate, costs one run. Snapshot counters count calls.
//
// At most one shortest separator is reported per pair. Distinct failures
// can also separate histories: LeftDifference then describes the earlier
// prefix in BFS order. No split is inconclusive, never a conformance verdict.
func Refine[T, S any](ctx context.Context, s *c.Suite, plan Plan[T], a SnapshotAdapter[T, S], opts RefineOptions) (RefineResult, error) {
	if opts.MaxSnapshots <= 0 || opts.MaxConcretePerRow <= 0 {
		return RefineResult{HistoryResult: HistoryResult{Outcome: Invalid}}, errors.New("refinement requires positive snapshot and per-row limits")
	}
	return searchHistory[T, S](ctx, s, plan, a, a, opts)
}

// Probe extends a previously matched prefix. With no prefix the only step
// is reset. A fresh confirmation never restores a token, not even reset's.
func (h *historySearch[T, S]) probe(ctx context.Context, p *historyPrefix[S], suffix []*conformStep, confirm bool) (historyReading, error) {
	if err := ctx.Err(); err != nil {
		return historyReading{}, err
	}
	if h.Runs == h.opts.MaxRuns {
		h.Bounded, h.RunBound = true, true
		return historyReading{}, nil
	}
	h.Runs++
	if p != nil {
		if confirm {
			h.Confirmations++
		}
		if err := h.start(ctx, p, confirm); err != nil {
			return historyReading{}, err
		}
	}
	return h.runSteps(ctx, suffix)
}

func (h *historySearch[T, S]) start(ctx context.Context, p *historyPrefix[S], confirm bool) error {
	var r historyReading
	var err error
	if h.snapshots != nil && !confirm {
		h.Restores++
		if err := h.snapshots.Restore(ctx, p.token); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		r.got, r.diff, err = compareBoundary(ctx, h.adapter, h.plan.Project, p.path[len(p.path)-1])
	} else {
		r, err = h.runSteps(ctx, p.path)
	}
	if err != nil {
		return err
	}
	if r.diff.Kind != "" {
		return h.changedPrefix()
	}
	if h.snapshots != nil && !sameReading(p.got, r.got) {
		return ErrSnapshotDrift
	}
	// Never attribute a confirmed split to facts seen only in the cache.
	if confirm && h.opts.Facts != nil && !maps.Equal(p.before, h.opts.Facts()) {
		return ErrSnapshotDrift
	}
	return ctx.Err()
}

func (h *historySearch[T, S]) runSteps(ctx context.Context, steps []*conformStep) (historyReading, error) {
	var r historyReading
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return historyReading{}, err
		}
		// Only the initial boundary can have an empty command: validatePlan
		// rejects blank labels, including implementation-only commands.
		var err error
		r.got, r.diff, err = executeBoundary(ctx, h.adapter, h.plan.Project, step, step.command == "", nil, nil)
		if err != nil {
			return historyReading{}, err
		}
		if r.diff.Kind != "" && i != len(steps)-1 {
			return historyReading{}, h.changedPrefix()
		}
	}
	return r, nil
}

func (h *historySearch[T, S]) changedPrefix() error {
	if h.snapshots != nil {
		return ErrSnapshotDrift
	}
	h.Outcome = Inconclusive
	return errors.New("history replay changed a previously matched prefix")
}

func (h *historySearch[T, S]) confirm(ctx context.Context, left, right historySample, suffix []*conformStep) error {
	if h.opts.MaxRuns-h.Runs < 2 {
		h.Bounded, h.RunBound = true, true
		return nil
	}
	// Check both paths independently, even when the first reading changed.
	// A difference label alone cannot distinguish two stale effect targets.
	drift := false
	for _, side := range [...]historySample{left, right} {
		fresh, err := h.probe(ctx, &h.prefixes[side.id], suffix, true)
		if err != nil && !errors.Is(err, ErrSnapshotDrift) {
			return err
		}
		if err != nil || !fresh.equal(side.historyReading) {
			drift = true
		}
	}
	if drift {
		return ErrSnapshotDrift
	}
	return ctx.Err()
}

func (h *historySearch[T, S]) release(ctx context.Context, err error) error {
	for i := len(h.prefixes) - 1; i >= 0; i-- {
		h.Releases++
		if e := h.snapshots.Release(ctx, h.prefixes[i].token); e != nil {
			err = errors.Join(err, e)
		}
	}
	return err
}

// A match pins all ordered marks and all required fields, so reuse the
// private model's immutable values there. Extra fields and actual cost can
// differ even on a match. Keep every failing readback independent.
func (r historyReading) freeze(want c.Observation) c.Observation {
	o := r.got
	if r.diff.Kind == "" && len(o.State) == len(want.State) {
		o.State = want.State
	} else {
		o.State = maps.Clone(o.State)
	}
	if r.diff.Kind == "" {
		o.Marks = want.Marks
	} else {
		o.Marks = slices.Clone(o.Marks)
	}
	if o.Cost != nil {
		cost := *o.Cost
		o.Cost = &cost
	}
	return o
}

func (r historyReading) equal(other historyReading) bool {
	return r.diff == other.diff && sameReading(r.got, other.got)
}

func sameReading(a, b c.Observation) bool {
	if a.Cost != b.Cost && (a.Cost == nil || b.Cost == nil || *a.Cost != *b.Cost) {
		return false
	}
	return maps.Equal(a.State, b.State) && slices.Equal(a.Marks, b.Marks)
}
