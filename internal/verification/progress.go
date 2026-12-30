package verification

import (
	"context"
	"errors"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
	"github.com/reoring/go4t/verify/temporal"
)

// Progress shares the normal explorer's isolated compiler and contract
// boundary. Neither external receipts nor suggested assumptions alter the
// transitions or the fairness selected by the caller.
func Progress(ctx context.Context, req ProgressRequest) (ProgressReport, error) {
	report, _, err := progress(ctx, req, nil)
	return report, err
}

// ProgressUsing revalidates the selected abstraction before using its graph.
// The resulting concrete counterexample has the same replay subject as an
// ordinary search. The abstraction's distinct evidence stays separate.
func ProgressUsing(ctx context.Context, req ProgressRequest, selection a.Request) (ProgressReport, AbstractionReport, error) {
	if selection.Check == nil || selection.Check.Plan.Progress != req.Name || req.Replay != nil {
		return ProgressReport{}, AbstractionReport{}, errors.New("expected a matching progress abstraction for a new search")
	}
	return progress(ctx, req, &selection)
}

func progress(ctx context.Context, req ProgressRequest, selection *a.Request) (ProgressReport, AbstractionReport, error) {
	var abstract AbstractionReport
	plan, err := resolveProgress(req)
	if err != nil {
		return ProgressReport{}, abstract, err
	}
	switch req.Mode {
	case "none":
		req.Options.Fairness = temporal.Fairness{}
	case "declared":
		req.Options.Fairness = plan.Declared
	default:
		return ProgressReport{}, abstract, errors.New("expected --fairness none or declared")
	}
	req.Options.Candidates = plan.Candidates
	module, err := driver.New()
	if err != nil {
		return ProgressReport{}, abstract, err
	}
	defer module.Close()
	report, replay, err := progressEvidence(ctx, module.Dir, req, plan)
	if err != nil {
		return ProgressReport{}, abstract, err
	}
	req.Options.Replay = replay
	if selection != nil {
		selection.Progress = &req.Options
		abstract, err = Abstraction(ctx, AbstractionRequest{
			Modules: req.Modules, Program: req.Program, SourceDigest: req.SourceDigest, Tool: req.Tool, Request: *selection,
		})
		if err != nil {
			return ProgressReport{}, abstract, err
		}
		if abstract.Verdict != verify.Exhaustive {
			report.Result = temporal.Result{Verdict: abstract.Verdict, Reason: abstract.Reason, Fairness: req.Options.Fairness}
		} else {
			if abstract.Progress == nil {
				return ProgressReport{}, abstract, errors.New("missing quotient progress result")
			}
			report.Result = *abstract.Progress
			if err := validateProgressResult(plan, req.Options, report.Result); err != nil {
				return ProgressReport{}, abstract, err
			}
		}
		finishProgress(req, &report)
		return report, abstract, nil
	}
	pkg, err := generate(module, req.Program)
	if err != nil {
		return ProgressReport{}, abstract, err
	}
	report.Result, err = runProgress(ctx, module, pkg.Exports, plan, req.Options)
	if err != nil {
		return ProgressReport{}, abstract, err
	}
	finishProgress(req, &report)
	return report, abstract, nil
}
