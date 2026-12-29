package induction

import (
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestReachReplaysOnlyTheExactSafetyPrefix(t *testing.T) {
	// The Go value prints as 7, not the constructor name. Search and replay
	// must both use the spelling attached to the original alphabet.
	m := Model[int, int]{
		Initial:    func() int { return 0 },
		Step:       func(s, e int) int { return s + e/7 },
		Safe:       func(s int) bool { return s < 2 },
		Target:     "withinLimit",
		Events:     []int{7},
		EventNames: []string{"Advance"},
		Width:      2,
		MakeState: func(bits []bool) int {
			n := 0
			for _, bit := range bits {
				n *= 2
				if bit {
					n++
				}
			}
			return n
		},
		Describe: func(s int) State { return State{"high": s&2 != 0, "low": s&1 != 0} },
	}
	selected := Select(m, 16)
	if selected.Witness == nil {
		t.Fatalf("expected a preservation failure: %+v", selected)
	}
	limits := verify.Limits{States: 3, Depth: -1}
	o := Reach(m, selected, limits)
	if r := o.Reachability; r == nil || r.Verdict != verify.Counterexample || !slices.Equal(r.Events, []string{"Advance", "Advance"}) {
		t.Fatalf("wrong executable path: %+v, problem %q", r, o.Problem)
	}
	cut := Reach(m, selected, verify.Limits{States: 2, Depth: -1})
	if r := cut.Reachability; cut.Bound == "" || r == nil || r.Verdict != verify.Bounded || r.Checked != 2 || r.Events != nil {
		t.Fatalf("expected an unconfirmed frontier, not a path: %+v, %+v", cut, r)
	}
	// Deliberately break purity after the first violation. Replay now also
	// fails, but one event earlier. It must not confirm the search evidence.
	violated := false
	m.Step = func(s, e int) int {
		if violated || s == 1 {
			violated = true
			return 2
		}
		return 1
	}
	if o := Reach(m, selected, limits); o.Problem == "" || o.Reachability != nil {
		t.Fatalf("accepted a different violating prefix: %+v", o)
	}
}
