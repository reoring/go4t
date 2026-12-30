package discovery

import (
	"context"
	"errors"
	"slices"

	"github.com/reoring/go4t/internal/symbolic"
	v "github.com/reoring/go4t/verify/discovery"
)

// A search hit only requests a replay. Apply the same predicates to every
// concrete prefix, recording only the first witness of each kind.
type replayHit struct{ active, entry, stay, bad bool }

func replayObserve(l v.Law, seen reach, from, to []int64, event int) (h replayHit) {
	if !l.Active(to) {
		return h
	}
	want := l.Level
	if event >= 0 && l.Kind == v.Balance {
		want = l.Measure(from) + l.Flow[event]
	}
	h.bad = l.Measure(to) != want
	if l.Kind == v.Guarded {
		h.active = seen.Active == nil
		if event >= 0 {
			if l.Active(from) {
				h.stay = seen.Stay == nil
			} else {
				h.entry = seen.Entry == nil
			}
		}
	}
	return h
}

func replayCollect(ctx context.Context, l v.Law, seen *reach, events []string, word []int, actual symbolic.Replay) (*witness, error) {
	if actual.Refused >= 0 || len(actual.States) != len(word)+1 {
		return nil, errors.New("INCONSISTENT_EVIDENCE: discovery replay did not complete the allowed word")
	}
	for i, to := range actual.States {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var from []int64
		event := -1
		if i > 0 {
			from, event = actual.States[i-1], word[i-1]
		}
		h := replayObserve(l, *seen, from, to, event)
		if h == (replayHit{}) {
			continue
		}
		// At initial() there is no predecessor: compare the claimed level to
		// the actual observation and preserve [] rather than null in JSON.
		p := &witness{Events: make([]string, i), Before: l.Level, After: l.Measure(to)}
		if i > 0 {
			p.Before = l.Measure(from)
		}
		for j, e := range word[:i] {
			p.Events[j] = events[e]
		}
		if h.active {
			seen.Active = p
		}
		if h.entry {
			seen.Entry = p
		}
		if h.stay {
			seen.Stay = p
		}
		if h.bad {
			return p, nil
		}
	}
	return nil, nil
}

// inspect searches for diagnostics, never proof. The caller shares the
// compiled driver across claims and owns its lifetime.
func inspect(ctx context.Context, a *analysis, l v.Law, w *v.Work, open func() (symbolic.Replayer, error)) (reach, *witness, error) {
	var seen reach
	var driver symbolic.Replayer
	charge := func(n int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > w.Limits.Steps-w.Steps {
			return v.ErrLimit
		}
		w.Steps += n
		return nil
	}
	confirm := func(word []int) (*witness, error) {
		if err := charge(len(word)); err != nil {
			return nil, err
		}
		if driver == nil {
			r, err := open()
			if err != nil {
				return nil, err
			}
			driver = r
		}
		actual, err := driver.Run(ctx, word)
		if err != nil {
			return nil, err
		}
		return replayCollect(ctx, l, &seen, a.Events, word, actual)
	}
	if err := ctx.Err(); err != nil {
		return seen, nil, err
	}
	if replayObserve(l, seen, nil, a.Initial, -1) != (replayHit{}) {
		if bad, err := confirm(nil); err != nil || bad != nil {
			return seen, bad, err
		}
	}

	// Reconstruct words rather than trusting sampled endpoint values. Keep
	// the pre-state intact for simultaneous updates and guard transitions.
	buf := make([]int64, 2*len(a.Initial))
	next, spare := buf[:len(a.Initial)], buf[len(a.Initial):]
	advance := func(from []int64, e int) (bool, error) {
		if err := charge(1); err != nil {
			return false, err
		}
		if a.Permit[e].Value(from) == 0 {
			return false, nil
		}
		for j, x := range a.Next[e] {
			next[j] = x.Value(from)
		}
		return true, nil
	}
words:
	for _, s := range a.Samples {
		state := a.Initial
		for i, e := range s.Word {
			ok, err := advance(state, e)
			if err != nil {
				return seen, nil, err
			}
			if !ok {
				continue words
			}
			if replayObserve(l, seen, state, next, e) != (replayHit{}) {
				if bad, err := confirm(s.Word[:i+1]); err != nil || bad != nil {
					return seen, bad, err
				}
			}
			state, next, spare = next, spare, next
		}
		// Samples include initial() but deduplicate states, not edges. Check
		// even self-loops and extensions beyond the sampling frontier.
		for e := range a.Events {
			ok, err := advance(state, e)
			if err != nil {
				return seen, nil, err
			}
			if ok && replayObserve(l, seen, state, next, e) != (replayHit{}) {
				if bad, err := confirm(append(slices.Clip(s.Word), e)); err != nil || bad != nil {
					return seen, bad, err
				}
			}
		}
	}
	return seen, nil, ctx.Err()
}
