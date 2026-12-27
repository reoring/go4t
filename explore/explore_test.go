package explore_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
)

func TestShortestTieInDeclarationOrder(t *testing.T) {
	// Following the first edge takes at least three steps. Of the two-step
	// failures, 3,3 precedes both 3,2 and 2,3 in the given alphabet.
	r := explore.Search(0, []int{1, 3, 2}, func(s, e int) int { return s + e },
		func(s int) bool { return s < 5 }, verify.Limits{Depth: -1})
	if r.Verdict != verify.Counterexample || r.Checked != 6 || !slices.Equal(r.Events, []string{"3", "3"}) {
		t.Fatalf("wrong first failure: %+v", r)
	}
}

type event int

const (
	publish event = iota
	revoke
	stage
	grant
)

func (e event) String() string {
	return [...]string{"Publish", "Revoke", "Stage", "Grant"}[e]
}

type release struct{ granted, staged, published bool }

func staleApproval(s release, e event) release {
	switch e {
	case grant:
		s.granted = true
	case stage:
		s.staged = s.granted
	case revoke:
		s.granted, s.published = false, false
	case publish:
		s.published = s.staged // bug: the grant may have been revoked since staging
	}
	return s
}

func TestStaleApprovalWitnessAndReplay(t *testing.T) {
	events := []event{publish, revoke, stage, grant}
	safe := func(s release) bool { return !s.published || s.granted }
	want := []string{"Grant", "Stage", "Revoke", "Publish"}
	r := explore.Search(release{}, events, staleApproval, safe, verify.Limits{Depth: 4, States: 6})
	if r.Verdict != verify.Counterexample || r.Checked != 6 || !slices.Equal(r.Events, want) {
		t.Fatalf("wrong release witness: %+v", r)
	}
	replayed := explore.Replay(release{}, events, staleApproval, safe, append(r.Events, "Grant"))
	if replayed.Verdict != verify.Counterexample || replayed.Checked != 5 || !slices.Equal(replayed.Events, want) {
		t.Fatalf("missed violating prefix before grant was restored: %+v", replayed)
	}
	recheck := func(s release, e event) release {
		if e == publish && !s.granted {
			return s
		}
		return staleApproval(s, e)
	}
	fixed := explore.Replay(release{}, events, recheck, safe, r.Events)
	if fixed.Verdict != verify.Tested || fixed.Checked != 4 {
		t.Fatalf("replaying against the fix: %+v", fixed)
	}
}

func TestInitialState(t *testing.T) {
	step := func(s, e int) int {
		t.Fatal("unexpected transition")
		return s
	}
	safe := func(s int) bool { return s == 0 }
	events := []int{1}
	for _, r := range []verify.Report{
		explore.Search(1, events, step, safe, verify.Limits{}),
		explore.Replay(1, events, step, safe, nil),
	} {
		if r.Verdict != verify.Counterexample || r.Checked != 1 || len(r.Events) != 0 {
			t.Errorf("wrong initial witness: %+v", r)
		}
	}
	if r := explore.Search(0, events, step, safe, verify.Limits{}); r.Verdict != verify.Bounded || r.Checked != 1 {
		t.Errorf("unexpanded root: %+v", r)
	}
	if r := explore.Search(0, nil, step, safe, verify.Limits{}); r.Verdict != verify.Exhaustive || r.Checked != 1 {
		t.Errorf("empty alphabet: %+v", r)
	}
	if r := explore.Replay(0, events, step, safe, nil); r.Verdict != verify.Tested || r.Checked != 1 {
		t.Errorf("safe empty replay: %+v", r)
	}
}

func TestCycleAndFrontierCuts(t *testing.T) {
	step := func(s, e int) int { return (s + e) % 3 }
	safe := func(int) bool { return true }
	for _, tc := range []struct {
		limits  verify.Limits
		verdict verify.Verdict
		checked uint64
	}{
		{verify.Limits{Depth: -1}, verify.Exhaustive, 3},
		{verify.Limits{Depth: -1, States: 3}, verify.Exhaustive, 3},
		{verify.Limits{Depth: -1, States: 2}, verify.Bounded, 2},
		{verify.Limits{Depth: 1}, verify.Bounded, 2},
	} {
		r := explore.Search(0, []int{0, 1}, step, safe, tc.limits)
		if r.Verdict != tc.verdict || r.Checked != tc.checked {
			t.Errorf("limits %+v: got %+v", tc.limits, r)
		}
	}
}

func TestTimeoutDuringTransition(t *testing.T) {
	// Even if the final edge is a self-loop, do not claim timely exhaustion.
	step := func(s, e int) int {
		time.Sleep(2 * time.Millisecond)
		return s
	}
	r := explore.Search(0, []int{0}, step, func(int) bool { return true },
		verify.Limits{Depth: -1, Timeout: time.Millisecond})
	if r.Verdict != verify.Bounded || r.Checked != 1 || r.Reason != "timeout" {
		t.Fatalf("timeout: %+v", r)
	}
}

func TestReplayRejectsUnresolvedNames(t *testing.T) {
	for _, name := range []string{"missing", "1"} {
		r := explore.Replay(0, []any{1, "1"}, func(s int, e any) int { return s + 1 },
			func(s int) bool { return s == 0 }, []string{name})
		if r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Errorf("resolved %q to a spurious transition: %+v", name, r)
		}
	}
}

func TestUnsafeStateKinds(t *testing.T) {
	rejectState(t, struct{ X [1]*int }{})
	rejectState(t, struct{ X any }{[]int{1}})
	rejectState(t, math.NaN())
	rejectState(t, make(chan int))
}

func rejectState[S comparable](t *testing.T, state S) {
	t.Helper()
	step := func(s S, e int) S { return s }
	safe := func(S) bool { return true }
	for _, r := range []verify.Report{
		explore.Search(state, []int{1}, step, safe, verify.Limits{Depth: 1}),
		explore.Replay(state, []int{1}, step, safe, []string{"1"}),
	} {
		if r.Verdict != verify.Unsupported || r.Checked != 0 {
			t.Errorf("unsafe state %T was checked: %+v", state, r)
		}
	}
}

func BenchmarkSearchRing(b *testing.B) {
	events := []int{-1, 1}
	step := func(s, e int) int { return (s + e) & 1023 }
	safe := func(int) bool { return true }
	b.ReportAllocs()
	for range b.N {
		r := explore.Search(0, events, step, safe, verify.Limits{Depth: -1})
		if r.Verdict != verify.Exhaustive || r.Checked != 1024 {
			b.Fatalf("ring search: %+v", r)
		}
	}
}
