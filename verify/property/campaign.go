package property

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
)

// RunCampaign checks pinned regressions, remeasures imported corpus inputs,
// then makes up to o.Trials additional draws. All three count as measured
// trials, but only the latter two contribute feedback. The fresh draw index
// starts at zero regardless of the number of regressions and imports.
func RunCampaign[T any](ctx context.Context, s Suite[T], o SweepOptions) (CampaignResult, error) {
	out := CampaignResult{Harvest: Harvest{Verdict: verify.Unknown, Completion: "INVALID"}}
	if s.Codec.Draw == nil || s.Check == nil {
		return out, errors.New("campaign requires a generator and check")
	}
	if o.Trials < 0 || o.Trials > math.MaxInt-len(o.Corpus) || o.CorpusLimit < 0 || o.CorpusLimit == 0 && len(o.Corpus) != 0 {
		return out, errors.New("invalid campaign trial or corpus limit")
	}
	if (o.CorpusLimit > 0 || o.ShrinkWork > 0) && (s.Codec.Encode == nil || s.Codec.Equal == nil) {
		return out, errors.New("campaign mutation and shrinking require a reversible codec")
	}
	a := campaignInputs[T]{suite: s, opts: o}
	p := Campaign{
		Subject: o.Subject, Protocol: o.Protocol, Regressions: o.Regressions,
		Trials: len(o.Corpus) + o.Trials, MaxFindings: o.MaxFindings,
		ShrinkWork: o.ShrinkWork, ConfirmWork: o.ConfirmWork, FirstFailure: o.FirstFailure,
		Next: a.next, Replay: a.replay,
	}
	if o.ShrinkWork > 0 {
		if s.Strategy == nil || s.Strategy.Candidates == nil || s.Strategy.Smaller == nil || s.Strategy.Clone == nil {
			return out, errors.New("campaign shrinking requires a strategy")
		}
		p.Candidates = a.candidates
	}
	if o.CorpusLimit > 0 {
		a.corpus = guidance.NewCorpus(o.Subject, o.Protocol, o.CorpusLimit)
		p.Observe = func(_ int, e guidance.Example) error {
			_, err := a.corpus.Offer(e)
			return err
		}
	}
	var err error
	out.Harvest, err = sweep(ctx, p)
	out.Mutated = a.mutated
	if a.corpus != nil {
		out.Corpus = a.corpus.Entries()
	}
	if err != nil {
		err = fmt.Errorf("seed %d, %d requested draws after %d regressions and %d imports: %w", o.Seed, o.Trials, len(o.Regressions), len(o.Corpus), err)
	}
	return out, err
}

type campaignInputs[T any] struct {
	suite   Suite[T]
	opts    SweepOptions
	corpus  *guidance.Corpus
	mutated int

	// Only a generated draw or shrink candidate has an expected typed value.
	// Compare it on the immediately following strict decode, never in place
	// of that decode or as the input of a subsequent confirmation.
	expected T
	pending  bool
	mutation bool
}

func (a *campaignInputs[T]) witness(x T, choices []decision.Choice) decision.Witness {
	a.expected, a.pending = x, a.suite.Codec.Equal != nil
	return decision.Witness{Subject: a.opts.Subject, Protocol: a.opts.Protocol, Choices: choices}
}

func (a *campaignInputs[T]) pack(x T) (decision.Witness, error) {
	choices, err := a.suite.Codec.Pack(x)
	if err != nil {
		return decision.Witness{}, err
	}
	return a.witness(x, choices), nil
}

func (a *campaignInputs[T]) next(i int) (decision.Witness, error) {
	if i < len(a.opts.Corpus) {
		// Scores from a previous run cannot confer either coverage or priority.
		return a.opts.Corpus[i].Witness, nil
	}
	i -= len(a.opts.Corpus)
	seed := uint64(a.opts.Seed) + uint64(i)
	if a.corpus != nil && i%4 != 0 {
		if w, ok := a.corpus.Next(); ok {
			parent, err := a.decode(w)
			if err != nil {
				return decision.Witness{}, err
			}
			var x T
			if a.suite.Mutate != nil {
				x, ok = a.suite.Mutate(parent, seed)
			} else {
				x, ok = MutateInput(a.suite.Codec, parent, seed)
			}
			if ok {
				a.mutation = true
				return a.pack(x)
			}
		}
	}
	// Match Run's boundary schedule even when earlier draws were mutations.
	t := decision.Generate(seed, nil)
	x, err := a.suite.Codec.draw(t, a.opts.Seed, int64(i))
	if err != nil {
		return decision.Witness{}, err
	}
	return a.witness(x, t.Entries()), nil
}

func (a *campaignInputs[T]) decode(w decision.Witness) (T, error) {
	// The sweep checks attribution before replay; retained inputs come from
	// this sweep alone. Always consume the whole tape before calling Check.
	return a.suite.Codec.draw(decision.Strict(w.Choices), 0, 0)
}

func (a *campaignInputs[T]) replay(ctx context.Context, w decision.Witness) (Observation, error) {
	// A canceled or unencodable proposal is not a measured mutation.
	if a.mutation {
		a.mutated++
		a.mutation = false
	}
	x, err := a.decode(w)
	if err != nil {
		return Observation{}, err
	}
	if a.pending {
		a.pending = false
		if !a.suite.Codec.Equal(x, a.expected) {
			return Observation{}, fmt.Errorf("%w: campaign input changed on reconstruction", decision.ErrDrift)
		}
	}
	if err := ctx.Err(); err != nil {
		return Observation{}, err
	}
	return a.suite.Check(ctx, x)
}

func (a *campaignInputs[T]) candidates(w decision.Witness, yield func(decision.Witness) bool) error {
	current, err := a.decode(w)
	if err != nil {
		return err
	}
	s := a.suite.Strategy
	s.Candidates(current, func(next T) bool {
		if !s.Smaller(next, current) {
			return true
		}
		var candidate decision.Witness
		candidate, err = a.pack(s.Clone(next))
		return err == nil && yield(candidate)
	})
	return err
}
