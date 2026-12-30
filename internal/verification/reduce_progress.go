package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// ProgressReduction separates minimization evidence from the replay report.
// The latter can go straight back into explore --progress --replay.
type ProgressReduction struct {
	Report   ProgressReport   `json:"report"`
	Calls    int              `json:"calls"`
	Minimal  bool             `json:"minimal"`
	Failure  verify.FailureID `json:"failure"`
	Original string           `json:"original_trace_sha256"`
}

// ReduceProgress accepts only a replay for this exact model and question.
// Ordinary progress replay, in contrast, may try a corrected model.
func ReduceProgress(ctx context.Context, req ProgressRequest, budget int) (ProgressReduction, error) {
	var out ProgressReduction
	if budget < 1 || req.Contract != nil || req.Options.Suggest || req.Options.Timeout <= 0 {
		return out, errors.New("expected positive limits and an uncontracted progress replay")
	}
	plan, err := resolveProgress(req)
	if err != nil {
		return out, err
	}
	switch req.Mode {
	case "none":
		req.Options.Fairness = temporal.Fairness{}
	case "declared":
		req.Options.Fairness = plan.Declared
	default:
		return out, errors.New("invalid fairness mode")
	}
	req.Options.Candidates = plan.Candidates
	module, err := driver.New()
	if err != nil {
		return out, err
	}
	defer module.Close()
	var saved struct {
		Subject string `json:"subject_sha256"`
		Trace   string `json:"trace_sha256"`
	}
	// progressEvidence validates the complete report and trace digest.
	report, lasso, err := progressEvidence(ctx, module.Dir, req, plan)
	if err != nil {
		return out, err
	}
	if lasso == nil || json.Unmarshal(req.Replay, &saved) != nil || saved.Subject != report.Subject {
		return out, errors.New("shrink requires original progress subject and bounds")
	}
	out.Original = saved.Trace
	req.Options.Replay = lasso
	pkg, err := generate(module, req.Program)
	if err != nil {
		return out, err
	}
	// Only model identifiers, fixed digests and limits enter generated source.
	// The potentially long lasso travels once, on stdin.
	expr := fmt.Sprintf(`func() any {
 r,err:=temporal.Shrink(context.Background(),m,opts,%q,%q,%d)
 if err!=nil {return struct{Error string}{err.Error()}}
 opts.Replay=&r.Witness
 return struct{Result temporal.Result; Calls int; Minimal bool; Kind string}{temporal.Check(m,opts),r.Calls,r.Minimal,r.Assessment.Failure.Kind}
}()`, report.Subject, req.Name, budget)
	src, err := progressProgram(pkg.Exports, plan, `"context"`, expr)
	if err != nil {
		return out, err
	}
	data, err := json.Marshal(req.Options)
	if err != nil {
		return out, err
	}
	if err = module.Build(ctx, src); err != nil {
		return out, err
	}
	var reduced struct {
		Result      temporal.Result
		Calls       int
		Minimal     bool
		Kind, Error string
	}
	if err = module.RunJSON(ctx, req.Options.Timeout, data, &reduced); err != nil {
		return out, err
	}
	if reduced.Error != "" {
		return out, fmt.Errorf("shrink progress: %s", reduced.Error)
	}
	w := reduced.Result.Witness
	if !reduced.Minimal || reduced.Calls < 2 || reduced.Calls > budget || w == nil || w.Kind != reduced.Kind || reduced.Result.Verdict != verify.Counterexample {
		return out, errors.New("unconfirmed progress reduction")
	}
	req.Options.Replay = &w.Lasso
	if err = validateProgressResult(plan, req.Options, reduced.Result); err != nil {
		return out, err
	}
	report.Result = reduced.Result
	finishProgress(req, &report)
	out.Report, out.Calls, out.Minimal = report, reduced.Calls, true
	out.Failure = verify.FailureID{Domain: "temporal", Property: req.Name, Kind: w.Kind}
	return out, nil
}
