package shrink_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
)

func duplicateCharge() verify.Assessment {
	return verify.Assessment{Subject: "ledger-1", Protocol: "charge-1", Outcome: verify.Failed,
		Failure: verify.FailureID{Domain: "ledger", Property: "once", Kind: "duplicate", Operation: "retry", Field: "B", Fault: "drop"}}
}

func TestMinimizeAttribution(t *testing.T) {
	base := duplicateCharge()
	for _, tc := range []struct {
		name   string
		change func(*verify.Assessment)
		abort  bool
	}{
		{"other field", func(a *verify.Assessment) { a.Failure.Field = "A" }, false},
		{"other fault", func(a *verify.Assessment) { a.Failure.Fault = "restart" }, false},
		{"other operation", func(a *verify.Assessment) { a.Failure.Operation = "submit" }, false},
		{"other kind", func(a *verify.Assessment) { a.Failure.Kind = "missing" }, false},
		{"other property", func(a *verify.Assessment) { a.Failure.Property = "authorized" }, false},
		{"missing kind", func(a *verify.Assessment) { a.Failure.Kind = " " }, true},
		{"subject changed", func(a *verify.Assessment) { a.Subject = "ledger-2" }, true},
		{"protocol changed", func(a *verify.Assessment) { a.Protocol = "charge-2"; a.Outcome = verify.Invalid }, true},
		{"inconclusive", func(a *verify.Assessment) { a.Outcome = verify.Inconclusive }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := []int{7}
			probe := func(_ context.Context, p []int) (verify.Assessment, error) {
				a := base
				if len(p) == 0 {
					tc.change(&a)
				} else {
					if p[0] != 7 {
						t.Fatalf("probe mutation survived reset: %v", p)
					}
					p[0] = -1
				}
				return a, nil
			}
			got, err := shrink.Sequence(context.Background(), path, probe, 3)
			if (err != nil) != tc.abort || got.Minimal == tc.abort || got.Assessment != base || !slices.Equal(got.Witness, []int{7}) {
				t.Fatalf("reduced to %+v: %v", got, err)
			}
			got.Witness[0] = -2
			if path[0] != 7 {
				t.Fatalf("modified caller input: %v", path)
			}
		})
	}
}

func TestMinimizeRejectsUnattributedOriginal(t *testing.T) {
	for _, change := range []func(*verify.Assessment){
		func(a *verify.Assessment) { a.Subject = " " },
		func(a *verify.Assessment) { a.Protocol = "" },
		func(a *verify.Assessment) { a.Failure.Domain = "" },
		func(a *verify.Assessment) { a.Failure.Property = "\t" },
		func(a *verify.Assessment) { a.Outcome = verify.Passed },
	} {
		a := duplicateCharge()
		change(&a)
		probe := func(context.Context, []int) (verify.Assessment, error) { return a, nil }
		got, err := shrink.Sequence(context.Background(), []int{7}, probe, 3)
		if err == nil || got.Minimal || got.Calls != 1 {
			t.Fatalf("accepted %+v: %+v, %v", a, got, err)
		}
	}
}

func TestMinimizeConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name             string
		budget, cancelAt int
		calls            int
		flaky            bool
		wantErr          error
	}{
		{"no budget", 0, -1, 0, false, shrink.ErrBudget},
		{"before start", 3, 0, 0, false, context.Canceled},
		{"during candidate", 3, 2, 2, false, context.Canceled},
		{"before confirmation", 2, -1, 2, false, shrink.ErrBudget},
		{"during confirmation", 3, 3, 3, false, context.Canceled},
		{"unreproducible", 3, -1, 3, true, nil},
		{"confirmed", 3, -1, 3, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelAt == 0 {
				cancel()
			}
			calls := 0
			probe := func(_ context.Context, p []int) (verify.Assessment, error) {
				calls++
				if calls == tc.cancelAt {
					cancel()
				}
				a := duplicateCharge()
				if len(p) == 0 && calls == 3 && tc.flaky {
					a.Outcome, a.Failure = verify.Passed, verify.FailureID{}
				}
				return a, nil
			}
			got, err := shrink.Sequence(ctx, []int{7}, probe, tc.budget)
			confirmed := !tc.flaky && tc.wantErr == nil
			accepted := calls >= 2 && tc.cancelAt != 2
			if (err == nil) != confirmed || tc.wantErr != nil && !errors.Is(err, tc.wantErr) || got.Minimal != confirmed ||
				calls != tc.calls || got.Calls != calls || (len(got.Witness) == 0) != accepted {
				t.Fatalf("got %+v after %d probes: %v", got, calls, err)
			}
		})
	}
}
