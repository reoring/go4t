package induction

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

// traceComposition needs only the original checked model, never a selected
// region or a failed induction witness. Compilation is outside the run budget.
func traceComposition(ctx context.Context, sys *System, plan compositionPlan, limits Limits) (compositionTrace, error) {
	var trace compositionTrace
	err := runModelDriver(ctx, sys, limits, &trace, func(exports codegen.ExportTable) (string, error) {
		return compositionTraceDriver(sys, plan, exports, limits)
	})
	if err != nil {
		return compositionTrace{}, err
	}
	if err := validateCompositionTrace(sys, plan, limits, &trace); err != nil {
		return compositionTrace{}, fmt.Errorf("invalid composition trace: %w", err)
	}
	return trace, nil
}

func compositionTraceDriver(sys *System, plan compositionPlan, exports codegen.ExportTable, limits Limits) (string, error) {
	model, err := modelDriverPrefix(sys, nil, exports)
	if err != nil {
		return "", err
	}
	effect := "nil"
	if plan.Effect != "" {
		name := exports.Functions[plan.Effect]
		if !exportedIdentifier(name) {
			return "", fmt.Errorf("no exported go4t function %q", plan.Effect)
		}
		effect = "candidate." + name
	}
	return model + fmt.Sprintf(`
 report, failed, witness := engine.TraceComposition(m, %q, %s, %d)
 result := struct {
  Report verify.Report
  Failed string
  Witness *engine.StepWitness
 }{report, failed, witness}
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`, plan.Effect, effect, limits.States), nil
}

// Bind executable evidence to source names. Component ownership comes from
// the resolved plan, not from the executable or the failed predicate.
func validateCompositionTrace(sys *System, plan compositionPlan, limits Limits, trace *compositionTrace) error {
	r := trace.Report
	if r.Verdict == verify.Unknown && r.Reason != "" {
		return errors.New(r.Reason)
	}
	if r.Checked == 0 || r.Checked > uint64(limits.States) || len(sys.Fields) < 64 && r.Checked > uint64(1)<<len(sys.Fields) ||
		r.Inputs != nil || r.Want != nil || r.Got != nil || trace.Component != "" {
		return errors.New("inconsistent reachability evidence")
	}
	w := trace.Witness
	if r.Verdict != verify.Counterexample {
		if r.Events != nil || trace.Failed != "" || w != nil {
			return errors.New("violation evidence without a counterexample")
		}
		if r.Verdict == verify.Exhaustive && r.Reason == "" || r.Verdict == verify.Bounded && r.Reason == "state limit" && r.Checked == uint64(limits.States) {
			return nil
		}
		return errors.New("invalid reachability result")
	}
	if r.Reason != "" || trace.Failed == "" || trace.Failed != sys.Target && trace.Failed != plan.Effect {
		return errors.New("unexpected failed predicate")
	}
	if len(r.Events) == 0 {
		if r.Checked != 1 || trace.Failed != sys.Target || w != nil {
			return errors.New("invalid initial violation")
		}
		// verify.Report omits empty slices in JSON.
		trace.Report.Events = []string{}
		return nil
	}
	for _, event := range r.Events {
		if !slices.Contains(sys.Events, event) {
			return fmt.Errorf("unknown trace event %q", event)
		}
	}
	if w == nil || w.Failed != trace.Failed || w.Event != r.Events[len(r.Events)-1] {
		return errors.New("inconsistent final transition")
	}
	for _, state := range []engine.State{w.Before, w.After} {
		if len(state) != len(sys.Fields) {
			return errors.New("incomplete transition state")
		}
		for _, name := range sys.Fields {
			if _, ok := state[name]; !ok {
				return fmt.Errorf("missing transition field %q", name)
			}
		}
	}
	// The prefix is simple. Only an edge violation can end on a known state.
	length := uint64(len(r.Events))
	loop := maps.Equal(w.Before, w.After)
	if r.Checked < length || r.Checked == 1 && !loop || trace.Failed == sys.Target && (r.Checked == length || loop) {
		return errors.New("invalid violating prefix")
	}
	for _, c := range plan.Components {
		if slices.Contains(c.Events, w.Event) {
			trace.Component = c.Name
			return nil
		}
	}
	return fmt.Errorf("unowned trace event %q", w.Event)
}
