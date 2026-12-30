package property

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/shrink"
)

// Run checks regressions in order, then up to Trials fresh inputs. A standalone
// replay checks exactly one tape and counts as neither fresh nor a regression.
// No accepted inputs means UNKNOWN, not a vacuous success.
func Run[T any](ctx context.Context, p Property[T], opts Options) (Result, error) {
	out := Result{Verdict: verify.Unknown}
	if ctx == nil || p.Codec.Draw == nil || p.Check == nil || strings.TrimSpace(p.Subject) == "" || strings.TrimSpace(p.Protocol) == "" {
		return out, errors.New("property requires a context, subject, protocol, generator and check")
	}
	if opts.Trials < 0 || opts.ShrinkBudget < 0 {
		return out, errors.New("negative property trial or shrink budget")
	}
	if opts.Replay != nil && (opts.Trials != 0 || len(opts.Regressions) != 0 || opts.ShrinkBudget != 0) {
		return out, errors.New("property replay cannot generate, run regressions or shrink")
	}
	if opts.ShrinkBudget > 0 && (p.Codec.Encode == nil || p.Codec.Equal == nil || p.Strategy == nil || p.Strategy.Candidates == nil || p.Strategy.Clone == nil || p.Strategy.Smaller == nil) {
		return out, errors.New("property shrinking requires a reversible codec and strategy")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}

	trial := func(t *decision.Tape, seed, index int64) (stop bool, err error) {
		input, err := p.Codec.draw(t, seed, index)
		if err != nil {
			return true, err
		}
		a, err := p.observe(ctx, input)
		if err != nil {
			return true, err
		}
		switch a.Outcome {
		case verify.Invalid:
			out.Rejected++
		case verify.Passed:
			out.Accepted++
		case verify.Failed:
			out.Accepted++
			choices := t.Entries()
			if opts.ShrinkBudget > 0 {
				choices, out.Probes, err = p.reduce(ctx, input, choices, a, opts.ShrinkBudget)
				if err != nil {
					if errors.Is(err, shrink.ErrBudget) {
						out.Verdict, out.Reason = verify.Bounded, shrink.ErrBudget.Error()
					}
					return true, err
				}
				out.Minimal = true
			}
			out.Verdict, out.Failure, out.Choices = verify.Counterexample, &a.Failure, choices
			return true, nil
		case verify.Inconclusive:
			out.Reason = "inconclusive property check"
			return true, nil
		}
		return false, nil
	}
	if opts.Replay != nil {
		if stop, err := trial(decision.Strict(*opts.Replay), 0, 0); stop {
			return out, err
		}
	}
	for _, regression := range opts.Regressions {
		out.Regressions++
		if stop, err := trial(decision.Strict(regression), 0, 0); stop {
			return out, err
		}
	}
	for i := range opts.Trials {
		out.Fresh++
		if stop, err := trial(decision.Generate(uint64(opts.Seed)+uint64(i), nil), opts.Seed, int64(i)); stop {
			return out, err
		}
	}
	if out.Accepted == 0 {
		out.Reason = "no accepted property inputs"
	} else {
		out.Verdict = verify.Tested
	}
	return out, nil
}

func (c Codec[T]) draw(t *decision.Tape, seed, index int64) (T, error) {
	x, err := c.Draw(t, seed, index)
	if end := t.Finish(); err == nil {
		err = end
	}
	return x, err
}

// Pack records a concrete input for regression or replay. A zero-draw input
// still has an explicit (empty) tape.
func (c Codec[T]) Pack(x T) ([]decision.Choice, error) {
	if c.Encode == nil {
		return nil, errors.New("property codec has no encoder")
	}
	t := decision.Generate(0, nil)
	err := c.Encode(t, x)
	if end := t.Finish(); err == nil {
		err = end
	}
	if err != nil {
		return nil, err
	}
	return t.Entries(), nil
}

func (p Property[T]) observe(ctx context.Context, x T) (verify.Assessment, error) {
	if err := ctx.Err(); err != nil {
		return verify.Assessment{}, err
	}
	a, err := p.Check(ctx, x)
	if err != nil {
		return a, err
	}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if a.Subject != p.Subject || a.Protocol != p.Protocol {
		return a, fmt.Errorf("%w: property subject or protocol changed", decision.ErrDrift)
	}
	switch a.Outcome {
	case verify.Passed, verify.Invalid, verify.Inconclusive:
	case verify.Failed:
		if !a.Failure.Valid() {
			return a, errors.New("property failure lacks a valid identity")
		}
	default:
		return a, errors.New("invalid property outcome")
	}
	return a, nil
}

// Minimize charges the origin, all probes and the final confirmation. Probe
// the decoded value, not the encoder's input, so even the last confirmation
// exercises the exact tape that will be published, within that same budget.
func (p Property[T]) reduce(ctx context.Context, input T, choices []decision.Choice, origin verify.Assessment, budget int) ([]decision.Choice, int, error) {
	first := true
	r, err := shrink.Minimize(ctx, input, *p.Strategy, func(ctx context.Context, candidate T) (verify.Assessment, error) {
		var err error
		if !first {
			choices, err = p.Codec.Pack(candidate)
			if err != nil {
				return verify.Assessment{}, err
			}
		}
		x, err := p.Codec.draw(decision.Strict(choices), 0, 0)
		if err != nil {
			return verify.Assessment{}, err
		}
		if !p.Codec.Equal(x, candidate) {
			return verify.Assessment{}, fmt.Errorf("%w: property input changed on reconstruction", decision.ErrDrift)
		}
		a, err := p.observe(ctx, x)
		if first && err == nil && !origin.SameFailure(a) {
			return a, fmt.Errorf("%w: original property failure changed", decision.ErrDrift)
		}
		first = false
		return a, err
	}, budget)
	if err != nil {
		return nil, r.Calls, err
	}
	return choices, r.Calls, nil
}

// Differential compares two pure functions on immutable inputs. A nil valid
// accepts the whole domain. Supply bitwise equality for floating-point results.
func Differential[T, R any](subject, protocol string, valid func(T) bool, reference, candidate func(T) R, equal func(R, R) bool) func(context.Context, T) (verify.Assessment, error) {
	return func(_ context.Context, input T) (verify.Assessment, error) {
		a := verify.Assessment{Subject: subject, Protocol: protocol, Outcome: verify.Invalid}
		if reference == nil || candidate == nil || equal == nil {
			return a, errors.New("property differential requires two functions and equality")
		}
		if valid != nil && !valid(input) {
			return a, nil
		}
		a.Outcome = verify.Passed
		if !equal(reference(input), candidate(input)) {
			a.Outcome = verify.Failed
			a.Failure = verify.FailureID{Domain: "property", Property: "differential", Kind: "RESULT_MISMATCH"}
		}
		return a, nil
	}
}
