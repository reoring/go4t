package abstraction

import (
	"context"
	"errors"
	"reflect"

	"github.com/reoring/go4t/verify"
)

// Build closes the detail graph, proposes its quotient, then checks both
// correspondence and minimality. Invariants are preserved, not assumed true.
func Build[S comparable](ctx context.Context, m Model[S], p Plan, l Limits) Result {
	return Run(ctx, m, Request{Plan: p, Limits: l})
}

func failed(err error) Result {
	v := failure(err)
	return Result{Verdict: v, Validation: Validation{Exactness: v, Reason: err.Error()}}
}

// Run is also the private driver's protocol. Check never repairs evidence by
// minimizing again. It checks the caller's contract before interpreting IDs.
func Run[S comparable](ctx context.Context, m Model[S], req Request) Result {
	p, l := req.Plan, req.Limits
	if ctx == nil || l.Depth < -1 || l.Timeout < 0 || l.States < 0 || l.Edges < 0 || l.Predicates < 0 || l.Certificate < 0 || l.LiftSteps < 0 {
		return failed(errors.New("invalid abstraction context or limits"))
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return failed(err)
	}
	var g Graph
	var states []S
	var err error
	candidate := req.Check
	if candidate == nil {
		g, states, err = discover(ctx, m, p, l)
		if err != nil {
			return failed(err)
		}
		q, classes, err := refine(ctx, g)
		if err != nil {
			return failed(err)
		}
		tests, err := basis(ctx, q, l)
		if err != nil {
			return failed(err)
		}
		candidate = &Artifact{Plan: p, Quotient: q, Certificate: Certificate{ClassOf: classes, Tests: tests}}
	} else if !reflect.DeepEqual(candidate.Plan, p) {
		return failed(errors.New("artifact preservation plan differs from the requested plan"))
	}
	v := Validate(ctx, m, *candidate, l)
	out := Result{Validation: v, Verdict: v.Exactness}
	if v.Exactness != verify.Exhaustive {
		return out
	}
	out.Verdict = v.Minimality
	if v.Minimality != verify.Exhaustive || v.Checked == nil {
		return out
	}
	q, cert := candidate.Quotient, candidate.Certificate
	out.Counts = Counts{States: len(cert.ClassOf), Classes: len(q.Rows), Edges: q.Transitions(), Tests: len(cert.Tests)}
	for _, class := range cert.ClassOf {
		out.Counts.Transitions += len(q.Rows[class].Edges)
	}
	if p.Auto || len(p.Explain) != 0 || len(p.Predicates) != 0 {
		if req.Check != nil {
			g, states, err = discover(ctx, m, p, l)
			if err != nil {
				return failed(err)
			}
		}
		out.Diagnostics, err = explain(ctx, m, states, g, *candidate, l)
		if err != nil {
			return failed(err)
		}
	}
	if err := ctx.Err(); err != nil {
		return failed(err)
	}
	out.Artifact = candidate
	if req.Progress != nil {
		r := checkProgress(ctx, m, v.Checked, *req.Progress, l)
		out.Progress = &r
	}
	return out
}
