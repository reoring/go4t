package verification

import (
	"testing"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func TestProgressDriverRejectsMismatchedMirrors(t *testing.T) {
	plan := progressPlan{Trigger: "eventTick", Goal: "done", Events: []string{"Tick", "Stop"}}
	exports := codegen.ExportTable{
		Functions: map[string]string{"initial": "Initial", "step": "Step", "eventTick": "EventTickFn", "done": "Done"},
		Variants: map[string][]codegen.ExportVariant{"Event": {
			{Source: "Tick", Name: "EventTick", Enum: true}, {Source: "Stop", Name: "EventStop", Enum: true},
		}},
	}
	if _, err := progressDriver(exports, plan); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*progressPlan){
		func(p *progressPlan) { p.Trigger = "EventTickFn" }, // Go wrapper, not a source function
		func(p *progressPlan) { p.Taken = "missing" },
		func(p *progressPlan) { p.Events = []string{"Stop", "Tick"} },
		func(p *progressPlan) { p.Events = []string{"Tick"} },
	} {
		bad := plan
		change(&bad)
		if _, err := progressDriver(exports, bad); err == nil {
			t.Errorf("accepted mismatched plan %+v", bad)
		}
	}
	exports.Variants["Event"][1].Enum = false
	if _, err := progressDriver(exports, plan); err == nil {
		t.Error("accepted non-enum constructor as a constant")
	}
}

func TestProgressDriverScopeAndCoverage(t *testing.T) {
	plan := progressPlan{Allowed: "allowed", Events: []string{"Tick", "Stop"}}
	opts := temporal.Options{Depth: -1, States: 2, Edges: 4}
	full := &temporal.Coverage{FairExecution: true, Trigger: true, FairContinuation: true}
	unreachable := &temporal.Coverage{FairExecution: true}
	done := temporal.Result{Verdict: verify.Exhaustive, Checked: 2, Transitions: 3, Coverage: full}
	if err := validateProgressResult(plan, opts, done); err != nil {
		t.Fatal(err)
	}
	if err := validateProgressResult(progressPlan{Events: plan.Events}, opts, done); err == nil {
		t.Fatal("unguarded graph omitted an input edge")
	}
	for _, change := range []func(*temporal.Result){
		func(r *temporal.Result) { r.Verdict = verify.Proved },
		func(r *temporal.Result) { r.Verdict = verify.Tested },
		func(r *temporal.Result) { r.Verdict = verify.Counterexample },
		func(r *temporal.Result) { r.Coverage = nil },
		func(r *temporal.Result) { r.Coverage = unreachable },
		func(r *temporal.Result) { r.Coverage = &temporal.Coverage{FairExecution: true, Trigger: true} },
		func(r *temporal.Result) { r.Checked = 0 },
		func(r *temporal.Result) { r.Checked = 3 },
		func(r *temporal.Result) { r.Transitions = 1 },
		func(r *temporal.Result) { r.Transitions = 5 },
		func(r *temporal.Result) {
			r.Suggestion = &temporal.Suggestion{Verdict: verify.Exhaustive, Minimal: true, Queries: 1}
		},
	} {
		bad := done
		change(&bad)
		if err := validateProgressResult(plan, opts, bad); err == nil {
			t.Errorf("accepted invalid completed search: %+v", bad)
		}
	}
	opts.Suggest = true
	if err := validateProgressResult(plan, opts, done); err == nil {
		t.Fatal("completed search omitted the requested suggestion")
	}
	for _, failed := range []temporal.Result{
		{Verdict: verify.Bounded, Reason: "state limit", Checked: 2},
		{Verdict: verify.Bounded, Reason: "context deadline exceeded", Coverage: full, Checked: 2, Transitions: 3},
		{Verdict: verify.Unsupported, Reason: "inconsistent enabledness"},
		{Verdict: verify.Unknown, Reason: "UNREACHABLE_TRIGGER", Coverage: unreachable, Checked: 1, Transitions: 2},
	} {
		if err := validateProgressResult(plan, opts, failed); err != nil {
			t.Fatal(err)
		}
		failed.Suggestion = &temporal.Suggestion{Verdict: verify.Exhaustive, Minimal: true, Queries: 1}
		if err := validateProgressResult(plan, opts, failed); err == nil {
			t.Errorf("accepted suggestion on %s", failed.Verdict)
		}
	}
}

func TestProgressDriverReplayIdentity(t *testing.T) {
	plan := progressPlan{Allowed: "allowed", Events: []string{"Tick", "Stop"}}
	path := temporal.Lasso{Prefix: []string{"Tick"}, PendingFrom: 1, Loop: []string{temporal.Terminal}}
	opts := temporal.Options{Replay: &path}
	w := temporal.Witness{Lasso: path, Kind: "DEADLOCK"}
	r := temporal.Result{Verdict: verify.Counterexample, Witness: &w}
	for _, valid := range []temporal.Result{r, {Verdict: verify.Tested}} {
		if err := validateProgressResult(plan, opts, valid); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*temporal.Witness){
		func(w *temporal.Witness) { w.PendingFrom = 0 },
		func(w *temporal.Witness) { w.Prefix = []string{"Stop"} },
		func(w *temporal.Witness) { w.Loop = []string{"Tick"}; w.Kind = "LIVELOCK" },
		func(w *temporal.Witness) { w.Kind = "LIVELOCK" },
	} {
		bad := w
		change(&bad)
		r.Witness = &bad
		if err := validateProgressResult(plan, opts, r); err == nil {
			t.Errorf("accepted mismatched replay: %+v", bad)
		}
	}
	for _, bad := range []temporal.Result{
		{Verdict: verify.Exhaustive},
		{Verdict: verify.Tested, Witness: &w},
		{Verdict: verify.Counterexample, Witness: &w, Coverage: &temporal.Coverage{FairExecution: true, Trigger: true, FairContinuation: true}, Checked: 1, Transitions: 1},
	} {
		if err := validateProgressResult(plan, opts, bad); err == nil {
			t.Errorf("accepted invalid replay scope: %+v", bad)
		}
	}
}

func TestProgressDriverFairnessCertificates(t *testing.T) {
	// Poll is applied but not a candidate. Idle is an untracked loop event.
	plan := progressPlan{Allowed: "allowed", Events: []string{"Try", "Idle", "Poll", "Grant"}}
	opts := temporal.Options{Depth: -1, Fairness: temporal.Fairness{Weak: []string{"Poll"}}, Candidates: []string{"Try", "Grant"}, Suggest: true}
	loop := func(first, last string) temporal.Witness {
		entry := "Try"
		if first == "never" {
			entry = "Grant"
		}
		return temporal.Witness{
			Lasso: temporal.Lasso{Prefix: []string{entry}, PendingFrom: 1, Loop: []string{"Idle", "Poll"}}, Kind: "LIVELOCK",
			Analysis: []temporal.Analysis{{Action: "Try", Enabled: first}, {Action: "Poll", Enabled: "continuous", Taken: 1}, {Action: "Grant", Enabled: last}},
		}
	}
	result := func() temporal.Result {
		w := loop("continuous", "never")
		return temporal.Result{
			Verdict: verify.Counterexample, Fairness: opts.Fairness, Checked: 5, Transitions: 9, Witness: &w,
			Coverage: &temporal.Coverage{FairExecution: true, Trigger: true, FairContinuation: true},
			Suggestion: &temporal.Suggestion{
				Verdict: verify.Exhaustive, Minimal: true, Queries: 3,
				Fairness: temporal.Fairness{Weak: []string{"Try"}, Strong: []string{"Grant"}},
				Weakened: []temporal.Weakening{
					{Action: "Try", To: "none", Witness: loop("continuous", "never")},
					{Action: "Grant", To: "weak", Witness: loop("never", "intermittent")},
				},
			},
		}
	}
	if err := validateProgressResult(plan, opts, result()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*temporal.Result){
		"applied strength": func(r *temporal.Result) { r.Fairness = temporal.Fairness{Strong: []string{"Poll"}} },
		"missing action":   func(r *temporal.Result) { r.Witness.Analysis = r.Witness.Analysis[:2] },
		"action order":     func(r *temporal.Result) { x := r.Witness.Analysis; x[0], x[1] = x[1], x[0] },
		"prefix credit":    func(r *temporal.Result) { r.Witness.Analysis[0].Taken = 1 },
		"invalid grade":    func(r *temporal.Result) { r.Witness.Analysis[2].Enabled = "sometimes" },
		"mixed terminal":   func(r *temporal.Result) { r.Witness.Loop[0] = temporal.Terminal },
		"unknown event":    func(r *temporal.Result) { r.Witness.Prefix[0] = "EventTry" },
		"unfair loop":      func(r *temporal.Result) { r.Witness.Loop[1] = "Idle"; r.Witness.Analysis[1].Taken = 0 },
		"unblocked loop":   func(r *temporal.Result) { r.Witness.Analysis[0].Enabled = "intermittent" },
		"proof":            func(r *temporal.Result) { r.Suggestion.Verdict = verify.Proved },
		"queries":          func(r *temporal.Result) { r.Suggestion.Queries = 2 },
		"missing minimal":  func(r *temporal.Result) { r.Suggestion.Minimal = false },
		"overlap":          func(r *temporal.Result) { r.Suggestion.Fairness.Strong = []string{"Try", "Grant"} },
		"missing step":     func(r *temporal.Result) { r.Suggestion.Weakened = r.Suggestion.Weakened[:1] },
		"skip weak":        func(r *temporal.Result) { r.Suggestion.Weakened[1].To = "none" },
		"still unfair":     func(r *temporal.Result) { r.Suggestion.Weakened[1].Witness = loop("never", "continuous") },
		"other blocker":    func(r *temporal.Result) { r.Suggestion.Weakened[1].Witness = loop("continuous", "intermittent") },
		"already fair":     func(r *temporal.Result) { r.Suggestion.Weakened[0].Witness = loop("intermittent", "never") },
	} {
		r := result()
		change(&r)
		if err := validateProgressResult(plan, opts, r); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	r := result()
	impossible := loop("never", "never")
	r.Suggestion = &temporal.Suggestion{Verdict: verify.Counterexample, Reason: "UNAVOIDABLE_FAIR_LOOP", Queries: 2, Impossible: &impossible}
	if err := validateProgressResult(plan, opts, r); err != nil {
		t.Fatal(err)
	}
	impossible.Analysis[2].Enabled = "intermittent"
	if err := validateProgressResult(plan, opts, r); err == nil {
		t.Fatal("accepted an impossibility witness excluded by strong Grant")
	}
}
