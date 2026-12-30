package abstraction

import (
	"context"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// Choose between two rings. A has a continuously enabled exit. In B the
// only step at odd positions is an uncredited exit attempt (not a refusal).
// Each quotient cycle is half the concrete period.
func progressRings() Model[int] {
	return Model[int]{Events: []string{"Tick", "ExitA", "ExitB", "StartA", "StartB"},
		Allowed: func(s, e int) bool {
			switch {
			case s == 0:
				return e >= 3
			case s == 1:
				return false
			case s < 4:
				return e == 0 || e == 1
			default:
				return e == 2 || e == 0 && s%2 == 0
			}
		},
		Step: func(s, e int) int {
			switch {
			case s == 0:
				return 2 * (e - 2)
			case s >= 4 && (e == 0 || s%2 == 1):
				return 4 + (s+1)%4
			case e == 0:
				return s ^ 1
			default:
				return 1
			}
		},
		Label:  func(s int) StateLabel { return StateLabel{Trigger: s == 0, Goal: s == 1} },
		Output: func(s, e, next int) TransitionOutput { return TransitionOutput{Taken: e != 2 || s%2 == 0} },
	}
}

func TestProgressRestoresFairnessEvidence(t *testing.T) {
	ctx := context.Background()
	m := progressRings()
	plan := Plan{Progress: "Cleanup", Fairness: temporal.Fairness{Weak: []string{"ExitA"}, Strong: []string{"ExitB"}}}
	checked := liftChecked(t, m, plan)
	opts := temporal.Options{Depth: -1, Suggest: true, Candidates: []string{"ExitA", "ExitB"}, Fairness: temporal.Fairness{Weak: []string{"Tick"}}}
	limits := Limits{Depth: -1}
	r := CheckProgress(ctx, m, checked, opts, limits)
	s := r.Suggestion
	if r.Verdict != verify.Counterexample || r.Witness == nil || s == nil || s.Verdict != verify.Exhaustive || !s.Minimal || len(s.Weakened) != 2 ||
		!slices.Equal(s.Fairness.Weak, plan.Fairness.Weak) || !slices.Equal(s.Fairness.Strong, plan.Fairness.Strong) {
		t.Fatalf("wrong verdict or suggestion: %+v suggestion=%+v", r, s)
	}
	a, b := s.Weakened[0], s.Weakened[1]
	if a.Action != "ExitA" || a.To != "none" || !slices.Equal(a.Witness.Loop, []string{"Tick", "Tick"}) ||
		!slices.Equal(a.Witness.Analysis, []temporal.Analysis{{Action: "Tick", Enabled: "continuous", Taken: 2}, {Action: "ExitA", Enabled: "continuous"}, {Action: "ExitB", Enabled: "never"}}) {
		t.Fatalf("lost weak-to-none evidence: %+v", a)
	}
	if b.Action != "ExitB" || b.To != "weak" || len(b.Witness.Loop) != 4 ||
		!slices.Equal(b.Witness.Analysis, []temporal.Analysis{{Action: "Tick", Enabled: "intermittent", Taken: 2}, {Action: "ExitA", Enabled: "never"}, {Action: "ExitB", Enabled: "intermittent"}}) {
		t.Fatalf("credited a missed ExitB or lost the applied noncandidate: %+v", b)
	}
	for _, w := range []*temporal.Witness{r.Witness, &a.Witness, &b.Witness} {
		limits.LiftSteps += len(w.Prefix) + len(w.Loop)
	}
	limits.LiftSteps--
	if cut := CheckProgress(ctx, m, checked, opts, limits); cut.Verdict != verify.Bounded || cut.Witness != nil || cut.Suggestion != nil {
		t.Fatalf("escaped aggregate evidence bound: %+v", cut)
	}
	limits.LiftSteps = 0
	opts.Fairness = plan.Fairness
	if strong := CheckProgress(ctx, m, checked, opts, limits); strong.Verdict != verify.Exhaustive || strong.Witness != nil || strong.Suggestion == nil || len(strong.Suggestion.Weakened) != 2 {
		t.Fatalf("replayed weakenings at the main strength: %+v", strong)
	}
	// With ExitB unavailable as an assumption, B survives even maximum
	// candidate fairness. ExitB is still tracked by the main query.
	opts.Candidates = []string{"ExitA"}
	impossible := CheckProgress(ctx, m, checked, opts, limits)
	if impossible.Verdict != verify.Exhaustive || impossible.Suggestion == nil || impossible.Suggestion.Impossible == nil {
		t.Fatalf("missing obstruction: %+v", impossible)
	}
	w := impossible.Suggestion.Impossible
	if len(w.Loop) != 4 || w.PendingFrom != 0 || !slices.Equal(w.Analysis, []temporal.Analysis{{Action: "ExitA", Enabled: "never"}, {Action: "ExitB", Enabled: "intermittent"}}) {
		t.Fatalf("impossible witness was not concretely replayed: %+v", w)
	}
}

func TestProgressSharedObstruction(t *testing.T) {
	// Synthesis may reuse the primary quotient witness. The two replay
	// obligations must each start from the original (one-tick) lasso.
	m := Model[int]{Events: []string{"Tick"},
		Step:  func(s, e int) int { return 1 - s },
		Label: func(s int) StateLabel { return StateLabel{Trigger: true} },
	}
	checked := liftChecked(t, m, Plan{Progress: "Finish"})
	opts := temporal.Options{Depth: -1, Suggest: true, Candidates: m.Events}
	limits := Limits{Depth: -1, LiftSteps: 4}
	r := CheckProgress(context.Background(), m, checked, opts, limits)
	if r.Verdict != verify.Counterexample || r.Suggestion == nil || r.Suggestion.Verdict != verify.Counterexample {
		t.Fatalf("missing shared obstruction: %+v", r)
	}
	for _, w := range []*temporal.Witness{r.Witness, r.Suggestion.Impossible} {
		if w == nil || len(w.Prefix) != 0 || len(w.Loop) != 2 || !slices.Equal(w.Analysis, []temporal.Analysis{{Action: "Tick", Enabled: "continuous", Taken: 2}}) {
			t.Fatalf("wrong period or default credit: %+v", w)
		}
	}
}

func TestProgressRequiresOriginalBinding(t *testing.T) {
	ctx := context.Background()
	m := progressRings()
	limits := Limits{Depth: -1}
	opts := temporal.Options{Depth: -1, Fairness: temporal.Fairness{Strong: []string{"ExitA", "ExitB"}}}
	checked := liftChecked(t, m, Plan{Progress: "Cleanup"})
	if r := CheckProgress(ctx, m, checked, opts, limits); r.Verdict != verify.Exhaustive {
		t.Fatalf("unexpected original result: %+v", r)
	}
	plain := m
	plain.Label = func(s int) StateLabel { return StateLabel{} }
	plain.Output = nil
	if r := CheckProgress(ctx, plain, liftChecked(t, plain, Plan{}), opts, limits); r.Verdict != verify.Unsupported {
		t.Fatalf("accepted a plan without progress: %+v", r)
	}
	// Only one hidden, nonrepresentative state differs. Checking just the
	// quotient or replaying just the reported violations would miss it.
	changed := m
	changed.Step = func(s, e int) int {
		if s == 3 && e == 1 {
			return s
		}
		return m.Step(s, e)
	}
	credit := m
	credit.Output = func(s, e, next int) TransitionOutput {
		if s == 7 && e == 2 {
			return TransitionOutput{Taken: true}
		}
		return m.Output(s, e, next)
	}
	for _, other := range []Model[int]{changed, credit} {
		if r := CheckProgress(ctx, other, checked, opts, limits); r.Verdict != verify.Unsupported || r.Witness != nil {
			t.Fatalf("accepted a mismatched source: %+v", r)
		}
		if r := Lift(ctx, other, checked, temporal.Lasso{Prefix: []string{"StartA"}, Loop: []string{"Tick"}}, limits); r.Verdict != verify.Unsupported || r.Witness != nil {
			t.Fatalf("lifted under a mismatched source: %+v", r)
		}
	}
	limits.States = 7
	if r := CheckProgress(ctx, m, checked, opts, limits); r.Verdict != verify.Bounded || r.Witness != nil {
		t.Fatalf("ignored concrete validation bound: %+v", r)
	}
	limits.States = 0
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if r := CheckProgress(ctx, m, checked, opts, limits); r.Verdict != verify.Bounded || r.Witness != nil {
		t.Fatalf("accepted canceled search: %+v", r)
	}
}
