package temporal

import (
	"context"
	"fmt"
	"math/bits"

	"github.com/reoring/go4t/verify"
)

// A replayed loop is excluded by WF or SF on any continuous, untaken
// candidate, or by SF on an intermittent, untaken candidate.
type exclusion struct {
	continuous, intermittent uint64
	witness                  *Witness
}

func (c exclusion) excludes(f fairness) bool {
	return c.continuous&(f.weak|f.strong) != 0 || c.intermittent&f.strong != 0
}

func learnExclusion(a actions, candidates uint64, w *Witness) (exclusion, error) {
	c := exclusion{witness: w}
	if len(w.Analysis) != len(a.names) {
		return exclusion{}, fmt.Errorf("%w: incomplete loop analysis", errInvalid)
	}
	for i, x := range w.Analysis {
		if x.Action != a.names[i] || x.Taken < 0 {
			return exclusion{}, fmt.Errorf("%w: invalid loop analysis for %s", errInvalid, a.names[i])
		}
		if x.Taken != 0 || candidates&bit(i) == 0 {
			continue
		}
		switch x.Enabled {
		case "continuous":
			c.continuous |= bit(i)
		case "intermittent":
			c.intermittent |= bit(i)
		case "never":
		default:
			return exclusion{}, fmt.Errorf("%w: invalid enabledness for %s", errInvalid, x.Action)
		}
	}
	return c, nil
}

func synthesize(ctx context.Context, a actions, candidates uint64, check oracle) (*Suggestion, error) {
	var s Suggestion
	query := func(f fairness) (*Witness, error) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("%w: %w", errLimit, err)
		}
		s.Queries++
		w, err := check(f)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("%w: %w", errLimit, err)
		}
		return w, nil
	}

	// Raising one rank never unblocks an earlier loop. Prefer a weak
	// assumption, breaking ties in source order. At most 2n raises.
	var f fairness
	var learned []exclusion
	for {
		w, err := query(f)
		if err != nil {
			return nil, err
		}
		if w == nil {
			break
		}
		c, err := learnExclusion(a, candidates, w)
		if err != nil {
			return nil, err
		}
		if c.excludes(f) {
			return nil, fmt.Errorf("%w: oracle returned an unfair loop", errInvalid)
		}
		switch {
		case c.continuous != 0:
			f.weak |= bit(bits.TrailingZeros64(c.continuous))
		case c.intermittent != 0:
			b := bit(bits.TrailingZeros64(c.intermittent))
			f.weak &^= b
			f.strong |= b
		default:
			s.Verdict = verify.Counterexample
			s.Reason = "UNAVOIDABLE_FAIR_LOOP"
			s.Impossible = w
			return &s, nil
		}
		learned = append(learned, c)
	}

	counterexample := func(trial fairness) (*Witness, error) {
		for _, c := range learned {
			if !c.excludes(trial) {
				return c.witness, nil
			}
		}
		return query(trial) // Blocking known loops alone cannot certify sufficiency.
	}
	// Try SF -> WF -> none. A failed weakening remains witnessed when
	// later actions decrease, so one pass certifies pointwise minimality.
	active := f.weak | f.strong
	if active != 0 {
		s.Weakened = make([]Weakening, 0, bits.OnesCount64(active))
	}
	for ; active != 0; active &= active - 1 {
		i := bits.TrailingZeros64(active)
		b := bit(i)
		for (f.weak|f.strong)&b != 0 {
			trial, to := f, "none"
			if trial.strong&b != 0 {
				trial.strong &^= b
				trial.weak |= b
				to = "weak"
			} else {
				trial.weak &^= b
			}
			w, err := counterexample(trial)
			if err != nil {
				return nil, err
			}
			if w != nil {
				s.Weakened = append(s.Weakened, Weakening{Action: a.names[i], To: to, Witness: *w})
				break
			}
			f = trial
		}
	}
	s.Verdict = verify.Exhaustive
	s.Fairness = a.labels(f)
	s.Minimal = true
	return &s, nil
}
