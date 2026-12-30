package abstraction

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func liftChecked(t *testing.T, m Model[int], plan Plan) *CheckedModel {
	t.Helper()
	r := Build(context.Background(), m, plan, Limits{Depth: -1})
	if r.Verdict != verify.Exhaustive || r.Checked == nil {
		t.Fatalf("cannot build fixture: %+v", r)
	}
	return r.Checked
}

func TestLiftFleetingTriggerAndChangedPeriod(t *testing.T) {
	// The one-tick class loop starts at 12, but 12 -> 13 -> 14 -> 13.
	// The trigger at 11 must not move with either loop boundary.
	ctx := context.Background()
	m := Model[int]{Initial: 10, Events: []string{"Tick"},
		Step: func(s, e int) int {
			if s == 14 {
				return 13
			}
			return s + 1
		},
		Label:  func(s int) StateLabel { return StateLabel{Trigger: s == 11} },
		Output: func(s, e, next int) TransitionOutput { return TransitionOutput{Taken: s >= 12} },
	}
	checked := liftChecked(t, m, Plan{Progress: "Finish", Candidates: m.Events})
	opts := temporal.Options{Depth: -1, Fairness: temporal.Fairness{Strong: m.Events}}
	limits := Limits{Depth: -1, LiftSteps: 5}
	abstract := temporal.Lasso{Prefix: []string{"Tick", "Tick"}, PendingFrom: 1, Loop: m.Events}
	check := func(w *temporal.Witness) {
		t.Helper()
		if w == nil || w.Kind != "LIVELOCK" || w.PendingFrom != 1 || !slices.Equal(w.Prefix, []string{"Tick", "Tick", "Tick"}) ||
			!slices.Equal(w.Loop, []string{"Tick", "Tick"}) || !slices.Equal(w.Analysis, []temporal.Analysis{{Action: "Tick", Enabled: "continuous", Taken: 2}}) {
			t.Fatalf("wrong concrete counterexample: %+v", w)
		}
	}
	r := CheckProgress(ctx, m, checked, opts, limits)
	if r.Verdict != verify.Counterexample || r.Checked != 3 || r.Transitions != 3 {
		t.Fatalf("wrong quotient search: %+v", r)
	}
	check(r.Witness)
	lift := Lift(ctx, m, checked, abstract, limits)
	if lift.Verdict != verify.Counterexample {
		t.Fatalf("lift: %+v", lift)
	}
	check(lift.Witness)
	limits.LiftSteps--
	if cut := Lift(ctx, m, checked, abstract, limits); cut.Verdict != verify.Bounded || cut.Witness != nil {
		t.Fatalf("restored five steps under a four-step budget: %+v", cut)
	}
	limits.LiftSteps++
	opts.Replay = &abstract
	if rr := CheckProgress(ctx, m, checked, opts, limits); rr.Verdict != verify.Tested || rr.Witness != nil {
		t.Fatalf("silently repaired an open concrete replay: %+v", rr)
	}
	opts.Replay = &lift.Witness.Lasso
	if rr := CheckProgress(ctx, m, checked, opts, limits); rr.Verdict != verify.Counterexample || rr.Checked != 0 || rr.Transitions != 0 {
		t.Fatalf("concrete replay: %+v", rr)
	}
	for _, index := range []int{-1, 0, 2, 3} {
		bad := abstract
		bad.PendingFrom = index
		if got := Lift(ctx, m, checked, bad, limits); got.Witness != nil || got.Verdict == verify.Counterexample {
			t.Fatalf("accepted pending offset %d: %+v", index, got)
		}
	}
}

func TestLiftRefusalAndUncreditedStutter(t *testing.T) {
	ctx := context.Background()
	for _, terminal := range []bool{false, true} {
		m := Model[int]{Events: []string{"Refused", "Miss"},
			Allowed: func(s, e int) bool { return !terminal && e == 1 },
			Step: func(s, e int) int {
				if terminal || e == 0 {
					t.Fatal("stepped a refused event")
				}
				return s
			},
			Label:  func(s int) StateLabel { return StateLabel{Trigger: true, Enabled: []bool{false, false}} },
			Output: func(s, e, next int) TransitionOutput { return TransitionOutput{} },
		}
		checked := liftChecked(t, m, Plan{Progress: "Finish"})
		opts := temporal.Options{Depth: -1, Fairness: temporal.Fairness{Strong: m.Events}}
		limits := Limits{Depth: -1, LiftSteps: 1}
		r := CheckProgress(ctx, m, checked, opts, limits)
		kind, event, invalid := "LIVELOCK", "Miss", temporal.Terminal
		if terminal {
			kind, event, invalid = "DEADLOCK", temporal.Terminal, "Miss"
		}
		w := r.Witness
		if r.Verdict != verify.Counterexample || r.Transitions != 1 || w == nil || w.Kind != kind || !slices.Equal(w.Loop, []string{event}) ||
			!slices.Equal(w.Analysis, []temporal.Analysis{{Action: "Refused", Enabled: "never"}, {Action: "Miss", Enabled: "never"}}) {
			t.Fatalf("terminal=%t: %+v witness=%+v", terminal, r, w)
		}
		for _, loop := range [][]string{{"Refused"}, {invalid}, {temporal.Terminal, "Miss"}, {"Unknown"}} {
			if got := Lift(ctx, m, checked, temporal.Lasso{Loop: loop}, limits); got.Witness != nil || got.Verdict == verify.Counterexample {
				t.Fatalf("accepted loop %v: %+v", loop, got)
			}
		}
	}
}
