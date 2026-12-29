package induction

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
)

func compositionSwitch() Model[bool, int] {
	return Model[bool, int]{
		Initial:    func() bool { return false },
		Step:       func(s bool, e int) bool { return e == 7 },
		Safe:       func(bool) bool { return true },
		Target:     "consistent",
		Events:     []int{9, 7},
		EventNames: []string{"Reset", "Set"},
		Describe:   func(s bool) State { return State{"on": s} },
	}
}

func TestTraceCompositionEdgesAtStateLimit(t *testing.T) {
	m := compositionSwitch()
	// Both outgoing edges from Set fail. Reset comes first and returns to
	// initial, which must not mask this edge or consume a third state.
	r, failed, w := TraceComposition(m, "allowed", func(s bool, e int) bool { return !s }, 2)
	if r.Verdict != verify.Counterexample || r.Checked != 2 || !slices.Equal(r.Events, []string{"Set", "Reset"}) ||
		failed != "allowed" || w == nil || w.Failed != failed || w.Event != "Reset" || !w.Before["on"] || w.After["on"] {
		t.Fatalf("missed first returning edge: %+v, %q, %+v", r, failed, w)
	}
	r, failed, w = TraceComposition(m, "allowed", func(bool, int) bool { return false }, 1)
	if r.Verdict != verify.Counterexample || r.Checked != 1 || !slices.Equal(r.Events, []string{"Reset"}) || failed != "allowed" || w == nil {
		t.Fatalf("missed self-loop: %+v, %q, %+v", r, failed, w)
	}
}

func TestTraceCompositionTargetPrecedence(t *testing.T) {
	m := compositionSwitch()
	m.Safe = func(s bool) bool { return !s }
	r, failed, w := TraceComposition(m, "allowed", func(s bool, e int) bool { return e != 7 }, 2)
	if r.Verdict != verify.Counterexample || !slices.Equal(r.Events, []string{"Set"}) || failed != m.Target || w == nil || w.Failed != m.Target {
		t.Fatalf("expected target failure: %+v, %q, %+v", r, failed, w)
	}
	m.Initial = func() bool { return true }
	r, failed, w = TraceComposition(m, "allowed", func(bool, int) bool {
		t.Fatal("initial state has no incoming edge")
		return false
	}, 1)
	if r.Verdict != verify.Counterexample || r.Checked != 1 || r.Events == nil || len(r.Events) != 0 || failed != m.Target || w != nil {
		t.Fatalf("invalid initial trace: %+v, %q, %+v", r, failed, w)
	}
}

func TestTraceCompositionNoFalsePath(t *testing.T) {
	m := compositionSwitch()
	m.Predicates = []func(bool) bool{func(bool) bool { return false }}
	for i, want := range []verify.Verdict{verify.Bounded, verify.Exhaustive} {
		states := i + 1
		r, failed, w := TraceComposition(m, "", nil, states)
		if r.Verdict != want || r.Checked != uint64(states) || r.Events != nil || failed != "" || w != nil {
			t.Fatalf("limit %d: %+v, %q, %+v", states, r, failed, w)
		}
	}
}

func TestTraceCompositionRejectsReplayDisagreement(t *testing.T) {
	m := compositionSwitch()
	// Break purity after Set, Reset fails. Replay now fails on Set itself.
	violated := false
	effect := func(s bool, e int) bool {
		violated = violated || s
		return !violated
	}
	r, failed, w := TraceComposition(m, "allowed", effect, 2)
	if r.Verdict != verify.Unknown || r.Events != nil || failed != "" || w != nil {
		t.Fatalf("accepted a different violating prefix: %+v, %q, %+v", r, failed, w)
	}
}
