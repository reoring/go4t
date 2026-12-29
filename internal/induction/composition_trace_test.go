package induction

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func TestCompositionTraceOriginalModel(t *testing.T) {
	// eventRemember collides with the exported constructor EventRemember.
	const source = `package memory

type State = {oldID: Bool, lost: Bool}
type Event = Forget | Remember
func initial() State { State(false, false) }
func step(s State, e Event) State { match e { Forget => s{lost: true} | Remember => s{oldID: true} } }
func consistent(s State) Bool { !s.lost || s.lost }
func fresh(s State) Bool { !s.oldID }
func eventRemember(s State, e Event) Bool { match e { Forget => true | Remember => !s.oldID } }
`
	sys, err := Load(map[string][]byte{"memory.gt": []byte(source)}, "consistent", nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	plan := compositionPlan{Effect: "eventRemember", Components: []component{
		{Name: "History", Owns: []string{"lost"}, Events: []string{"Forget"}, Guarantees: []string{"consistent"}},
		{Name: "Cache", Owns: []string{"oldID"}, Events: []string{"Remember"}, Guarantees: []string{"fresh"}},
	}}
	trace, err := traceComposition(context.Background(), sys, plan, Limits{States: 4, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	// fresh fails a step earlier than the actual effect, on the first Remember.
	want := engine.State{"oldID": true, "lost": false}
	w := trace.Witness
	if trace.Report.Verdict != verify.Counterexample || !slices.Equal(trace.Report.Events, []string{"Remember", "Remember"}) ||
		trace.Component != "Cache" || trace.Failed != plan.Effect || w == nil || w.Event != "Remember" || w.Failed != plan.Effect ||
		!maps.Equal(w.Before, want) || !maps.Equal(w.After, want) {
		t.Fatalf("wrong source trace: %+v, witness %+v", trace, w)
	}
}

func TestCompositionTraceEvidence(t *testing.T) {
	sys := &System{Target: "safe", Fields: []string{"open"}, Events: []string{"Start"}}
	plan := compositionPlan{Effect: "allowed", Components: []component{{Name: "Gate", Events: sys.Events}}}
	limits := Limits{States: 2}
	initial := compositionTrace{Report: verify.Report{Verdict: verify.Counterexample, Checked: 1}, Failed: "safe"}
	if err := validateCompositionTrace(sys, plan, limits, &initial); err != nil || initial.Report.Events == nil || initial.Component != "" {
		t.Fatalf("empty initial prefix was lost: %+v, %v", initial, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*compositionTrace)
	}{
		{"local failure", func(c *compositionTrace) { c.Failed, c.Witness.Failed = "helper", "helper" }},
		{"initial edge", func(c *compositionTrace) { c.Report.Events, c.Witness, c.Report.Checked = nil, nil, 1 }},
		{"Go event name", func(c *compositionTrace) { c.Report.Events[0] = "EventStart" }},
		{"Go field name", func(c *compositionTrace) { c.Witness.After = engine.State{"Open": true} }},
		{"wrong final event", func(c *compositionTrace) { c.Witness.Event = "Stop" }},
		{"wrong predicate", func(c *compositionTrace) { c.Witness.Failed = "safe" }},
		{"state budget", func(c *compositionTrace) { c.Report.Checked++ }},
		{"unconfirmed path", func(c *compositionTrace) { c.Report.Verdict = verify.Exhaustive }},
		{"missing transition", func(c *compositionTrace) { c.Witness = nil }},
	} {
		trace := compositionTrace{
			Report:  verify.Report{Verdict: verify.Counterexample, Checked: 2, Events: []string{"Start"}},
			Failed:  "allowed",
			Witness: &engine.StepWitness{Before: engine.State{"open": false}, Event: "Start", After: engine.State{"open": true}, Failed: "allowed"},
		}
		tc.change(&trace)
		if err := validateCompositionTrace(sys, plan, limits, &trace); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}
