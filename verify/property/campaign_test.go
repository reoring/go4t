package property_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
	"github.com/reoring/go4t/verify/property"
)

func TestCampaignCorpus(t *testing.T) {
	codec := property.Enum("tier", 0, strings.Split("abcdefghijklmnopxyz", "")...)
	input := func(x string) decision.Witness {
		return decision.Witness{Subject: "checkout", Protocol: "tier", Choices: pack(t, codec, x)}
	}
	opts := property.SweepOptions{
		Subject: "checkout", Protocol: "tier", MaxFindings: 3, Seed: -2, Trials: 9, CorpusLimit: 1,
		Regressions: []decision.Witness{input("y")},
		Corpus: []guidance.Example{
			{Witness: input("z")},
			{Witness: input("j"), Feedback: guidance.Feedback{Max: map[string]int64{"tier": math.MaxInt64}}},
			{Witness: input("k")},
		},
	}
	var checked, parents []string
	var seeds []uint64
	s := property.Suite[string]{Codec: codec}
	s.Check = func(_ context.Context, x string) (property.Observation, error) {
		checked = append(checked, x)
		return property.Observation{Rejected: x == "z", Feedback: guidance.Feedback{Max: map[string]int64{"tier": int64(x[0])}}}, nil
	}
	s.Mutate = func(parent string, seed uint64) (string, bool) {
		parents, seeds = append(parents, parent), append(seeds, seed)
		return string(rune(parent[0]) + 1), seed != 1 // one fallback to the ordinary draw at index 3
	}
	r, err := property.RunCampaign(context.Background(), s, opts)
	if err != nil || r.Verdict != verify.Tested || r.Completion != "COMPLETE" || r.Trials != 13 || r.Accepted != 12 || r.Rejected != 1 || r.Mutated != 5 {
		t.Fatalf("seed=%d measured=%v result=%+v err=%v", opts.Seed, checked, r, err)
	}
	// Neither the regression nor the rejected import nor the forged high
	// score can suppress k. Draws 0, 4 and 8 must still visit a, e and i.
	if strings.Join(checked, "") != "yzjkalmdenopi" || strings.Join(parents, "") != "klmmno" || !slices.Equal(seeds, []uint64{math.MaxUint64, 0, 1, 3, 4, 5}) {
		t.Fatalf("seed=%d trials=%v parents=%v mutation seeds=%v", opts.Seed, checked, parents, seeds)
	}
	if len(r.Corpus) != 1 || decode(t, codec, r.Corpus[0].Witness.Choices) != "p" || r.Corpus[0].Feedback.Max["tier"] != 'p' {
		t.Fatalf("retention: %+v", r.Corpus)
	}
}

func TestCampaignMutationChecks(t *testing.T) {
	for _, limit := range []int{0, 1} {
		s := property.Suite[bool]{Codec: property.Bool("paid", 0)}
		if limit == 0 {
			s.Mutate = func(bool, uint64) (bool, bool) { t.Fatal("mutated without a corpus"); return false, false }
		}
		s.Check = func(_ context.Context, paid bool) (property.Observation, error) {
			o := property.Observation{Feedback: guidance.Feedback{Sites: []string{"checkout"}}}
			if !paid {
				o.Failures = []verify.FailureID{invoiceID("unpaid")}
			}
			return o, nil
		}
		o := property.SweepOptions{Subject: "checkout", Protocol: "paid", Seed: seed, Trials: 2, CorpusLimit: limit, MaxFindings: 2, ConfirmWork: 1}
		r, err := property.RunCampaign(context.Background(), s, o)
		if err != nil || r.Completion != "COMPLETE" || r.Verdict != verify.Counterexample || r.Mutated != limit || r.Confirmations != 1 || len(r.Findings) != 1 || r.Findings[0].FirstSeen != 2 || decode(t, s.Codec, r.Findings[0].Original.Choices) {
			t.Fatalf("limit=%d seed=%d: %+v err=%v", limit, o.Seed, r, err)
		}
	}
}

func TestCampaignCanceledMutation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := property.Suite[bool]{
		Codec: property.Bool("paid", 0),
		Check: func(context.Context, bool) (property.Observation, error) {
			return property.Observation{Failures: []verify.FailureID{invoiceID("price")}, Feedback: guidance.Feedback{Sites: []string{"checkout"}}}, nil
		},
		Mutate: func(parent bool, _ uint64) (bool, bool) {
			cancel()
			return !parent, true
		},
	}
	o := property.SweepOptions{Subject: "checkout", Protocol: "paid", Trials: 2, CorpusLimit: 1, MaxFindings: 2, ConfirmWork: 1}
	r, err := property.RunCampaign(ctx, s, o)
	if !errors.Is(err, context.Canceled) || r.Completion != "CANCELED" || r.Verdict != verify.Counterexample || r.Trials != 1 || r.Mutated != 0 || len(r.Findings) != 1 || r.Findings[0].Count != 1 {
		t.Fatalf("canceled proposal: %+v err=%v", r, err)
	}
}

func TestCampaignTypedReduction(t *testing.T) {
	s := property.Suite[int64]{Codec: property.Int("units", 0), Strategy: property.IntStrategy()}
	s.Check = func(_ context.Context, n int64) (property.Observation, error) {
		o := property.Observation{Rejected: n == 0, Feedback: guidance.Feedback{Min: map[string]int64{"units": n}}}
		switch {
		case n >= 3:
			o.Failures = []verify.FailureID{invoiceID("price")}
		case n == 1:
			o.Failures = []verify.FailureID{invoiceID("refund")}
		}
		return o, nil
	}
	candidates := s.Strategy.Candidates
	s.Strategy.Candidates = func(x int64, yield func(int64) bool) {
		if yield(x + 1) { // not smaller, so never probed
			candidates(x, yield)
		}
	}
	w := decision.Witness{Subject: "checkout", Protocol: "unit", Choices: pack(t, s.Codec, 6)}
	o := property.SweepOptions{Subject: w.Subject, Protocol: w.Protocol, MaxFindings: 3, ShrinkWork: 6, ConfirmWork: 3, CorpusLimit: 2, Corpus: []guidance.Example{{Witness: w}}}
	r, err := property.RunCampaign(context.Background(), s, o)
	if err != nil || r.Completion != "COMPLETE" || r.Verdict != verify.Counterexample || r.Trials != 1 || r.Probes != 6 || r.Confirmations != 3 || len(r.Findings) != 1 || len(r.Secondary) != 1 {
		t.Fatalf("import and reduce: %+v err=%v", r, err)
	}
	if f := r.Findings[0]; f.ID != invoiceID("price") || decode(t, s.Codec, f.Original.Choices) != 6 || f.Reduced == nil || decode(t, s.Codec, f.Reduced.Choices) != 3 || r.Secondary[0].ID != invoiceID("refund") {
		t.Fatalf("wrong failure reduced: %+v", r)
	}
	if len(r.Corpus) != 1 || r.Corpus[0].Feedback.Min["units"] != 6 {
		t.Fatalf("leaked shrink probes into guidance: %+v", r.Corpus)
	}
	encode := s.Codec.Encode
	s.Codec.Encode = func(tape *decision.Tape, x int64) error { return encode(tape, x+1) }
	r, err = property.RunCampaign(context.Background(), s, o)
	if !errors.Is(err, decision.ErrDrift) || r.Completion != "REPLAY_DRIFT" || r.Verdict != verify.Counterexample || len(r.Findings) != 1 || r.Findings[0].Reduced != nil || len(r.Secondary) != 0 {
		t.Fatalf("lossy candidate: %+v err=%v", r, err)
	}
}

func TestCampaignAdmissibility(t *testing.T) {
	for _, mode := range []string{"empty", "zero choices", "all rejected", "stale subject", "stale protocol", "nil choices", "suffix", "invalid ID", "rejected failure", "invalid feedback"} {
		t.Run(mode, func(t *testing.T) {
			s := property.Suite[int]{Codec: property.Constant(7)}
			w := decision.Witness{Subject: "checkout", Protocol: "fixed", Choices: pack(t, s.Codec, 7)}
			o := property.SweepOptions{Subject: w.Subject, Protocol: w.Protocol, MaxFindings: 2, CorpusLimit: 1}
			calls := 0
			s.Check = func(context.Context, int) (property.Observation, error) {
				calls++
				switch mode {
				case "all rejected":
					return property.Observation{Rejected: true}, nil
				case "invalid ID":
					return property.Observation{Failures: []verify.FailureID{{Kind: "missing domain"}}}, nil
				case "rejected failure":
					return property.Observation{Rejected: true, Failures: []verify.FailureID{invoiceID("price")}}, nil
				case "invalid feedback":
					return property.Observation{Feedback: guidance.Feedback{Sites: []string{""}}}, nil
				}
				return property.Observation{}, nil
			}
			switch mode {
			case "stale subject":
				w.Subject = "old"
			case "stale protocol":
				w.Protocol = "old"
			case "nil choices":
				w.Choices = nil
			case "suffix":
				w.Choices = invoiceInput(1).Choices
			}
			switch mode {
			case "empty":
			case "stale subject", "invalid feedback":
				o.Corpus = []guidance.Example{{Witness: w}}
			default:
				o.Regressions = []decision.Witness{w}
			}
			r, err := property.RunCampaign(context.Background(), s, o)
			var ok bool
			switch mode {
			case "empty", "all rejected":
				ok = err == nil && r.Completion == "NO_ACCEPTED" && r.Rejected == calls && r.Verdict == verify.Unknown
			case "zero choices":
				ok = err == nil && r.Completion == "COMPLETE" && r.Verdict == verify.Tested && r.Accepted == 1
			case "stale subject", "stale protocol", "nil choices", "suffix":
				ok = errors.Is(err, decision.ErrDrift) && r.Completion == "REPLAY_DRIFT" && calls == 0
			case "invalid feedback":
				ok = err != nil && r.Completion == "INVALID" && r.Accepted == 1
			default:
				ok = err != nil && r.Completion == "INVALID" && r.Unresolved == 1 && r.Rejected == 0
			}
			if !ok || r.Verdict.Success() || err != nil && r.Verdict != verify.Unknown || len(r.Findings)+len(r.Secondary)+len(r.Corpus) != 0 {
				t.Fatalf("admissibility: %+v calls=%d err=%v", r, calls, err)
			}
		})
	}
}

func TestCampaignLimitsValidatedBeforeExecution(t *testing.T) {
	for _, mode := range []string{"missing check", "missing strategy", "missing encoder", "disabled import", "negative retention", "negative confirmation", "negative shrink", "zero findings", "trial overflow"} {
		t.Run(mode, func(t *testing.T) {
			s := property.Suite[int]{Codec: property.Constant(7), Check: func(context.Context, int) (property.Observation, error) {
				t.Fatal("observed an input under invalid limits")
				return property.Observation{}, nil
			}}
			o := property.SweepOptions{Subject: "checkout", Protocol: "fixed", MaxFindings: 2, Trials: 1}
			switch mode {
			case "missing check":
				s.Check = nil
			case "missing strategy":
				o.ShrinkWork = 1
			case "missing encoder":
				s.Codec.Encode, o.CorpusLimit = nil, 1
			case "disabled import":
				o.Corpus = []guidance.Example{{}}
			case "negative retention":
				o.CorpusLimit = -1
			case "negative confirmation":
				o.ConfirmWork = -1
			case "negative shrink":
				o.ShrinkWork = -1
			case "zero findings":
				o.MaxFindings = 0
			case "trial overflow":
				o.Trials, o.Regressions = math.MaxInt, []decision.Witness{{}}
			}
			r, err := property.RunCampaign(context.Background(), s, o)
			if err == nil || r.Verdict != verify.Unknown || r.Completion != "INVALID" || r.Trials != 0 {
				t.Fatalf("invalid configuration: %+v err=%v", r, err)
			}
		})
	}
}
