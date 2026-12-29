package verification

import (
	"context"
	"errors"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify/temporal"
)

// Progress shares the normal explorer's isolated compiler and contract
// boundary. Neither external receipts nor suggested assumptions alter the
// transitions or the fairness selected by the caller.
func Progress(ctx context.Context, req ProgressRequest) (ProgressReport, error) {
	plan, err := resolveProgress(req)
	if err != nil {
		return ProgressReport{}, err
	}
	switch req.Mode {
	case "none":
		req.Options.Fairness = temporal.Fairness{}
	case "declared":
		req.Options.Fairness = plan.Declared
	default:
		return ProgressReport{}, errors.New("expected --fairness none or declared")
	}
	req.Options.Candidates = plan.Candidates
	module, err := driver.New()
	if err != nil {
		return ProgressReport{}, err
	}
	defer module.Close()
	report, replay, err := progressEvidence(ctx, module.Dir, req, plan)
	if err != nil {
		return ProgressReport{}, err
	}
	req.Options.Replay = replay
	pkg, err := generate(module, req.Program)
	if err != nil {
		return ProgressReport{}, err
	}
	report.Result, err = runProgress(ctx, module, pkg.Exports, plan, req.Options)
	if err != nil {
		return ProgressReport{}, err
	}
	finishProgress(req, &report)
	return report, nil
}
