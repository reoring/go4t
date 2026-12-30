package temporal

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
)

// Shrink reduces opts.Replay by deleting prefix and loop events. The caller
// pins the pure model with subject and names its response property. Minimal
// means no single deletion preserves the same fair model counterexample;
// finite execution of an implementation cannot establish such a loop.
func Shrink[S comparable](ctx context.Context, m Model[S], opts Options, subject, property string, budget int) (shrink.Result[Lasso], error) {
	var out shrink.Result[Lasso]
	if ctx == nil || strings.TrimSpace(subject) == "" || strings.TrimSpace(property) == "" {
		return out, fmt.Errorf("%w: shrink requires context, subject and property", errInvalid)
	}
	if m.Step == nil || m.Trigger == nil || m.Goal == nil || !valueState(reflect.TypeFor[S]()) {
		return out, fmt.Errorf("%w: expected a value state and step, trigger and goal", errInvalid)
	}
	if opts.Replay == nil || opts.Suggest || opts.States < 0 || opts.Edges < 0 || opts.Depth < -1 || opts.Timeout < 0 {
		return out, fmt.Errorf("%w: shrink requires replay without synthesis and valid bounds", errInvalid)
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	a, f, _, err := actionSet(m.Names, opts)
	if err != nil {
		return out, err
	}
	events, err := replayEvents(ctx, m.Names, *opts.Replay)
	if err != nil {
		return out, err
	}
	protocol := fmt.Sprintf("temporal.response %q weak=%q strong=%q candidates=%q states=%d depth=%d edges=%d timeout=%d budget=%d",
		property, opts.Fairness.Weak, opts.Fairness.Strong, opts.Candidates, opts.States, opts.Depth, opts.Edges, opts.Timeout, budget)

	// The internal probe only reads the slices. Own the original once and
	// share unchanged parts across immutable candidates.
	current := *opts.Replay
	current.Prefix, current.Loop = slices.Clone(current.Prefix), slices.Clone(current.Loop)
	var observed Lasso
	probe := func(ctx context.Context, l Lasso) (verify.Assessment, error) {
		result := verify.Assessment{Subject: subject, Protocol: protocol, Outcome: verify.Invalid}
		// Never repair the supplied evidence or the final confirmation.
		// Only shortening the prefix can move the trigger.
		l.PendingFrom = current.PendingFrom
		if len(l.Prefix) < len(current.Prefix) {
			from, err := pendingOffset(ctx, m, events, l)
			if err != nil || from < 0 {
				return result, err
			}
			l.PendingFrom = from
		}
		w, err := replay(ctx, m, a, f, l)
		if err != nil || w == nil {
			return result, err
		}
		observed = w.Lasso
		result.Outcome = verify.Failed
		result.Failure = verify.FailureID{Domain: "temporal", Property: property, Kind: w.Kind}
		return result, nil
	}
	width := max(len(current.Prefix), len(current.Loop)-1)
	out, err = shrink.Minimize(ctx, current, shrink.Strategy[Lasso]{
		Clone: func(l Lasso) Lasso { return l },
		Smaller: func(a, b Lasso) bool {
			return len(a.Prefix)+len(a.Loop) < len(b.Prefix)+len(b.Loop)
		},
		Candidates: func(l Lasso, yield func(Lasso) bool) {
			// Minimize starts a sweep only after accepting a probe. Commit
			// its offset here, not on an interrupted or rejected replay.
			current = observed
			for ; width > 0; width /= 2 {
				for i := 0; i+width <= len(l.Prefix); i += width {
					p := slices.Concat(l.Prefix[:i], l.Prefix[i+width:])
					if !yield(Lasso{Prefix: p, Loop: l.Loop}) {
						return
					}
				}
				if width >= len(l.Loop) {
					continue
				}
				for i := 0; i+width <= len(l.Loop); i += width {
					loop := slices.Concat(l.Loop[:i], l.Loop[i+width:])
					if !yield(Lasso{Prefix: l.Prefix, Loop: loop}) {
						return
					}
				}
			}
		},
	}, probe, budget)
	out.Witness = current
	return out, err
}

// The last reachable trigger suffices: a goal discharging it also discharges
// all earlier triggers. replay rechecks that offset, all goals and the loop.
func pendingOffset[S comparable](ctx context.Context, m Model[S], events map[string]int, l Lasso) (int, error) {
	s, from := m.Initial, -1
	for i := range len(l.Prefix) + 1 {
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		if m.Trigger(s) {
			from = i
		}
		if i == len(l.Prefix) {
			break
		}
		next, allowed, _, err := replayStep(ctx, m, s, events[l.Prefix[i]], nil)
		if err != nil || !allowed {
			return -1, err
		}
		s = next
	}
	// Removing a prefix step may leave a non-terminal entry. That is an
	// inadmissible deletion, not malformed original @terminal evidence.
	if from >= 0 && l.Loop[0] == Terminal {
		for i := range m.Names {
			if err := ctx.Err(); err != nil {
				return -1, err
			}
			if m.Allowed == nil || m.Allowed(s, i) {
				return -1, nil
			}
		}
	}
	return from, nil
}
