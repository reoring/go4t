// Package shrink minimizes a reproducible violation, never a proof failure.
package shrink

import (
	"context"
	"errors"
	"slices"

	"github.com/reoring/go4t/verify"
)

// Probe must preflight the entire witness, reset before execution and return
// a fresh observation. Invalid denotes an inadmissible candidate only.
type Probe[W any] func(context.Context, W) (verify.Assessment, error)

// Strategy enumerates a finite neighborhood, stopping as soon as yield
// returns false. Candidates and the current value must not be mutated.
// Smaller is a well-founded strict order. Clone isolates each probe.
type Strategy[W any] struct {
	Candidates func(current W, yield func(W) bool)
	Smaller    func(a, b W) bool
	Clone      func(W) W
}

// Result retains the last accepted witness even on error. Minimal certifies
// exhaustion only of the chosen neighborhood, not global shortest length.
type Result[W any] struct {
	Witness    W                 `json:"witness"`
	Calls      int               `json:"calls"`
	Minimal    bool              `json:"minimal"`
	Assessment verify.Assessment `json:"assessment"`
}

var ErrBudget = errors.New("shrink probe budget exhausted")

// Minimize charges the original, every candidate and the final confirmation
// against one budget. A changed subject or missing evidence stops reduction.
func Minimize[W any](ctx context.Context, original W, s Strategy[W], probe Probe[W], budget int) (Result[W], error) {
	var out Result[W]
	if ctx == nil || probe == nil || s.Clone == nil || s.Smaller == nil || s.Candidates == nil {
		return out, errors.New("shrink requires a context, strategy and probe")
	}
	out.Witness = s.Clone(original)
	run := func(w W) (verify.Assessment, error) {
		if err := ctx.Err(); err != nil {
			return verify.Assessment{}, err
		}
		if out.Calls >= budget {
			return verify.Assessment{}, ErrBudget
		}
		out.Calls++
		a, err := probe(ctx, s.Clone(w))
		if stopped := ctx.Err(); stopped != nil {
			return verify.Assessment{}, stopped
		}
		return a, err
	}
	base, err := run(out.Witness)
	if err != nil {
		return out, err
	}
	if !base.SameFailure(base) {
		return out, errors.New("shrink requires an attributed initial failure")
	}
	out.Assessment = base
	for {
		changed := false
		s.Candidates(out.Witness, func(next W) bool {
			if !s.Smaller(next, out.Witness) {
				return true
			}
			var a verify.Assessment
			a, err = run(next)
			if err != nil {
				return false
			}
			switch {
			case a.Subject != base.Subject || a.Protocol != base.Protocol:
				err = errors.New("shrink changed subject or protocol")
			case base.SameFailure(a):
				out.Witness = s.Clone(next)
				changed = true
			case a.Outcome == verify.Invalid || a.Outcome == verify.Passed || a.Outcome == verify.Failed && a.Failure.Valid():
				return true
			default:
				err = errors.New("inconclusive shrink probe")
			}
			return false
		})
		if err != nil {
			return out, err
		}
		if !changed {
			break
		}
	}
	final, err := run(out.Witness)
	if err != nil {
		return out, err
	}
	if !base.SameFailure(final) {
		return out, errors.New("shrink failure not reproduced on final replay")
	}
	out.Minimal = true
	return out, nil
}

// Sequence removes contiguous blocks of immutable elements. Keep the block
// width across successful deletions, as replay.Shrink does: resuming from
// full length repeatedly probes already rejected coarse candidates.
func Sequence[T any](ctx context.Context, path []T, probe Probe[[]T], budget int) (Result[[]T], error) {
	width := len(path)
	// The probe owns a clone, so all candidate deletions can share scratch.
	var scratch []T
	return Minimize(ctx, path, Strategy[[]T]{
		Clone:   slices.Clone[[]T],
		Smaller: func(a, b []T) bool { return len(a) < len(b) },
		Candidates: func(p []T, yield func([]T) bool) {
			for ; width > 0; width /= 2 {
				for i := 0; i+width <= len(p); i += width {
					scratch = slices.Grow(scratch[:0], len(p)-width)
					scratch = append(scratch, p[:i]...)
					scratch = append(scratch, p[i+width:]...)
					if !yield(scratch) {
						return
					}
				}
			}
		},
	}, probe, budget)
}
