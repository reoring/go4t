package conformance

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/replay"
)

// shrink keeps the first difference, not its position. Only a complete
// single-deletion sweep and an independent replay establish one-minimality.
func shrink(path []string, run Probe, budget int) (short []string, calls int, minimal bool) {
	short = slices.Clone(path)
	// Give each reset/replay a private copy, never the accepted path. Even a
	// probe retaining or overwriting its argument cannot change later trials.
	without := func(lo, hi int) Result {
		if calls >= budget {
			return Result{Outcome: Inconclusive}
		}
		candidate := make([]string, len(short)-(hi-lo))
		copy(candidate, short[:lo])
		copy(candidate[lo:], short[hi:])
		calls++
		r := run(candidate)
		if r.Prefix < 0 || r.Prefix > len(candidate) || (r.Outcome == Diverged && r.Difference.Kind == "") {
			return Result{Outcome: Inconclusive}
		}
		return r
	}
	first := without(0, 0)
	if first.Outcome != Diverged {
		return short, calls, false
	}

	// Try deleting everything, then successively halve the chunk size. A
	// deletion can enable an earlier deletion, so restart even at width one.
	for width := len(short); width > 0; width /= 2 {
		for lo := 0; lo+width <= len(short); {
			hi := lo + width
			r := without(lo, hi)
			switch r.Outcome {
			case Diverged:
				if r.Difference == first.Difference {
					short = slices.Delete(short, lo, hi)
					lo = 0
					continue
				}
			case Invalid, Matched: // Disabled inputs and clean runs are not witnesses.
			default: // Missing evidence is not a negative comparison.
				return short, calls, false
			}
			lo = hi
		}
	}
	last := without(0, 0)
	return short, calls, last.Outcome == Diverged && last.Difference == first.Difference
}

// A charge commits before its reply. This receiver incorrectly keeps the
// deduplication receipt only in memory, but the ledger and client survive.
type shrinkView struct {
	commits [2]int
	lost    bool
}

type shrinkLedger struct {
	shrinkView
	account int
	cached  bool
}

func shrinkEnabled(event string, lost bool) bool {
	switch event {
	case "restart":
		return true
	case "retry":
		return lost
	case "select-B", "charge", "charge/drop":
		return !lost
	}
	return false
}

func (l *shrinkLedger) Reset(context.Context) error {
	*l = shrinkLedger{}
	return nil
}

func (l *shrinkLedger) Apply(_ context.Context, event string) error {
	if !shrinkEnabled(event, l.lost) {
		return errors.New("disabled ledger command")
	}
	switch event {
	case "select-B":
		l.account = 1
	case "charge", "charge/drop":
		l.commits[l.account]++
		l.cached, l.lost = true, event == "charge/drop"
	case "restart":
		l.cached = false
	case "retry":
		if !l.cached {
			l.commits[l.account]++
		}
		l.cached, l.lost = true, false
	}
	return nil
}

func (l *shrinkLedger) Observe(context.Context) (shrinkView, error) {
	return l.shrinkView, nil
}

func shrinkProbe(ledger replay.Adapter[shrinkView]) Probe {
	return func(path []string) Result {
		// Validate even the suffix beyond a possible early difference.
		lost := false
		for i, event := range path {
			if !shrinkEnabled(event, lost) {
				return Result{Outcome: Invalid, Prefix: i + 1}
			}
			if event != "restart" {
				lost = event == "charge/drop"
			}
		}
		ctx := context.Background()
		if err := ledger.Reset(ctx); err != nil {
			return Result{Outcome: Inconclusive}
		}
		var want shrinkView
		account := 0
		d := Difference{Kind: "commit-count", Operation: "reset"}
		for prefix := 0; ; prefix++ {
			got, err := ledger.Observe(ctx)
			if err != nil || got.lost != want.lost {
				return Result{Outcome: Inconclusive, Prefix: prefix}
			}
			for k, count := range want.commits {
				if got.commits[k] != count {
					d.Field = [2]string{"account/A", "account/B"}[k]
					return Result{Outcome: Diverged, Difference: d, Prefix: prefix}
				}
			}
			if prefix == len(path) {
				return Result{Outcome: Matched, Prefix: prefix}
			}
			// Only a new charge may commit. A retry must use the receipt
			// even if a restart intervened after the observed lost reply.
			d.Operation = path[prefix]
			switch d.Operation {
			case "select-B":
				account = 1
			case "charge", "charge/drop":
				want.commits[account]++
				want.lost = d.Operation == "charge/drop"
			case "retry":
				want.lost = false
			}
			d.Fault = ""
			if got.lost || want.lost {
				d.Fault = "lost-reply"
			}
			if err := ledger.Apply(ctx, d.Operation); err != nil {
				return Result{Outcome: Inconclusive, Prefix: prefix + 1}
			}
		}
	}
}

func TestShrinkLostReply(t *testing.T) {
	var path []string
	for range 64 {
		path = append(path, "charge", "restart", "charge/drop", "retry")
	}
	want := []string{"select-B", "charge/drop", "restart", "retry"}
	path = append(path, want...)
	path = append(path, "charge")
	run := shrinkProbe(new(shrinkLedger))
	d := Difference{Kind: "commit-count", Field: "account/B", Operation: "retry", Fault: "lost-reply"}
	before := run(path)
	if before != (Result{Outcome: Diverged, Difference: d, Prefix: len(path) - 1}) {
		t.Fatalf("original: %+v", before)
	}
	short, calls, minimal := shrink(path, run, 128)
	after := run(short)
	if !minimal || !slices.Equal(short, want) || after != (Result{Outcome: Diverged, Difference: d, Prefix: len(want)}) {
		t.Fatalf("after %d probes: %v, minimal=%t, %+v", calls, short, minimal, after)
	}
	for i, outcome := range []Outcome{Diverged, Invalid, Matched, Matched} {
		r := run(slices.Delete(slices.Clone(short), i, i+1))
		other := d
		other.Field = "account/A"
		if r.Outcome != outcome || (outcome == Diverged && r.Difference != other) {
			t.Fatalf("delete %q: %+v", short[i], r)
		}
	}
	t.Logf("%d -> %d commands %v, prefix %d -> %d, %d probes, one-minimal", len(path), len(short), short, before.Prefix, after.Prefix, calls)
}

// The requested fault was not injected. Missing evidence must not look like
// a clean retry or like a different counterexample.
type shrinkNoDrop struct{ shrinkLedger }

func (l *shrinkNoDrop) Apply(ctx context.Context, event string) error {
	if event == "charge/drop" {
		event = "charge"
	}
	return l.shrinkLedger.Apply(ctx, event)
}

func TestShrinkRejectsBadPlanAndMissingFault(t *testing.T) {
	path := []string{"charge/drop", "restart", "retry"}
	run := shrinkProbe(new(shrinkLedger))
	for _, tc := range []struct {
		path []string
		run  Probe
		want Outcome
	}{
		{[]string{"retry"}, run, Invalid},
		{append(path, "unknown"), run, Invalid},
		{append(path, "retry"), run, Invalid},
		{[]string{"charge/drop", "retry"}, run, Matched},
		{path, shrinkProbe(new(shrinkNoDrop)), Inconclusive},
	} {
		original := tc.run(tc.path)
		_, calls, minimal := shrink(tc.path, tc.run, 16)
		if original.Outcome != tc.want || minimal || calls != 1 {
			t.Fatalf("%v: %+v, want %s, calls=%d minimal=%t", tc.path, original, tc.want, calls, minimal)
		}
	}
}

func TestShrinkOneMinimalNotShortest(t *testing.T) {
	// Removing cancel makes its earlier permit redundant. The balanced pair
	// can then be removed together, but neither endpoint alone is legal.
	path := []string{"permit", "open", "cancel", "close", "commit"}
	run := func(p []string) Result {
		if slices.Contains(p, "open") != slices.Contains(p, "close") ||
			(slices.Contains(p, "cancel") && !slices.Contains(p, "permit")) {
			return Result{Outcome: Invalid}
		}
		if slices.Contains(p, "commit") {
			return Result{Outcome: Diverged, Difference: Difference{Kind: "unapproved-commit"}, Prefix: len(p)}
		}
		return Result{Outcome: Matched, Prefix: len(p)}
	}
	short, calls, minimal := shrink(path, run, 32)
	smaller := []string{"commit"}
	if !minimal || !slices.Equal(short, []string{"open", "close", "commit"}) || run(smaller).Difference != run(path).Difference {
		t.Fatalf("%v after %d probes, minimal=%t", short, calls, minimal)
	}
	t.Logf("one-minimal %v after %d probes; shorter witness %v", short, calls, smaller)
}

func TestShrinkEvidence(t *testing.T) {
	d := Difference{Kind: "commit-count", Field: "account/A", Operation: "retry", Fault: "lost-reply"}
	for _, tc := range []struct {
		name    string
		trial   Result
		minimal bool
	}{
		{"another failure", Result{Outcome: Diverged, Difference: Difference{"wrong-target", d.Field, d.Operation, d.Fault}}, true},
		{"another operation", Result{Outcome: Diverged, Difference: Difference{d.Kind, d.Field, "send", d.Fault}}, true},
		{"another fault", Result{Outcome: Diverged, Difference: Difference{d.Kind, d.Field, d.Operation, "timeout"}}, true},
		{"unobservable", Result{Outcome: Inconclusive, Difference: d}, false},
		{"out of range", Result{Outcome: Diverged, Difference: d, Prefix: 1}, false},
	} {
		run := func(p []string) Result {
			if len(p) == 0 {
				return tc.trial
			}
			return Result{Outcome: Diverged, Difference: d, Prefix: 1}
		}
		short, _, minimal := shrink([]string{"retry"}, run, 8)
		if !slices.Equal(short, []string{"retry"}) || minimal != tc.minimal {
			t.Fatalf("%s: %v minimal=%t", tc.name, short, minimal)
		}
	}
}

func TestShrinkBudgetAndReplay(t *testing.T) {
	initial := func([]string) Result {
		return Result{Outcome: Diverged, Difference: Difference{Kind: "initial"}}
	}
	for _, p := range [][]string{{}, {"noise"}} {
		short, calls, minimal := shrink(p, initial, 2+len(p))
		if !minimal || len(short) != 0 || calls != 2+len(p) {
			t.Fatalf("initial difference: %v -> %v, calls=%d minimal=%t", p, short, calls, minimal)
		}
	}
	for _, budget := range []int{-1, 0, 1, 2, 3} {
		n := 0
		path := []string{"commit"}
		run := func(p []string) Result {
			n++
			if len(p) == 0 {
				return Result{Outcome: Matched}
			}
			if p[0] != "commit" {
				t.Fatalf("probe mutation escaped: %v", p)
			}
			p[0] = "overwritten"
			return Result{Outcome: Diverged, Difference: Difference{Kind: "duplicate"}, Prefix: 1}
		}
		short, calls, minimal := shrink(path, run, budget)
		if n != calls || calls != max(0, budget) || minimal != (budget == 3) || !slices.Equal(short, []string{"commit"}) {
			t.Fatalf("budget=%d: %v, calls=%d actual=%d minimal=%t", budget, short, calls, n, minimal)
		}
		short[0] = "returned"
		if path[0] != "commit" {
			t.Fatalf("input changed: %v", path)
		}
	}
	seenEmpty := false
	flaky := func(p []string) Result {
		if len(p) == 0 {
			if seenEmpty {
				return Result{Outcome: Matched}
			}
			seenEmpty = true
		}
		return initial(p)
	}
	if _, calls, minimal := shrink([]string{"noise"}, flaky, 8); minimal || calls != 3 {
		t.Fatalf("non-repeatable initial difference: calls=%d minimal=%t", calls, minimal)
	}
}
