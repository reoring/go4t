package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"slices"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

func runProgress(ctx context.Context, module *driver.Module, exports codegen.ExportTable, plan progressPlan, opts temporal.Options) (temporal.Result, error) {
	source, err := progressDriver(exports, plan)
	if err != nil {
		return temporal.Result{}, err
	}
	input, err := json.Marshal(opts)
	if err != nil {
		return temporal.Result{}, err
	}
	var r temporal.Result
	if err = module.Build(ctx, source); err == nil {
		timeout := opts.Timeout
		if timeout == 0 { // Check treats zero as unlimited; RunJSON always sets a deadline.
			timeout = math.MaxInt64
		}
		err = module.RunJSON(ctx, timeout, input, &r)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return temporal.Result{Verdict: verify.Bounded, Reason: "execution timeout", Fairness: opts.Fairness}, nil
	}
	if err != nil {
		return temporal.Result{}, err
	}
	if err := validateProgressResult(plan, opts, r); err != nil {
		return temporal.Result{}, fmt.Errorf("invalid progress evidence: %w", err)
	}
	return r, nil
}

// Resolve only exact source keys. A colliding wrapper can have an Fn suffix,
// and neither its spelling nor an event identifier comes from replay JSON.
func progressDriver(exports codegen.ExportTable, plan progressPlan) (string, error) {
	return progressProgram(exports, plan, "", "temporal.Check(m, opts)")
}

func progressProgram(exports codegen.ExportTable, plan progressPlan, imports, result string) (string, error) {
	if plan.Trigger == "" || plan.Goal == "" {
		return "", errors.New("missing progress trigger or goal")
	}
	binding, err := temporalBinding(exports, plan)
	if err != nil {
		return "", err
	}
	return `package main
import (
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
 "github.com/reoring/go4t/verify/temporal"
` + imports + `
)
func main() {
 var opts temporal.Options
 if err := json.NewDecoder(os.Stdin).Decode(&opts); err != nil { panic(err) }
` + binding + `
 if err := json.NewEncoder(os.Stdout).Encode(` + result + `); err != nil { panic(err) }
}
`, nil
}

// Reachability and liveness must bind the same event alphabet and credit
// predicates. Reachability alone does not require a response obligation.
func temporalBinding(exports codegen.ExportTable, plan progressPlan) (string, error) {
	exported := func(s string) bool { return token.IsIdentifier(s) && token.IsExported(s) }
	fn := exports.Functions
	for _, name := range []string{"initial", "step", plan.Trigger, plan.Goal} {
		if name != "" && !exported(fn[name]) {
			return "", fmt.Errorf("no exported go4t function %q", name)
		}
	}
	events := exports.Variants["Event"]
	if len(events) == 0 || len(events) != len(plan.Events) {
		return "", errors.New("Event mirror does not cover the progress alphabet")
	}
	var b strings.Builder
	b.WriteString(` events := [...]candidate.Event{`)
	for i, event := range events {
		if !event.Enum || event.Source != plan.Events[i] || !exported(event.Name) {
			return "", fmt.Errorf("invalid Event mirror for constructor %q", plan.Events[i])
		}
		fmt.Fprintf(&b, "candidate.%s,", event.Name)
	}
	fmt.Fprintf(&b, `}
 type state = candidate.State
 m := temporal.Model[state]{
  Initial: candidate.%s(), Names: %#v,
  Step: func(s state, i int) state { return candidate.%s(s, events[i]) },
`, fn["initial"], plan.Events, fn["step"])
	if plan.Trigger != "" {
		fmt.Fprintf(&b, "  Trigger: candidate.%s,\n", fn[plan.Trigger])
	}
	if plan.Goal != "" {
		fmt.Fprintf(&b, "  Goal: candidate.%s,\n", fn[plan.Goal])
	}
	for _, pred := range []struct{ field, name string }{{"Allowed", plan.Allowed}, {"Enabled", plan.Enabled}, {"Taken", plan.Taken}} {
		if pred.name == "" {
			continue
		}
		if !exported(fn[pred.name]) {
			return "", fmt.Errorf("no exported go4t function %q", pred.name)
		}
		if pred.field == "Taken" {
			fmt.Fprintf(&b, "  Taken: func(s state, i int, next state) bool { return candidate.%s(s, events[i], next) },\n", fn[pred.name])
		} else {
			fmt.Fprintf(&b, "  %s: func(s state, i int) bool { return candidate.%s(s, events[i]) },\n", pred.field, fn[pred.name])
		}
	}
	b.WriteString(" }\n")
	return b.String(), nil
}

func validateProgressResult(plan progressPlan, opts temporal.Options, r temporal.Result) error {
	if !slices.Equal(r.Fairness.Weak, opts.Fairness.Weak) || !slices.Equal(r.Fairness.Strong, opts.Fairness.Strong) {
		return errors.New("changed applied fairness")
	}
	replay := opts.Replay != nil
	switch r.Verdict {
	case verify.Exhaustive, verify.Tested, verify.Counterexample:
		if r.Reason != "" || replay && r.Verdict == verify.Exhaustive || !replay && r.Verdict == verify.Tested {
			return errors.New("progress verdict does not match search or replay")
		}
	case verify.Bounded, verify.Unknown, verify.Unsupported:
		if r.Reason == "" {
			return errors.New("missing progress diagnostic")
		}
	default:
		return errors.New("invalid temporal verdict")
	}
	complete := !replay && (r.Verdict == verify.Exhaustive || r.Verdict == verify.Counterexample)
	if (r.Witness != nil) != (r.Verdict == verify.Counterexample) || (r.Suggestion != nil) != (complete && opts.Suggest) {
		return errors.New("missing or unexpected progress evidence")
	}
	if err := validateProgressCoverage(plan, opts, r, complete); err != nil {
		return err
	}
	if r.Witness == nil && r.Suggestion == nil {
		return nil
	}
	a := progressAlphabet{
		index:      make(map[string]int, len(plan.Events)),
		allAllowed: plan.Allowed == "",
		allTaken:   plan.Taken == "",
	}
	for _, name := range plan.Events {
		i := -1 // Legal event, but not necessarily a tracked action.
		if slices.Contains(opts.Candidates, name) || slices.Contains(r.Fairness.Weak, name) || slices.Contains(r.Fairness.Strong, name) {
			i = len(a.actions)
			a.actions = append(a.actions, name)
		}
		a.index[name] = i
	}
	if len(a.actions) > 64 {
		return errors.New("too many tracked actions")
	}
	if w := r.Witness; w != nil {
		if l := opts.Replay; l != nil && (l.PendingFrom != w.PendingFrom || !slices.Equal(l.Prefix, w.Prefix) || !slices.Equal(l.Loop, w.Loop)) {
			return errors.New("different counterexample on replay")
		}
		if err := a.witness(w, r.Fairness, ""); err != nil {
			return err
		}
	}
	if r.Suggestion != nil {
		return a.suggestion(opts.Candidates, r)
	}
	return nil
}

// A late failure (e.g. a timeout during synthesis) can retain coverage,
// but neither coverage alone nor a successful replay closes the question.
func validateProgressCoverage(plan progressPlan, opts temporal.Options, r temporal.Result, complete bool) error {
	c := r.Coverage
	if opts.Replay == nil && (opts.States > 0 && r.Checked > uint64(opts.States) || opts.Edges > 0 && r.Transitions > uint64(opts.Edges)) {
		return errors.New("progress graph exceeded its limits")
	}
	if c != nil {
		// Every state contributes at least one edge after totalization.
		// Without a guard, it contributes exactly one per input event.
		events := uint64(len(plan.Events))
		if opts.Replay != nil || r.Checked == 0 || r.Transitions < r.Checked || (r.Transitions-1)/r.Checked >= events ||
			plan.Allowed == "" && r.Transitions/r.Checked != events {
			return errors.New("invalid progress graph work")
		}
	}
	var valid bool
	switch r.Reason {
	case "NO_FAIR_EXECUTION":
		valid = r.Verdict == verify.Unknown && c != nil && !c.FairExecution && !c.FairContinuation
	case "UNREACHABLE_TRIGGER":
		valid = r.Verdict == verify.Unknown && c != nil && c.FairExecution && !c.Trigger && !c.FairContinuation
	case "NO_FAIR_CONTINUATION":
		valid = r.Verdict == verify.Unknown && c != nil && c.FairExecution && c.Trigger && !c.FairContinuation
	default:
		valid = c == nil && !complete || c != nil && c.FairExecution && c.Trigger && c.FairContinuation
	}
	if !valid {
		return errors.New("missing or inconsistent progress coverage")
	}
	return nil
}

type progressAlphabet struct {
	index      map[string]int
	actions    []string
	allAllowed bool
	allTaken   bool
}

func (a progressAlphabet) witness(w *temporal.Witness, f temporal.Fairness, weakened string) error {
	if w.Prefix == nil || w.PendingFrom < 0 || w.PendingFrom > len(w.Prefix) || len(w.Loop) == 0 || len(w.Analysis) != len(a.actions) {
		return errors.New("incomplete progress witness")
	}
	for _, name := range w.Prefix {
		if _, ok := a.index[name]; !ok {
			return fmt.Errorf("invalid prefix event %q", name)
		}
	}
	deadlock := w.Kind == "DEADLOCK"
	if deadlock && a.allAllowed || !deadlock && w.Kind != "LIVELOCK" {
		return errors.New("invalid progress witness kind")
	}
	var counts [64]int
	for _, name := range w.Loop {
		if deadlock && name == temporal.Terminal {
			continue
		}
		i, ok := a.index[name]
		if deadlock || !ok {
			return fmt.Errorf("invalid loop event %q", name)
		}
		if i >= 0 {
			counts[i]++
		}
	}
	for i, x := range w.Analysis {
		valid := x.Enabled == "never" && x.Taken == 0 ||
			!deadlock && x.Enabled == "continuous" && x.Taken == counts[i] ||
			!deadlock && x.Enabled == "intermittent" && len(w.Loop) > 1 && x.Taken < len(w.Loop)
		if x.Action != a.actions[i] || !valid || x.Taken < 0 || x.Taken > counts[i] ||
			a.allTaken && (x.Taken != counts[i] || a.allAllowed && x.Enabled != "continuous") {
			return fmt.Errorf("invalid loop analysis for %q", a.actions[i])
		}
	}
	if !progressFair(w, f, weakened) {
		return errors.New("inconsistent progress fairness witness")
	}
	return nil
}

// A weakening witness must be excluded by exactly the component being
// lowered. SF -> WF requires intermittent, not continuous, enabledness.
func progressFair(w *temporal.Witness, f temporal.Fairness, weakened string) bool {
	for _, x := range w.Analysis {
		strong := slices.Contains(f.Strong, x.Action)
		if x.Action == weakened {
			if x.Taken != 0 || strong && x.Enabled != "intermittent" || !strong && x.Enabled != "continuous" {
				return false
			}
		} else if x.Taken == 0 && (strong && x.Enabled != "never" || x.Enabled == "continuous" && slices.Contains(f.Weak, x.Action)) {
			return false
		}
	}
	return true
}

func (a progressAlphabet) suggestion(candidates []string, r temporal.Result) error {
	s := r.Suggestion
	if s.Queries <= len(s.Weakened) || s.Queries > 4*len(candidates)+1 {
		return errors.New("invalid fairness query count")
	}
	check := func(w *temporal.Witness, f temporal.Fairness, weakened string) error {
		if err := a.witness(w, f, weakened); err != nil {
			return err
		}
		if r.Verdict == verify.Exhaustive && progressFair(w, r.Fairness, "") {
			return errors.New("fairness witness contradicts the main verdict")
		}
		return nil
	}
	weak, strong, steps := s.Fairness.Weak, s.Fairness.Strong, s.Weakened
	if s.Verdict == verify.Counterexample {
		if s.Reason != "UNAVOIDABLE_FAIR_LOOP" || s.Impossible == nil || s.Minimal || len(weak)+len(strong)+len(steps) != 0 {
			return errors.New("invalid fairness impossibility evidence")
		}
		return check(s.Impossible, temporal.Fairness{Strong: candidates}, "")
	}
	if s.Verdict != verify.Exhaustive || s.Reason != "" || !s.Minimal || s.Impossible != nil {
		return errors.New("invalid sufficient fairness evidence")
	}
	if r.Witness != nil && progressFair(r.Witness, s.Fairness, "") {
		return errors.New("suggested fairness admits the main counterexample")
	}
	// Consume both ordered lists and the merged weakening certificates once.
	for _, name := range a.actions {
		if !slices.Contains(candidates, name) {
			continue
		}
		var to string
		switch {
		case len(weak) != 0 && weak[0] == name:
			weak, to = weak[1:], "none"
		case len(strong) != 0 && strong[0] == name:
			strong, to = strong[1:], "weak"
		default:
			continue
		}
		if len(steps) == 0 || steps[0].Action != name || steps[0].To != to {
			return fmt.Errorf("invalid fairness weakening for %q", name)
		}
		if err := check(&steps[0].Witness, s.Fairness, name); err != nil {
			return err
		}
		steps = steps[1:]
	}
	if len(weak)+len(strong)+len(steps) != 0 {
		return errors.New("unexpected or out-of-order fairness evidence")
	}
	return nil
}
