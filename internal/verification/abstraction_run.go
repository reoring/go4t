package verification

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
	a "github.com/reoring/go4t/verify/abstraction"
)

// Abstraction compiles the original checked model, never a supplied artifact.
// The same model subject covers generation, revalidation and progress queries.
func Abstraction(ctx context.Context, req AbstractionRequest) (AbstractionReport, error) {
	var report AbstractionReport
	if err := ctx.Err(); err != nil {
		return report, err
	}
	plan, err := resolveAbstraction(req)
	if err != nil {
		return report, err
	}
	if !contract.ValidBuild(req.Tool) || !contract.ValidSHA256(req.SourceDigest) {
		return report, errors.New("abstraction requires an immutable tool build and source digest")
	}
	l := req.Request.Limits
	if l.States < 0 || l.Edges < 0 || l.Depth < -1 || l.Timeout < 0 || l.Certificate < 0 || l.Predicates < 0 || l.LiftSteps < 0 {
		return report, errors.New("invalid abstraction limits")
	}
	module, err := driver.New()
	if err != nil {
		return report, err
	}
	defer module.Close()
	env, err := modelEnvironment(ctx, module.Dir)
	if err != nil {
		return report, err
	}
	// The plan is a canonical ordered schema, including declared action sets
	// and constructor names. Neither loaded evidence nor a query can pin it.
	input, err := json.Marshal(a.Request{Plan: plan.Plan, Limits: l})
	if err != nil {
		return report, err
	}
	report.Subject = contract.Fingerprint("go4t-abstraction-v1", req.SourceDigest, req.Tool, string(env), string(input))
	if req.Request.Check != nil || req.Request.Progress != nil {
		req.Request.Plan = plan.Plan
		input, err = json.Marshal(req.Request)
		if err != nil {
			return AbstractionReport{}, err
		}
	}
	pkg, err := generate(module, req.Program)
	if err != nil {
		return AbstractionReport{}, err
	}
	source, err := abstractionDriver(pkg.Exports, plan)
	if err != nil {
		return AbstractionReport{}, err
	}
	if err = module.Build(ctx, source); err == nil {
		timeout := l.Timeout
		if timeout == 0 { // RunJSON always installs a deadline.
			timeout = math.MaxInt64
		}
		err = module.RunJSON(ctx, timeout, input, &report.Result)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		reason := "execution timeout"
		if errors.Is(err, context.Canceled) {
			reason = context.Canceled.Error()
		}
		report.Result = a.Result{Verdict: verify.Bounded, Validation: a.Validation{Exactness: verify.Bounded, Reason: reason}}
	} else if err != nil {
		return AbstractionReport{}, err
	}
	if err := validateAbstractionResult(plan, req.Request, report.Result); err != nil {
		return AbstractionReport{}, err
	}
	return report, nil
}

func validateAbstractionResult(p abstractionPlan, req a.Request, r a.Result) error {
	switch r.Verdict {
	case verify.Bounded, verify.Unsupported, verify.Unknown:
		if r.Reason == "" || r.Artifact != nil || r.Progress != nil || r.Diagnostics != nil {
			return errors.New("missing diagnostic or unexpected partial abstraction")
		}
		return nil
	case verify.Exhaustive:
		if r.Exactness != verify.Exhaustive || r.Minimality != verify.Exhaustive || r.Reason != "" || r.Artifact == nil {
			return errors.New("missing checked abstraction or validation")
		}
	default:
		return errors.New("invalid abstraction verdict")
	}
	artifact := r.Artifact
	if !reflect.DeepEqual(artifact.Plan, p.Plan) || !slices.Equal(artifact.Quotient.Events, p.Events) {
		return errors.New("changed abstraction plan or alphabet")
	}
	if (r.Progress != nil) != (req.Progress != nil) {
		return errors.New("missing or unexpected abstraction progress result")
	}
	n := r.Counts
	if n.Classes == 0 || n.States != len(artifact.Certificate.ClassOf) || n.Classes != len(artifact.Quotient.Rows) ||
		n.Edges != artifact.Quotient.Transitions() || n.Tests != len(artifact.Certificate.Tests) {
		return errors.New("inconsistent abstraction counts")
	}
	return nil
}
