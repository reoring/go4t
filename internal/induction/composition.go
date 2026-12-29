package induction

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

// A composition has the original model's transitions but a different proof
// contract. Neither an ordinary proof of the target nor a successful search
// is a substitute for a checked partition, frame and complete set of laws.
func proveComposition(ctx context.Context, req Request, sys *System, r Report) (Report, error) {
	plan, err := resolveComposition(sys, req.Composition)
	if err != nil {
		var diagnostic *types.Error
		switch {
		case errors.Is(err, ErrUnsupported):
			return r.failed(verify.Unsupported, err.Error()), nil
		case errors.As(err, &diagnostic) && laws.IsFuelFailure(diagnostic):
			return r.failed(verify.Bounded, err.Error()), nil
		default:
			return r, err
		}
	}
	sys.Subject = contract.Fingerprint("go4t-composition-v1", sys.Subject, plan.Name)
	r.Subject = sys.Subject
	r.Composition = &compositionEvidence{compositionPlan: plan}
	certify := func(selected []compositionHelper) bool {
		ids := make([]string, len(selected))
		for i, h := range selected {
			ids[i] = fmt.Sprintf("%d:%s", h.Owner, h.Candidate.ID)
		}
		region := regionID(sys.Subject, ids)
		a := certifyComposition(sys, plan, selected, region)
		r.Proof = a.Proof
		r.Composition.Selected, r.Composition.Obligations = selected, a.Obligations
		if r.Proof.Subject != sys.Subject || r.Proof.Region != region {
			r = r.failed(verify.Unknown, "composition certificate identity mismatch")
			return true
		}
		if !r.Proof.Complete() {
			return false
		}
		if len(a.Obligations) == 0 || slices.ContainsFunc(a.Obligations, func(o compositionObligation) bool { return o.Status != "PROVED" }) {
			r = r.failed(verify.Unknown, "incomplete composition obligations")
			return true
		}
		r.certified(req.Files, sys.ProofFile)
		return true
	}
	if certify(nil) {
		return r, nil
	}
	if req.Automatic || len(req.Candidates) > 0 {
		pool, selection, selected, err := selectComposition(ctx, sys, plan, req)
		if err != nil {
			return r.compositionError(err), nil
		}
		r.Candidates = pool
		// The selector may inspect a stronger predicate. Its witness is not
		// an execution or even necessarily a failure of the requested goal.
		selection.Initial, selection.Witness = nil, nil
		r.Observation = &engine.Observation{Selection: selection}
		if selection.Problem != "" {
			return r.failed(verify.Unknown, selection.Problem), nil
		}
		if selection.Bound != "" {
			return r.failed(verify.Bounded, selection.Bound), nil
		}
		if len(selected) != 0 {
			direct := r.Proof
			r.Direct = &direct
			if certify(selected) {
				return r, nil
			}
		}
	}

	// A failed premise or a non-owner write alone is never a reachable
	// safety counterexample. Search the original state and edge predicates.
	trace, err := traceComposition(ctx, sys, plan, req.Limits)
	if err != nil {
		return r.compositionError(err), nil
	}
	r.Composition.Trace = &trace
	switch trace.Report.Verdict {
	case verify.Counterexample:
		path := append([]string{}, trace.Report.Events...)
		r.Events = &path
		return r.failed(verify.Counterexample, "reachable violation of "+trace.Failed), nil
	case verify.Bounded:
		return r.failed(verify.Bounded, trace.Report.Reason), nil
	case verify.Exhaustive:
		if r.Proof.Base == "BOUNDED" || r.Proof.Preservation == "BOUNDED" || r.Proof.Consequence == "BOUNDED" {
			return r.failed(verify.Bounded, r.Proof.Reason), nil
		}
		return r.failed(verify.Unknown, r.Proof.Reason), nil
	default:
		return r.failed(verify.Unknown, "unconfirmed composition trace: "+trace.Report.Reason), nil
	}
}

func (r Report) compositionError(err error) Report {
	if errors.Is(err, context.DeadlineExceeded) {
		return r.failed(verify.Bounded, "composition diagnostic execution timeout")
	}
	return r.failed(verify.Unknown, err.Error())
}
