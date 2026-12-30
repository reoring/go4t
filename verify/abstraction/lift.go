package abstraction

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// LiftResult contains a concrete witness only after successful original replay.
type LiftResult struct {
	Verdict verify.Verdict    `json:"verdict"`
	Reason  string            `json:"reason,omitempty"`
	Witness *temporal.Witness `json:"witness,omitempty"`
}

// Lift checks a proposed quotient lasso and restores a concrete violation.
// A bare lasso carries no fairness assumptions. Use CheckProgress to search
// and restore witnesses under a particular fairness assignment.
func Lift[S comparable](ctx context.Context, m Model[S], checked *CheckedModel, witness temporal.Lasso, l Limits) LiftResult {
	r := boundProgress(ctx, m, checked, temporal.Options{Depth: -1}, l, &witness)
	return LiftResult{Verdict: r.Verdict, Reason: r.Reason, Witness: r.Witness}
}

var errLiftSteps = fmt.Errorf("%w: lift step limit", ErrLimit)

type lassoLifter[S comparable] struct {
	model     Model[S]
	graph     Graph
	events    map[string]int
	fibers    []int
	remaining int
}

// Charge the prefix and every whole loop copy across the entire report, not
// a separate allowance per suggestion. No partial evidence escapes on error.
func liftEvidence[S comparable](ctx context.Context, m Model[S], a Artifact, r *temporal.Result, candidates []string, steps int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if steps == 0 {
		steps = math.MaxInt
	}
	p := lassoLifter[S]{model: m, graph: a.Quotient, remaining: steps,
		events: make(map[string]int, len(m.Events)), fibers: make([]int, len(a.Quotient.Rows))}
	for e, name := range m.Events {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.events[name] = e
	}
	for _, class := range a.Certificate.ClassOf {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.fibers[class]++
	}
	original := progressSource(m)
	var actions []string
	restore := func(w *temporal.Witness, f temporal.Fairness) (*temporal.Witness, error) {
		l, err := p.close(ctx, w.Lasso)
		if err != nil {
			return nil, err
		}
		// A synthesis query can drop an applied action that is not a
		// candidate. Keep the original tracked alphabet in every analysis.
		if actions == nil {
			actions = make([]string, len(w.Analysis))
			for i, x := range w.Analysis {
				actions[i] = x.Action
			}
		}
		replay := progressCheck(ctx, original, temporal.Options{Replay: &l, Fairness: f, Candidates: actions})
		if replay.Verdict == verify.Bounded {
			return nil, fmt.Errorf("%w: concrete replay: %s", ErrLimit, replay.Reason)
		}
		got := replay.Witness
		if replay.Verdict != verify.Counterexample || got == nil || got.Kind != w.Kind || len(got.Analysis) != len(w.Analysis) {
			return nil, errors.New("lifted progress witness failed concrete replay")
		}
		for i, want := range w.Analysis {
			want.Taken *= len(l.Loop) / len(w.Loop)
			if got.Analysis[i] != want {
				return nil, fmt.Errorf("concrete replay changed loop credit for %q", want.Action)
			}
		}
		return got, nil
	}
	var err error
	if r.Witness != nil {
		r.Witness, err = restore(r.Witness, r.Fairness)
		if err != nil {
			return err
		}
	}
	s := r.Suggestion
	if s == nil {
		return nil
	}
	if s.Impossible != nil {
		s.Impossible, err = restore(s.Impossible, temporal.Fairness{Strong: candidates})
		return err
	}
	for i := range s.Weakened {
		step := &s.Weakened[i]
		w, err := restore(&step.Witness, liftWeakening(s.Fairness, step))
		if err != nil {
			return err
		}
		step.Witness = *w
	}
	return nil
}

func liftWeakening(f temporal.Fairness, step *temporal.Weakening) temporal.Fairness {
	// Keep the suggestion intact for all other trials and the caller.
	without := func(names []string) []string {
		i := slices.Index(names, step.Action)
		return append(names[:i:i], names[i+1:]...)
	}
	if step.To == "weak" {
		f.Strong = without(f.Strong)
		f.Weak = append(slices.Clip(f.Weak), step.Action)
	} else {
		f.Weak = without(f.Weak)
	}
	return f
}

// The checked quotient replay has already validated the event names, pending
// index, allowedness, terminal-only stutter and closure. A whole loop maps the
// entry fiber to itself. Among m+1 boundaries two must coincide, but the first
// repeated state need not be the initial entry. Preserve the original trigger.
func (p *lassoLifter[S]) close(ctx context.Context, l temporal.Lasso) (temporal.Lasso, error) {
	at, class := p.model.Initial, 0
	walk := func(word []string, prefix bool) error {
		if len(word) > p.remaining {
			return errLiftSteps
		}
		p.remaining -= len(word)
		for _, name := range word {
			if err := ctx.Err(); err != nil {
				return err
			}
			if name == temporal.Terminal {
				continue
			}
			e := p.events[name]
			if p.model.Allowed != nil && !p.model.Allowed(at, e) {
				return fmt.Errorf("concrete model refused %q during lift", name)
			}
			at = p.model.Step(at, e)
			if prefix {
				edge, _ := p.graph.Rows[class].Edge(e)
				class = edge.To
			}
		}
		return ctx.Err()
	}
	if err := walk(l.Prefix, true); err != nil {
		return temporal.Lasso{}, err
	}
	seen := map[S]int{at: 0}
	for j := 1; j <= p.fibers[class]; j++ {
		if err := walk(l.Loop, false); err != nil {
			return temporal.Lasso{}, err
		}
		if i, ok := seen[at]; ok {
			if j == 1 {
				return l, nil
			}
			// All copies were charged before this allocation. Split the
			// expanded word without sharing writable capacity across parts.
			cut := len(l.Prefix) + i*len(l.Loop)
			word := make([]string, len(l.Prefix), len(l.Prefix)+j*len(l.Loop))
			copy(word, l.Prefix)
			for range j {
				if err := ctx.Err(); err != nil {
					return temporal.Lasso{}, err
				}
				word = append(word, l.Loop...)
			}
			l.Prefix, l.Loop = word[:cut:cut], word[cut:]
			return l, nil
		}
		seen[at] = j
	}
	return temporal.Lasso{}, errors.New("concrete loop did not close within the entry fiber")
}
