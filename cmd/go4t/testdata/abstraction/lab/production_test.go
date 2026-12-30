package lab

import (
	"context"
	"slices"
	"testing"

	mirror "go4trun/refinement"

	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
	"github.com/reoring/go4t/verify/temporal"
)

// Use exactly the old experiment's observation alphabet. Production has no
// access to the old class map, proof DAG, signatures or oracle implementations.
func productionModel(s Source, progress bool) a.Model[int] {
	return a.Model[int]{Events: s.Events,
		Allowed: func(i, e int) bool { return s.Step(i, e).To >= 0 },
		Step:    func(i, e int) int { return s.Step(i, e).To },
		Label: func(i int) a.StateLabel {
			x := s.Label(i)
			l := a.StateLabel{Safety: []bool{x.Safe}, Trigger: x.Trigger, Goal: x.Goal}
			if x.Observation != "" {
				l.Observation = c.Fields{"boundary": x.Observation}
			}
			if progress {
				l.Enabled = make([]bool, len(s.Events))
				for e := range l.Enabled {
					l.Enabled[e] = x.Enabled&(1<<e) != 0
				}
			}
			return l
		},
		Output: func(i, e, _ int) a.TransitionOutput {
			x := s.Step(i, e)
			out := a.TransitionOutput{Taken: x.Taken}
			if x.Output != "" {
				out.Marks = []c.Mark{{Kind: c.Effect, Name: "trace", Value: x.Output}}
			}
			return out
		},
	}
}

func productionCompare(t *testing.T, s Source, progress bool, n int) *a.CheckedModel {
	t.Helper()
	p := a.Plan{Invariants: []string{"label"}}
	if progress {
		p.Progress = "Cleanup"
	}
	m := productionModel(s, progress)
	got := a.Build(context.Background(), m, p, a.Limits{Depth: -1})
	if got.Verdict != verify.Exhaustive || got.Checked == nil || got.Artifact == nil {
		t.Fatalf("production: %+v", got)
	}
	q := got.Artifact.Quotient
	want := refine(s.Graph())
	if len(q.Rows) != n || !slices.Equal(got.Artifact.Certificate.ClassOf, want.Class) || !slices.Equal(q.Events, s.Events) {
		t.Fatalf("partition divergence: %+v vs %d expected classes", got.Counts, n)
	}
	for i, k := range want.Class {
		row := q.Rows[k]
		if !row.Label.Equal(m.Label(i)) {
			t.Fatalf("state %d changed label", i)
		}
		for e := range s.Events {
			edge, ok := row.Edge(e)
			x := s.Step(i, e)
			if ok != (x.To >= 0) || ok && (edge.To != want.Class[x.To] || !edge.TransitionOutput.Equal(m.Output(i, e, x.To))) {
				t.Fatalf("edge %d/%s differs from original", i, s.Events[e])
			}
		}
	}
	if err := checkPairs(want.Q); err != nil {
		t.Fatal(err)
	}
	t.Logf("production matched oracle: %+v", got.Counts)
	return got.Checked
}

func TestProductionQuotients(t *testing.T) {
	for i, want := range []int{9, 10} {
		s, _ := worker(i == 1)
		productionCompare(t, s, false, want)
	}
	for i := range 3 {
		s, states := release(i)
		checked := productionCompare(t, s, false, 7+i)
		report := a.DiagnoseProjection(context.Background(), productionModel(s, false), checked, func(id int) mirror.Release {
			return mirror.Project(states[id], mirror.FaultCorrect)
		}, a.Limits{Depth: -1})
		if i == 0 && report.Verdict != verify.Exhaustive || i > 0 && (report.Verdict != verify.Counterexample || report.Difference == nil || len(report.Difference.Events) != 2) {
			t.Fatalf("unexpected previous projection diagnostic: %+v", report)
		}
		if i > 0 {
			t.Logf("old Release projection merged %v and %v; separator %v", report.Left, report.Right, report.Difference.Events)
		}
		if i == 1 {
			at := func(name string) int {
				state := 0
				for _, e := range []string{"Delete", "Pass", "Pass", name} {
					state = s.Step(state, slices.Index(s.Events, e)).To
				}
				return checked.Artifact().Certificate.ClassOf[state]
			}
			x := a.Distinguish(context.Background(), checked, at("ChangeUID"), at("ChangeVersion"), a.Limits{Depth: -1})
			if x.Verdict != verify.Counterexample || !slices.Equal(x.Events, []string{"RefreshUID", "Patch"}) {
				t.Fatalf("wrong future separator: %+v", x)
			}
		}
	}
	for i, tc := range profileContracts {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := finalizer(tc.mask)
			checked := productionCompare(t, s, tc.mask&Temporal != 0, []int{1, 156, 43, 43, 32, 260, 428}[i])
			if tc.mask == Temporal {
				productionFairness(t, s, checked)
			}
		})
	}
}

func productionFairness(t *testing.T, s Source, checked *a.CheckedModel) {
	// Vary only the fairness vectors over one frozen graph. Confirm every
	// returned witness against the original generated functions separately.
	detail := temporalSource(s.Graph())
	model := productionModel(detail, true)
	var confirmed int
	for code := range 81 {
		n := code
		var v temporalVector
		for i := range v {
			v[i], n = n%3, n/3
		}
		opts := v.options()
		want := temporalSearch(t, detail, opts)
		got := a.CheckProgress(context.Background(), model, checked, opts, a.Limits{Depth: -1})
		if got.Verdict != want.Verdict || got.Checked != 32 || got.Transitions != 480 {
			t.Fatalf("%v: %+v want %s", v, got, want.Verdict)
		}
		if want.Witness != nil {
			if got.Witness == nil {
				t.Fatal("lost counterexample")
			}
			opts.Replay = &got.Witness.Lasso
			if r := temporal.Check(temporalModel(s), opts); r.Verdict != verify.Counterexample {
				t.Fatalf("%v: failed concrete replay %+v", v, r)
			}
			confirmed++
		}
	}
	if confirmed != 73 {
		t.Fatalf("confirmed %d, expected 73", confirmed)
	}
	t.Logf("81/81 fairness vectors, %d original-model replays", confirmed)
}
