package property_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/property"
	"github.com/reoring/go4t/verify/shrink"
)

const seed = 0x674f3474

func pack[T any](t *testing.T, c property.Codec[T], x T) []decision.Choice {
	t.Helper()
	choices, err := c.Pack(x)
	if err != nil {
		t.Fatal(err)
	}
	return choices
}

func decode[T any](t *testing.T, c property.Codec[T], choices []decision.Choice) T {
	t.Helper()
	tape := decision.Strict(choices)
	got, err := c.Draw(tape, -123, 99)
	if err != nil {
		t.Fatal(err)
	}
	if err := tape.Finish(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestFloatRegressionBeforeFresh(t *testing.T) {
	const payload = 0xfff8000000000042
	c := property.Float("reading", 0)
	regression := pack(t, c, math.Float64frombits(payload))
	var observed []uint64
	p := property.Property[float64]{Subject: "normalize/v1", Protocol: "float-bits", Codec: c}
	p.Check = property.Differential(p.Subject, p.Protocol, nil, func(v float64) float64 {
		observed = append(observed, math.Float64bits(v))
		return v
	}, func(v float64) float64 {
		if v == 0 {
			return 0
		}
		return v
	}, c.Equal)
	r, err := property.Run(context.Background(), p, property.Options{Regressions: [][]decision.Choice{regression}, Trials: 8, Seed: seed})
	if err != nil || r.Verdict != verify.Counterexample || r.Accepted != 3 || r.Regressions != 1 || r.Fresh != 2 || !slices.Equal(observed, []uint64{payload, math.Float64bits(math.NaN()), 1 << 63}) {
		t.Fatalf("got %+v, observed %x, err=%v", r, observed, err)
	}
	if bits := math.Float64bits(decode(t, c, r.Choices)); bits != 1<<63 {
		t.Fatalf("lost signed zero: %x", bits)
	}
}

type order struct {
	units  int64
	member bool
}

func checkout() property.Property[order] {
	p := property.Property[order]{Subject: "checkout/v1", Protocol: "member-postage/v1"}
	p.Codec = property.Record(property.Int("units", 0), property.Bool("member", 1),
		func(n int64, member bool) order { return order{n, member} }, func(o order) (int64, bool) { return o.units, o.member })
	guest := func(o order) int {
		if o.units == 1 {
			return 300
		}
		return 500
	}
	p.Check = property.Differential(p.Subject, p.Protocol, func(o order) bool { return o.units > 0 }, func(o order) int {
		if o.member {
			return 0
		}
		return guest(o)
	}, guest, func(a, b int) bool { return a == b })
	units := property.IntStrategy()
	p.Strategy = &shrink.Strategy[order]{
		Clone: func(o order) order { return o },
		Smaller: func(a, b order) bool {
			return units.Smaller(a.units, b.units) || a.units == b.units && !a.member && b.member
		},
		Candidates: func(o order, yield func(order) bool) {
			if o.member && !yield(order{o.units, false}) {
				return
			}
			units.Candidates(o.units, func(n int64) bool { return yield(order{n, o.member}) })
		},
	}
	return p
}

func TestMemberPostage(t *testing.T) {
	ctx := context.Background()
	p := checkout()
	r, err := property.Run(ctx, p, property.Options{Trials: 32, Seed: seed, ShrinkBudget: 12})
	if err != nil || r.Verdict != verify.Counterexample || r.Failure == nil || r.Failure.Kind != "RESULT_MISMATCH" || !r.Minimal || r.Fresh != 2 || r.Rejected != 1 || r.Accepted != 1 {
		t.Fatalf("counterexample: %+v, %v", r, err)
	}
	if got := decode(t, p.Codec, r.Choices); got != (order{1, true}) {
		t.Fatalf("lost precondition or member: %+v", got)
	}
	opts := property.Options{Regressions: [][]decision.Choice{r.Choices}, Seed: -1, Trials: 4}
	again, err := property.Run(ctx, p, opts)
	if err != nil || again.Verdict != verify.Counterexample || again.Regressions != 1 || again.Fresh != 0 || *again.Failure != *r.Failure {
		t.Fatalf("regression: %+v, %v", again, err)
	}
	// Re-evaluate the old input on a new implementation, not the old result.
	p.Subject = "checkout/v2"
	calls := 0
	p.Check = func(_ context.Context, o order) (verify.Assessment, error) {
		calls++
		if calls == 1 && o != (order{1, true}) {
			t.Fatalf("expected regression first, got %+v", o)
		}
		a := verify.Assessment{Subject: p.Subject, Protocol: p.Protocol, Outcome: verify.Passed}
		if o.units <= 0 {
			a.Outcome = verify.Invalid
		}
		return a, nil
	}
	fixed, err := property.Run(ctx, p, opts)
	if err != nil || fixed.Verdict != verify.Tested || fixed.Regressions != 1 || fixed.Fresh != 4 || fixed.Accepted != 3 || fixed.Rejected != 2 || calls != 5 {
		t.Fatalf("retest: %+v, %v", fixed, err)
	}
}

func TestReplayAndRejection(t *testing.T) {
	ctx := context.Background()
	p := checkout()
	invalid := pack(t, p.Codec, order{})
	r, err := property.Run(ctx, p, property.Options{Regressions: [][]decision.Choice{invalid}, Trials: 1})
	if err != nil || r.Verdict != verify.Unknown || r.Rejected != 2 || r.Accepted != 0 {
		t.Fatalf("vacuous pass: %+v, %v", r, err)
	}
	check := p.Check
	calls := 0
	p.Check = func(ctx context.Context, x order) (verify.Assessment, error) { calls++; return check(ctx, x) }
	w := pack(t, p.Codec, order{7, true})
	for _, bad := range [][]decision.Choice{w[:1], append(slices.Clone(w), w[0]), {w[1], w[0]}} {
		got, err := property.Run(ctx, p, property.Options{Replay: &bad})
		if !errors.Is(err, decision.ErrDrift) || got.Verdict != verify.Unknown || calls != 0 {
			t.Fatalf("observed malformed replay: %+v, calls=%d, %v", got, calls, err)
		}
	}
	got, err := property.Run(ctx, p, property.Options{Replay: &w, Seed: -1})
	if err != nil || got.Verdict != verify.Counterexample || calls != 1 || got.Fresh != 0 || got.Regressions != 0 || got.Accepted != 1 {
		t.Fatalf("standalone replay: %+v, calls=%d, %v", got, calls, err)
	}
	if _, err := property.Run(ctx, p, property.Options{Replay: &w, Trials: 1}); err == nil || calls != 1 {
		t.Fatal("mixed fresh trials and replay")
	}
}

func TestZeroDrawAndLostSubject(t *testing.T) {
	p := property.Property[int]{Subject: "v1", Protocol: "p", Codec: property.Constant(7)}
	calls := 0
	p.Check = func(_ context.Context, x int) (verify.Assessment, error) {
		calls++
		return verify.Assessment{Subject: p.Subject, Protocol: p.Protocol, Outcome: verify.Failed, Failure: verify.FailureID{Domain: "test", Property: "constant", Kind: "wrong"}}, nil
	}
	stale := pack(t, property.Bool("gone", 0), true)
	if _, err := property.Run(context.Background(), p, property.Options{Replay: &stale}); !errors.Is(err, decision.ErrDrift) || calls != 0 {
		t.Fatalf("unused choices overlooked: calls=%d, %v", calls, err)
	}
	got, err := property.Run(context.Background(), p, property.Options{Trials: 1})
	if err != nil || got.Verdict != verify.Counterexample || got.Choices == nil || len(got.Choices) != 0 {
		t.Fatalf("zero draws: %+v, %v", got, err)
	}
	for _, outcome := range []verify.Outcome{verify.Invalid, verify.Passed, verify.Failed} {
		p.Check = func(context.Context, int) (verify.Assessment, error) {
			return verify.Assessment{Protocol: p.Protocol, Outcome: outcome}, nil
		}
		r, err := property.Run(context.Background(), p, property.Options{Replay: &got.Choices})
		if !errors.Is(err, decision.ErrDrift) || r.Verdict != verify.Unknown || r.Accepted+r.Rejected != 0 {
			t.Fatalf("lost subject counted: %+v, %v", r, err)
		}
	}
}

func TestShrinkBudgetAndConfirmation(t *testing.T) {
	for _, mode := range []string{"budget", "origin", "final", "protocol", "encoding", "canceled", "complete"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := property.Property[int64]{Subject: "storage", Protocol: "roundtrip", Codec: property.Int("n", 0), Strategy: property.IntStrategy()}
			opts := property.Options{Regressions: [][]decision.Choice{pack(t, p.Codec, 3)}, ShrinkBudget: 5}
			if mode == "budget" {
				opts.ShrinkBudget = 4
			}
			if mode == "encoding" {
				encode := p.Codec.Encode
				p.Codec.Encode = func(tape *decision.Tape, v int64) error { return encode(tape, v+1) }
			}
			calls := 0
			p.Check = func(_ context.Context, n int64) (verify.Assessment, error) {
				calls++
				a := verify.Assessment{Subject: p.Subject, Protocol: p.Protocol, Outcome: verify.Invalid}
				if n > 0 {
					a.Outcome = verify.Failed
					a.Failure = verify.FailureID{Domain: "store", Property: "id", Kind: "large"}
				}
				switch {
				case mode == "origin" && calls == 2, mode == "final" && calls == 6:
					a.Failure.Kind = "other"
				case mode == "protocol" && n == 0:
					a.Protocol = "changed"
				case mode == "canceled" && calls == 6:
					cancel()
				}
				return a, nil
			}
			r, err := property.Run(ctx, p, opts)
			if mode == "complete" {
				if err != nil || !r.Minimal || r.Probes != 5 || calls != 6 || decode(t, p.Codec, r.Choices) != 1 {
					t.Fatalf("confirmation: %+v, calls=%d, %v", r, calls, err)
				}
				return
			}
			if err == nil || r.Minimal || r.Failure != nil || r.Choices != nil || r.Verdict == verify.Counterexample {
				t.Fatalf("unconfirmed witness: %+v, calls=%d, %v", r, calls, err)
			}
			if mode == "budget" && (!errors.Is(err, shrink.ErrBudget) || r.Verdict != verify.Bounded || r.Probes != 4 || calls != 5) || mode == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("stop: %+v, calls=%d, %v", r, calls, err)
			}
		})
	}
}
