package replay_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/replay"
	c "github.com/reoring/go4t/verify/conformance"
)

func shrinkEvidence(path []string, outcome replay.Outcome) replay.ConformanceResult {
	return replay.ConformanceResult{
		Subject: contract.Fingerprint("receiver"), SuiteDigest: contract.Fingerprint("charges"),
		TraceDigest: contract.Fingerprint(path...), Prefix: len(path), Outcome: outcome,
	}
}

// This receiver commits before replying but loses its receipt on restart.
type shrinkLedger struct {
	commits [2]int
	receipt int
}

func (l *shrinkLedger) send(id, account int, drop bool) error {
	if l.receipt != id {
		l.commits[account]++
		l.receipt = id
	}
	if drop {
		return lostReply
	}
	return nil
}

func TestShrinkLostReply(t *testing.T) {
	var ledger shrinkLedger
	resets, inject := 0, true
	run := func(path []string) (replay.ConformanceResult, error) {
		r := shrinkEvidence(path, replay.Matched)
		// Validate even commands after a possible early difference.
		pending := false
		for i, cmd := range path {
			switch {
			case cmd == "restart", cmd == "select-B" && !pending:
			case cmd == "charge/drop" && !pending:
				pending = true
			case cmd == "retry" && pending:
				pending = false
			default:
				r.Outcome, r.Prefix = replay.Invalid, i+1
				return r, disabled
			}
		}
		ledger = shrinkLedger{}
		resets++
		var want [2]int
		account, id := 0, 0
		for i, cmd := range path {
			switch cmd {
			case "select-B":
				account = 1
			case "restart":
				ledger.receipt = 0
			case "charge/drop", "retry":
				var wantErr error
				if cmd == "charge/drop" {
					id++
					want[account]++
					wantErr = lostReply
				}
				if ledger.send(id, account, inject && cmd == "charge/drop") != wantErr {
					r.Outcome, r.Prefix = replay.Inconclusive, i+1
					return r, nil
				}
				if ledger.commits[account] != want[account] {
					r.Outcome, r.Prefix = replay.Diverged, i+1
					r.Difference = c.Difference{Kind: "commit-count", Field: [2]string{"A", "B"}[account], Operation: cmd, Fault: "lost-reply"}
					return r, nil
				}
			}
		}
		return r, nil
	}
	var path []string
	for range 64 {
		path = append(path, "charge/drop", "retry")
	}
	want := []string{"select-B", "charge/drop", "restart", "retry"}
	path = append(path, want...)
	path = append(path, "restart")
	original := slices.Clone(path)
	before, err := run(path)
	d := c.Difference{Kind: "commit-count", Field: "B", Operation: "retry", Fault: "lost-reply"}
	if err != nil || before.Difference != d || before.Prefix != len(path)-1 {
		t.Fatalf("original: %+v, %v", before, err)
	}
	got, err := replay.Shrink(context.Background(), path, run, 64)
	if err != nil || !got.Minimal || !slices.Equal(got.Path, want) || !slices.Equal(path, original) ||
		got.Result.Difference != d || got.Result.Prefix != len(want) || got.Result.TraceDigest != contract.Fingerprint(want...) ||
		ledger.commits != [2]int{0, 2} {
		t.Fatalf("shrunk: %+v, %v, commits %v", got, err, ledger.commits)
	}
	t.Logf("lost reply: %d -> %d commands in %d probes", len(path), len(got.Path), got.Calls)
	n := resets
	bad, err := replay.Shrink(context.Background(), append(path, "retry"), run, 64)
	if !errors.Is(err, disabled) || bad.Minimal || bad.Calls != 1 || resets != n {
		t.Fatalf("disabled suffix reached receiver: %+v, %v", bad, err)
	}
	inject = false
	bad, err = replay.Shrink(context.Background(), want, run, 64)
	if err == nil || bad.Minimal || bad.Calls != 1 {
		t.Fatalf("missing fault: %+v, %v", bad, err)
	}
}

func TestShrinkOneMinimalNotShortest(t *testing.T) {
	// Deleting cancel enables deletion of the earlier permit. The balanced
	// pair can then be dropped together but not one command at a time.
	run := func(p []string) (replay.ConformanceResult, error) {
		r := shrinkEvidence(p, replay.Matched)
		if slices.Contains(p, "open") != slices.Contains(p, "close") ||
			(slices.Contains(p, "cancel") && !slices.Contains(p, "permit")) {
			r.Outcome = replay.Invalid
		} else if slices.Contains(p, "commit") {
			r.Outcome, r.Difference.Kind = replay.Diverged, "unapproved-commit"
		}
		return r, nil
	}
	path := []string{"permit", "open", "cancel", "close", "commit"}
	got, err := replay.Shrink(context.Background(), path, run, 32)
	shorter, _ := run([]string{"commit"})
	if err != nil || !got.Minimal || !slices.Equal(got.Path, []string{"open", "close", "commit"}) || got.Result.Difference != shorter.Difference {
		t.Fatalf("one-deletion minimum: %+v, %v", got, err)
	}
}

func TestShrinkEvidence(t *testing.T) {
	type result = replay.ConformanceResult
	d := c.Difference{Kind: "commit-count", Field: "A", Operation: "retry", Fault: "lost-reply"}
	for _, tc := range []struct {
		name    string
		change  func(*result)
		err     error
		minimal bool
	}{
		{"other kind", func(r *result) { r.Difference.Kind = "wrong-target" }, nil, true},
		{"other operation", func(r *result) { r.Difference.Operation = "send" }, nil, true},
		{"other fault", func(r *result) { r.Difference.Fault = "timeout" }, nil, true},
		{"missing kind", func(r *result) { r.Difference.Kind = "" }, nil, false},
		{"changed subject", func(r *result) { r.Subject = contract.Fingerprint("other") }, nil, false},
		{"changed suite", func(r *result) { r.SuiteDigest = contract.Fingerprint("other") }, nil, false},
		{"unknown", func(r *result) { r.Outcome = replay.Inconclusive }, nil, false},
		{"bad prefix", func(r *result) { r.Prefix = 1 }, nil, false},
		{"probe error", nil, lostReply, false},
		{"timeout", func(r *result) { r.Outcome = replay.Invalid }, context.DeadlineExceeded, false},
	} {
		run := func(p []string) (result, error) {
			r := shrinkEvidence(p, replay.Diverged)
			r.Difference = d
			if len(p) != 0 {
				return r, nil
			}
			if tc.change != nil {
				tc.change(&r)
			}
			return r, tc.err
		}
		got, err := replay.Shrink(context.Background(), []string{"retry"}, run, 4)
		if !slices.Equal(got.Path, []string{"retry"}) || got.Result.Difference != d || got.Minimal != tc.minimal ||
			(err == nil) != tc.minimal || (tc.err != nil && !errors.Is(err, tc.err)) {
			t.Fatalf("%s: %+v, %v", tc.name, got, err)
		}
	}
}

func TestShrinkBudgetAndIsolation(t *testing.T) {
	for _, budget := range []int{-1, 0, 1, 2, 3} {
		path := []string{"commit"}
		calls := 0
		run := func(p []string) (replay.ConformanceResult, error) {
			calls++
			r := shrinkEvidence(p, replay.Matched)
			if len(p) != 0 {
				if p[0] != "commit" {
					t.Fatalf("probe mutation escaped: %v", p)
				}
				p[0] = "overwritten"
				r.Outcome, r.Difference.Kind = replay.Diverged, "duplicate"
			}
			return r, nil
		}
		got, err := replay.Shrink(context.Background(), path, run, budget)
		if calls != max(0, budget) || got.Calls != calls || got.Minimal != (budget == 3) ||
			(err == nil) != got.Minimal || !slices.Equal(got.Path, []string{"commit"}) {
			t.Fatalf("budget %d: %+v, %v, calls %d", budget, got, err, calls)
		}
		got.Path[0] = "changed"
		if path[0] != "commit" {
			t.Fatalf("caller path changed: %v", path)
		}
	}
}

func TestShrinkResetConfirmation(t *testing.T) {
	for _, mode := range []string{"empty input", "remove all", "flaky", "canceled"} {
		ctx, cancel := context.WithCancel(context.Background())
		path := []string{"noise"}
		if mode == "empty input" {
			path = []string{}
		}
		seenEmpty := false
		run := func(p []string) (replay.ConformanceResult, error) {
			r := shrinkEvidence(p, replay.Diverged)
			r.Prefix, r.Difference.Kind = 0, "initial"
			if len(p) == 0 {
				if seenEmpty {
					switch mode {
					case "flaky":
						return shrinkEvidence(p, replay.Matched), nil
					case "canceled":
						cancel()
					}
				}
				seenEmpty = true
			}
			return r, nil
		}
		got, err := replay.Shrink(ctx, path, run, 2+len(path))
		cancel()
		if len(got.Path) != 0 || got.Calls != 2+len(path) || got.Minimal != (mode == "empty input" || mode == "remove all") ||
			(err == nil) != got.Minimal || (mode == "canceled" && !errors.Is(err, context.Canceled)) {
			t.Fatalf("%s: %+v, %v", mode, got, err)
		}
	}
}
