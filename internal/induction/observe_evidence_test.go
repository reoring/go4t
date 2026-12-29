package induction

import (
	"testing"

	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func TestValidateObservationRejectsInconsistentEvidence(t *testing.T) {
	sys := &System{Target: "safe", Fields: []string{"open"}, Events: []string{"Start"}}
	pool := []engine.Candidate{{ID: "ready", Function: "ready"}}
	limits := Limits{Pairs: 8, States: 2}
	for _, tc := range []struct {
		name   string
		change func(*engine.Observation)
	}{
		{"missing candidate", func(o *engine.Observation) { o.Kept = nil }},
		{"repeated candidate", func(o *engine.Observation) { o.Kept = []string{"ready", "ready"} }},
		{"wrong removal", func(o *engine.Observation) {
			o.Kept = nil
			o.Dropped = []engine.Removal{{ID: "ready", Round: 1, Reason: "not preserved", Witness: o.Witness}}
		}},
		{"helper instead of safety", func(o *engine.Observation) { o.Witness.Failed = "ready" }},
		{"wrong state field", func(o *engine.Observation) { o.Witness.Before = engine.State{"Open": false} }},
		{"wrong step event", func(o *engine.Observation) { o.Witness.Event = "EventStart" }},
		{"missing search", func(o *engine.Observation) { o.Reachability = nil }},
		{"no safety failure", func(o *engine.Observation) { o.Witness = nil }},
		{"unknown trace event", func(o *engine.Observation) { o.Reachability.Events = []string{"Stop"} }},
		{"empty noninitial path", func(o *engine.Observation) { o.Reachability.Events = nil }},
		{"too many states", func(o *engine.Observation) { o.Reachability.Checked++ }},
		{"too many pairs", func(o *engine.Observation) { o.Pairs = limits.Pairs + 1 }},
		{"incomplete fixed point", func(o *engine.Observation) { o.Pairs, o.Witness, o.Reachability = 1, nil, nil }},
		{"proof as search", func(o *engine.Observation) { o.Reachability.Verdict = verify.Proved }},
	} {
		w := &engine.StepWitness{Before: engine.State{"open": false}, Event: "Start", After: engine.State{"open": true}, Failed: "safe"}
		o := engine.Observation{
			Selection:    engine.Selection{Kept: []string{"ready"}, Rounds: 1, Pairs: 2, Witness: w},
			Reachability: &verify.Report{Verdict: verify.Counterexample, Checked: 2, Events: []string{"Start"}},
		}
		tc.change(&o)
		if err := validateObservation(sys, pool, limits, o, true); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}
