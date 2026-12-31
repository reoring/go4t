package reach

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func vacuityFixture(t *testing.T) (*Plan[int], temporal.Model[int], Domain[int], func(int) bool) {
	t.Helper()
	safe := func(s int) bool { return s != 2 }
	p, err := NewPlan("guarded",
		Site[int]{Name: "invariant", Kind: Always, When: func(s int) bool { return s != 0 }, Check: safe},
		Site[int]{Name: "change", Kind: Occurs, Event: "Advance"},
		Site[int]{Name: "absent", Kind: Unreachable, When: func(s int) bool { return s == 2 }})
	if err != nil {
		t.Fatal(err)
	}
	m := temporal.Model[int]{
		Names:   []string{"Advance", "Disabled"},
		Allowed: func(_ int, i int) bool { return i == 0 },
		Taken:   func(s, i, next int) bool { return next != s },
		Step: func(s, i int) int {
			if i != 0 {
				t.Fatal("stepped disallowed cell")
			}
			return max(1, s)
		},
	}
	return p, m, Domain[int]{Size: 3, At: func(i int) int { return i }}, safe
}

func TestVacuityGuardAndCredit(t *testing.T) {
	p, m, domain, safe := vacuityFixture(t)
	ctx, limits := context.Background(), verify.Limits{Depth: -1}
	base := Search(ctx, p, m, limits)
	r := AnalyzeVacuity(ctx, p, m, domain, safe, limits, true)
	if !r.Success() || !reflect.DeepEqual(r.Reach, base) || r.Safety.Status != Satisfied || r.Safety.Hits != 2 ||
		r.Domain.Class != Nontrivial || r.Domain.Checked != 3 || r.Domain.Hits != 2 {
		t.Fatalf("unreachable state ignored or original plan changed: %+v", r)
	}
	// 0->1 changed to 0->2 preserves cardinality but not membership. The
	// two edits from unreachable state 2 are not reached differences.
	s := r.Sensitivity
	if s == nil || s.Edits != 6 || s.ReachedDifference != 4 || s.ChangedReachSet != 3 || s.SafeSatisfied != 4 || s.SafeViolated != 2 ||
		s.Sites["invariant"] != (SiteSensitivity{Active: 5, Hit: 4, Vacuous: 1, Violated: 2}) ||
		s.Sites["change"] != (SiteSensitivity{Active: 6, Hit: 5, Violated: 1}) {
		t.Fatalf("guard, credit and safety must be independent: %+v", s)
	}
	m.Enabled = func(s, i int) bool { return s == 0 && i == 0 }
	r = AnalyzeVacuity(ctx, p, m, domain, safe, limits, true)
	if r.Traversal != verify.Unknown || r.Reason != "reach enabled/taken disagreement" || r.Sensitivity.Edits != 0 || !r.Reach.Success() || r.Success() {
		t.Fatalf("credited inconsistent mutated edge: %+v", r)
	}
}

func TestVacuityBounds(t *testing.T) {
	p, m, domain, safe := vacuityFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		states    int
		base      verify.Verdict
		completed int
	}{{1, verify.Bounded, 0}, {2, verify.Exhaustive, 3}} {
		r := AnalyzeVacuity(ctx, p, m, domain, safe, verify.Limits{Depth: -1, States: tc.states}, true)
		if r.Traversal != verify.Bounded || r.Reach.Traversal != tc.base || r.Domain.Class != Nontrivial || r.Success() ||
			r.Sensitivity.Edits != tc.completed || r.Sensitivity.SafeSatisfied+r.Sensitivity.SafeViolated != tc.completed {
			t.Fatalf("state limit %d: %+v counts=%+v", tc.states, r, r.Sensitivity)
		}
	}
	limits := verify.Limits{Depth: -1}
	large := Domain[int]{Size: DomainLimit + 1, At: func(int) int { panic("expanded excessive product") }}
	r := AnalyzeVacuity(ctx, p, m, large, safe, limits, false)
	if r.Traversal != verify.Bounded || r.Domain.Class != "" || r.Domain.Checked != 0 || !r.Reach.Success() || r.Success() {
		t.Fatalf("claimed domain from reachable subset: %+v", r)
	}
	large = Domain[int]{Size: EditLimit + 2, At: domain.At}
	r = AnalyzeVacuity(ctx, p, m, large, safe, limits, true)
	if r.Traversal != verify.Bounded || r.Domain.Class != Nontrivial || r.Reason != ErrSensitivityLimit.Error() || r.Sensitivity.Edits != 0 {
		t.Fatalf("expanded oversized cell: %+v", r)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	r = AnalyzeVacuity(canceled, p, m, domain, safe, limits, true)
	if r.Traversal != verify.Bounded || r.Domain.Class != "" || r.Sensitivity.Edits != 0 || r.Success() {
		t.Fatalf("credited canceled analysis: %+v", r)
	}
}

func TestVacuityInvalidDomain(t *testing.T) {
	p, m, d, safe := vacuityFixture(t)
	for _, domain := range []Domain[int]{
		{}, {Size: 2, At: func(int) int { return 0 }}, {Size: 1, At: func(int) int { return 1 }}, {Size: 1, At: d.At},
	} {
		r := AnalyzeVacuity(context.Background(), p, m, domain, safe, verify.Limits{Depth: -1}, true)
		if r.Traversal != verify.Unsupported || r.Domain.Class != "" || r.Reason == "" || r.Success() {
			t.Fatalf("accepted incomplete or repeated domain: %+v", r)
		}
	}
}

func TestVacuitySingletonRejectsEscapingTransition(t *testing.T) {
	m := temporal.Model[int]{Names: []string{"escape"}, Step: func(int, int) int { return 1 }}
	d := Domain[int]{Size: 1, At: func(int) int { return 0 }}
	if err := VisitEdits(context.Background(), m, d, func(DestinationEdit[int], temporal.Model[int]) error {
		t.Fatal("singleton has no legal alternative")
		return nil
	}); err == nil {
		t.Fatal("invalid singleton step treated as a closed table")
	}
}

func TestVacuityIndependentMonitor(t *testing.T) {
	const waiting, approved, live = 0, 1, 2
	table := [3][2]int{{approved, waiting}, {approved, live}, {live, live}}
	m := temporal.Model[int]{Names: []string{"Approve", "Publish"}, Step: func(s, i int) int { return table[s][i] }}
	domain := Domain[int]{Size: len(table), At: func(i int) int { return i }}
	seen := make(map[DestinationEdit[int]]bool)
	failures := 0
	err := VisitEdits(context.Background(), m, domain, func(edit DestinationEdit[int], mutant temporal.Model[int]) error {
		if seen[edit] || edit.Before == edit.After || edit.Before != table[edit.From][edit.Event] {
			t.Fatalf("invalid edit %+v", edit)
		}
		seen[edit] = true
		for from, row := range table {
			for event, want := range row {
				if from == edit.From && event == edit.Event {
					want = edit.After
				}
				if mutant.Step(from, event) != want {
					t.Fatalf("changed wrong cell for %+v", edit)
				}
			}
		}
		// Monitor approval before entry independently of the state implication.
		type product struct {
			state        int
			granted, bad bool
		}
		r := explore.Search(product{state: mutant.Initial}, []int{0, 1}, func(p product, e int) product {
			after := mutant.Step(p.state, e)
			bad := p.state != live && after == live && !p.granted
			grant := p.state == waiting && e == 0 && after == approved
			return product{after, grant || p.granted && after != waiting, bad}
		}, func(p product) bool { return !p.bad }, verify.Limits{Depth: -1, States: 7})
		switch r.Verdict {
		case verify.Counterexample:
			failures++
		case verify.Exhaustive:
		default:
			t.Fatalf("incomplete history check: %+v", r)
		}
		return nil
	})
	if err != nil || len(seen) != 12 || failures != 3 {
		t.Fatalf("edits=%d history failures=%d: %v", len(seen), failures, err)
	}
	stop := errors.New("monitor stopped")
	calls := 0
	err = VisitEdits(context.Background(), m, domain, func(DestinationEdit[int], temporal.Model[int]) error {
		calls++
		return stop
	})
	if err != stop || calls != 1 {
		t.Fatalf("visitor failure lost: calls=%d err=%v", calls, err)
	}
}
