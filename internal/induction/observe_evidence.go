package induction

import (
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

// Validate the completed selection against the exact caller-owned pool and
// alphabet. An empty or partial JSON result must never look like a fixed point.
func validateObservation(sys *System, pool []engine.Candidate, limits Limits, o engine.Observation, withReach bool) error {
	r := o.Reachability
	if o.Pairs > limits.Pairs || o.Rounds < 0 || o.Rounds > len(pool)+1 {
		return errors.New("invalid selection work counts")
	}
	if o.Problem != "" {
		if r != nil || o.Bound != "" {
			return errors.New("inconsistent failed observation")
		}
		return nil
	}
	if o.Bound != "" && r == nil {
		if o.Initial != nil || o.Witness != nil {
			return errors.New("incomplete selection reported a violation")
		}
		return nil
	}
	validState := func(state engine.State) bool {
		if len(state) != len(sys.Fields) {
			return false
		}
		for _, name := range sys.Fields {
			if _, ok := state[name]; !ok {
				return false
			}
		}
		return true
	}
	validStep := func(w *engine.StepWitness, failed string) bool {
		return w != nil && w.Failed == failed && slices.Contains(sys.Events, w.Event) && validState(w.Before) && validState(w.After)
	}
	if o.Initial != nil {
		if o.Witness != nil || !validState(o.Initial) || o.Rounds != 0 || o.Pairs != 0 {
			return errors.New("invalid initial-state witness")
		}
	} else if o.Rounds == 0 || o.Pairs == 0 {
		return errors.New("missing selection work")
	} else {
		// Each completed round charges the full Boolean product, even for
		// excluded predecessors. Divide rather than multiplying past uint64.
		complete, pairs := o.Rounds, o.Pairs
		if o.Witness != nil {
			if !validStep(o.Witness, sys.Target) || pairs < 2 {
				return errors.New("invalid safety preservation witness")
			}
			complete--
			pairs -= 2 // the last transition and its independent replay
		}
		if (pairs>>len(sys.Fields))/uint64(len(sys.Events)) < uint64(complete) {
			return errors.New("incomplete selection rounds")
		}
	}
	// Both lists are in pool order. Consume each ID exactly once, including
	// when every candidate was rejected or there were no candidates at all.
	kept, dropped := o.Kept, o.Dropped
	for _, c := range pool {
		if len(kept) != 0 && kept[0] == c.ID {
			kept = kept[1:]
			continue
		}
		if len(dropped) == 0 || dropped[0].ID != c.ID {
			return fmt.Errorf("missing or out-of-order candidate %q", c.ID)
		}
		d := dropped[0]
		dropped = dropped[1:]
		if d.Reason == "false initially" && d.Round == 0 && d.Witness == nil {
			continue
		}
		if d.Round <= 0 || d.Round > o.Rounds ||
			!(d.Reason == "redundant" && d.Witness == nil || d.Reason == "not preserved" && validStep(d.Witness, c.ID)) {
			return fmt.Errorf("invalid removal evidence for candidate %q", c.ID)
		}
	}
	if len(kept) != 0 || len(dropped) != 0 {
		return errors.New("unexpected or repeated candidate")
	}
	if !withReach || o.Initial == nil && o.Witness == nil {
		if r != nil {
			return errors.New("reachability without a safety failure")
		}
		return nil
	}
	if r == nil || r.Checked == 0 || r.Checked > uint64(limits.States) ||
		r.Inputs != nil || r.Want != nil || r.Got != nil ||
		(o.Bound != "") != (r.Verdict == verify.Bounded) || (r.Reason != "") != (r.Verdict == verify.Bounded) {
		return errors.New("missing or inconsistent reachability evidence")
	}
	if r.Verdict == verify.Counterexample {
		if (len(r.Events) == 0) != (o.Initial != nil) || o.Initial != nil && r.Checked != 1 || r.Checked <= uint64(len(r.Events)) {
			return errors.New("invalid violating prefix")
		}
		for _, event := range r.Events {
			if !slices.Contains(sys.Events, event) {
				return fmt.Errorf("unknown trace event %q", event)
			}
		}
		return nil
	}
	if o.Initial != nil || r.Events != nil || r.Verdict != verify.Exhaustive && r.Verdict != verify.Bounded {
		return errors.New("invalid reachability result")
	}
	return nil
}
