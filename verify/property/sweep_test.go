package property_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
	"github.com/reoring/go4t/verify/property"
)

func invoiceInput(n int) decision.Witness {
	return decision.Witness{Subject: "checkout/v1", Protocol: "invoice/v1", Choices: []decision.Choice{{
		Site: "quantity", Kind: "choice", Value: uint64(n),
		Options: []string{"none", "one", "two", "three", "four", "five", "six", "seven"},
	}}}
}

func invoiceID(field string) verify.FailureID {
	return verify.FailureID{Domain: "checkout", Property: "invoice", Kind: "MISMATCH", Field: field}
}

// Three overlapping failures have different smallest inputs. A fourth
// (refund) appears first in their neighborhoods, then on a later trial.
func invoiceReplay(_ context.Context, w decision.Witness) (property.Observation, error) {
	tape, err := w.Replay("checkout/v1", "invoice/v1")
	if err != nil {
		return property.Observation{}, err
	}
	n, err := tape.Choose("quantity", invoiceInput(0).Choices[0].Options)
	if end := tape.Finish(); err == nil {
		err = end
	}
	if err != nil || n == 0 {
		return property.Observation{Rejected: true}, err
	}
	o := property.Observation{Feedback: guidance.Feedback{
		Sites: []string{"checkout"}, Max: map[string]int64{"units": int64(n)}, Min: map[string]int64{"price": 10},
	}}
	for i, field := range []string{"total", "units", "tax"} {
		if n >= 3+i {
			o.Failures = append(o.Failures, invoiceID(field))
		}
	}
	if n >= 3 {
		o.Failures = append(o.Failures, invoiceID("total")) // another check of the same field
	}
	if n%5 == 2 {
		o.Failures = append(o.Failures, invoiceID("refund"))
	}
	return o, nil
}

func invoicePlan(ns ...int) property.Campaign {
	return property.Campaign{
		Subject: "checkout/v1", Protocol: "invoice/v1", Trials: len(ns),
		MaxFindings: 6, ShrinkWork: 40, ConfirmWork: 10,
		Next:   func(i int) (decision.Witness, error) { return invoiceInput(ns[i]), nil },
		Replay: invoiceReplay,
		Candidates: func(w decision.Witness, yield func(decision.Witness) bool) error {
			for n := range int(w.Choices[0].Value) {
				if !yield(invoiceInput(n)) {
					break
				}
			}
			return nil
		},
	}
}

func TestCampaignClasses(t *testing.T) {
	p := invoicePlan(0, 6, 3, 4)
	p.Regressions = []decision.Witness{invoiceInput(1)}
	var observed []int
	var source guidance.Feedback
	p.Replay = func(ctx context.Context, w decision.Witness) (property.Observation, error) {
		o, err := invoiceReplay(ctx, w)
		source = o.Feedback
		w.Choices[0].Options[0] = "changed"
		return o, err
	}
	p.Observe = func(i int, e guidance.Example) error {
		observed = append(observed, i)
		if uint64(e.Feedback.Max["units"]) != e.Witness.Choices[0].Value {
			t.Fatal("observed feedback attributed to another input")
		}
		e.Witness.Choices[0].Options[0] = "changed"
		e.Feedback.Sites[0], e.Feedback.Max["units"], e.Feedback.Min["price"] = "changed", -1, -1
		if source.Sites[0] != "checkout" || source.Max["units"] < 0 || source.Min["price"] < 0 {
			t.Fatal("observer mutated replay feedback")
		}
		return nil
	}
	h, err := property.Sweep(context.Background(), p)
	if err != nil || h.Verdict != verify.Counterexample || h.Completion != "COMPLETE" || h.Trials != 5 || h.Accepted != 4 || h.Rejected != 1 || h.Unresolved != 0 || !slices.Equal(observed, []int{1, 2, 3}) {
		t.Fatalf("measurement: %+v observed=%v err=%v", h, observed, err)
	}
	// Each neighborhood restarts once: 4+3, 5+4, 6+5. Confirm the initial
	// set once, each reduction once, and the separate refund witness once.
	if len(h.Findings) != 3 || len(h.Secondary) != 1 || h.Probes != 27 || h.Confirmations != 5 {
		t.Fatalf("discovery: %+v", h)
	}
	for i, field := range []string{"total", "units", "tax"} {
		f := h.Findings[i]
		if f.ID != invoiceID(field) || f.Count != 3-i || f.FirstSeen != 3 || f.Original.Choices[0].Value != 6 || f.Reduced == nil || f.Reduced.Choices[0].Value != uint64(3+i) {
			t.Fatalf("%s: %+v", field, f)
		}
		for _, w := range []decision.Witness{f.Original, *f.Reduced} {
			o, err := invoiceReplay(context.Background(), w)
			if err != nil || !slices.Contains(o.Failures, f.ID) {
				t.Fatalf("unreplayable %s: %+v %v", field, o, err)
			}
		}
	}
	if s := h.Secondary[0]; s.ID != invoiceID("refund") || s.Count != 0 || s.FirstSeen != 3 || s.Reduced != nil || s.Original.Choices[0].Value != 2 {
		t.Fatalf("secondary: %+v", s)
	}
	h.Findings[0].Original.Choices[0].Options[0] = "changed"
	if h.Findings[1].Original.Choices[0].Options[0] != "none" || p.Regressions[0].Choices[0].Options[0] != "none" {
		t.Fatal("shared witness storage")
	}
}

func TestCampaignPromotion(t *testing.T) {
	p := invoicePlan(6, 7)
	calls := 0
	p.Replay = func(ctx context.Context, w decision.Witness) (property.Observation, error) {
		o, err := invoiceReplay(ctx, w)
		calls++
		if calls%2 == 0 {
			slices.Reverse(o.Failures)
		}
		return o, err
	}
	h, err := property.Sweep(context.Background(), p)
	if err != nil || len(h.Findings) != 4 || len(h.Secondary) != 0 || h.Probes != 32 || h.Confirmations != 7 {
		t.Fatalf("promotion: %+v %v", h, err)
	}
	if f := h.Findings[3]; f.ID != invoiceID("refund") || f.Count != 1 || f.FirstSeen != 2 || f.Original.Choices[0].Value != 7 || f.Reduced == nil || f.Reduced.Choices[0].Value != 2 {
		t.Fatalf("probe substituted for measured occurrence: %+v", f)
	}
}

func TestCampaignCutoffs(t *testing.T) {
	for _, tc := range []struct {
		name, completion                          string
		limit, shrink, confirm                    int
		primary, secondary, probes, confirmations int
	}{
		{"simultaneous cap", "MAX_FINDINGS", 2, 40, 10, 2, 0, 0, 1},
		{"secondary cap", "MAX_FINDINGS", 4, 40, 10, 3, 1, 3, 2},
		{"unconfirmed", "CONFIRM_BUDGET", 6, 40, 0, 0, 0, 0, 0},
		{"secondary cutoff", "CONFIRM_BUDGET", 6, 40, 1, 3, 0, 3, 1},
		{"reduction cutoff", "CONFIRM_BUDGET", 6, 40, 2, 3, 1, 4, 2},
		{"partial shrink", "SHRINK_BUDGET", 6, 4, 10, 3, 1, 4, 3},
		{"regression first", "FIRST_FAILURE", 6, 0, 10, 3, 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := invoicePlan(7)
			p.Regressions = []decision.Witness{invoiceInput(6)}
			p.Next = func(int) (decision.Witness, error) { t.Fatal("generated after cutoff"); return decision.Witness{}, nil }
			p.MaxFindings, p.ShrinkWork, p.ConfirmWork = tc.limit, tc.shrink, tc.confirm
			p.FirstFailure = tc.completion == "FIRST_FAILURE"
			h, err := property.Sweep(context.Background(), p)
			want := verify.Counterexample
			if tc.primary == 0 {
				want = verify.Unknown
			}
			if err != nil || h.Completion != tc.completion || h.Verdict != want || h.Trials != 1 || len(h.Findings) != tc.primary || len(h.Secondary) != tc.secondary || h.Probes != tc.probes || h.Confirmations != tc.confirmations {
				t.Fatalf("cutoff: %+v %v", h, err)
			}
			for i, f := range h.Findings {
				if f.Original.Choices[0].Value != 6 || (f.Reduced != nil) != (i == 0 && tc.completion == "SHRINK_BUDGET") {
					t.Fatalf("lost original or published unconfirmed reduction: %+v", f)
				}
			}
		})
	}
}

func TestCampaignInterrupted(t *testing.T) {
	for _, mode := range []string{"original changed", "secondary changed", "cancel confirmation", "cancel probe", "timeout", "stale candidate", "candidate error", "observer error", "next error", "execution error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := invoicePlan(6, 7)
			failure := errors.New("caller failed")
			var scratch []verify.FailureID
			calls := 0
			p.Replay = func(ctx context.Context, w decision.Witness) (property.Observation, error) {
				calls++
				o, err := invoiceReplay(ctx, w)
				scratch = append(scratch[:0], o.Failures...)
				o.Failures = scratch
				switch {
				case mode == "original changed" && calls == 2, mode == "secondary changed" && calls == 6:
					o.Failures[0].Fault = "changed"
				case mode == "cancel confirmation" && calls == 2, mode == "cancel probe" && calls == 3:
					cancel()
				case mode == "timeout" && calls == 6:
					return o, context.DeadlineExceeded
				case mode == "execution error" && calls == 1:
					return o, failure
				}
				return o, err
			}
			completion, cause, primary := "INVALID", failure, 3
			switch mode {
			case "original changed", "secondary changed":
				completion, cause = "NON_REPEATABLE", nil
			case "cancel confirmation", "cancel probe":
				completion, cause = "CANCELED", context.Canceled
			case "timeout":
				completion, cause = "CANCELED", context.DeadlineExceeded
			case "stale candidate":
				completion, cause = "REPLAY_DRIFT", decision.ErrDrift
				p.Candidates = func(_ decision.Witness, yield func(decision.Witness) bool) error {
					w := invoiceInput(3)
					w.Protocol = "invoice/v0"
					yield(w)
					return nil
				}
			case "candidate error":
				p.Candidates = func(decision.Witness, func(decision.Witness) bool) error { return failure }
			case "observer error":
				p.Observe = func(int, guidance.Example) error { return failure }
			case "next error":
				p.Regressions, p.ShrinkWork = []decision.Witness{invoiceInput(6)}, 0
				p.Next = func(int) (decision.Witness, error) { return decision.Witness{}, failure }
			}
			verdict := verify.Counterexample
			if mode == "original changed" || mode == "cancel confirmation" || mode == "observer error" || mode == "execution error" {
				primary, verdict = 0, verify.Unknown
			}
			h, err := property.Sweep(ctx, p)
			if err == nil || cause != nil && !errors.Is(err, cause) || h.Completion != completion || h.Verdict != verdict || len(h.Findings) != primary || len(h.Secondary) != 0 || h.Trials != 1 || calls != h.Trials+h.Confirmations+h.Probes {
				t.Fatalf("interrupted: %+v calls=%d err=%v", h, calls, err)
			}
		})
	}
}
