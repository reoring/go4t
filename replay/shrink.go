package replay

import (
	"context"
	"errors"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/shrink"
)

// ShrinkResult contains a private copy of the last accepted path and its
// divergence (the original path and a zero Result if none was accepted).
// Calls includes the initial probe, refused candidates and final replay.
// Only Minimal certifies that no single deletion preserved the difference.
type ShrinkResult struct {
	Path    []string          `json:"path"`
	Calls   int               `json:"calls"`
	Minimal bool              `json:"minimal"`
	Result  ConformanceResult `json:"result"`
}

// Shrink seeks a one-deletion minimum, not necessarily the shortest trace.
// Every probe must preflight the whole path, reset for each legal replay and
// bind its result to the same subject and suite. A probe should capture ctx:
// Shrink checks cancellation before and after each call, not inside it.
// A nonpositive or exhausted call budget, missing evidence or failure to
// reproduce the original difference returns an error and Minimal=false.
func Shrink(ctx context.Context, path []string, run Probe, budget int) (ShrinkResult, error) {
	if run == nil || ctx == nil {
		return ShrinkResult{Path: slices.Clone(path)}, errors.New("shrink requires a context and probe")
	}
	var accepted ConformanceResult
	first := true
	probe := func(ctx context.Context, p []string) (verify.Assessment, error) {
		r, err := run(p)
		if stopped := ctx.Err(); stopped != nil {
			return verify.Assessment{}, stopped
		}
		if err != nil {
			// A preflight refusal is only skippable on a deletion attributed
			// to the original comparison. Never skip an execution error.
			if first || r.Outcome != Invalid || r.Subject != accepted.Subject || r.SuiteDigest != accepted.SuiteDigest ||
				errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return verify.Assessment{}, err
			}
		}
		if first && (!contract.ValidSHA256(r.Subject) || !contract.ValidSHA256(r.SuiteDigest)) {
			return verify.Assessment{}, errors.New("shrink requires subject and suite digests")
		}
		if r.Prefix < 0 || r.Prefix > len(p) || r.Outcome == Matched && r.Prefix != len(p) {
			return verify.Assessment{}, errors.New("invalid shrink probe prefix")
		}
		a := r.Assessment("conformance", r.SuiteDigest)
		if a.Outcome == verify.Failed && (first || a.SameFailure(accepted.Assessment("conformance", accepted.SuiteDigest))) {
			accepted = r
		}
		first = false
		return a, nil
	}
	result, err := shrink.Sequence(ctx, path, probe, budget)
	return ShrinkResult{Path: result.Witness, Calls: result.Calls, Minimal: result.Minimal, Result: accepted}, err
}
