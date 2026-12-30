package abstraction

import (
	"context"
	"errors"
	"time"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// CheckProgress checks the requested fairness, not the declarations in Plan.
// Search counts are for the quotient, but all returned witnesses are concrete.
// An explicit Replay is already concrete: never repair a nonclosing replay.
func CheckProgress[S comparable](ctx context.Context, m Model[S], checked *CheckedModel, opts temporal.Options, l Limits) temporal.Result {
	return boundProgress(ctx, m, checked, opts, l, nil)
}

// A CheckedModel contains no identity for Go closures or their captured data.
// Public callers must establish correspondence to this particular model, even
// for a search that might return no witnesses at all.
func boundProgress[S comparable](ctx context.Context, m Model[S], checked *CheckedModel, opts temporal.Options, l Limits, abstract *temporal.Lasso) temporal.Result {
	r := temporal.Result{Fairness: opts.Fairness}
	if ctx == nil || checked == nil {
		return progressFailed(r, errors.New("progress requires a context and checked model"))
	}
	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return progressFailed(r, err)
	}
	v := Validate(ctx, m, checked.artifact, l)
	if v.Checked == nil {
		// A failed correspondence is not a progress counterexample.
		r.Verdict, r.Reason = verify.Unsupported, v.Reason
		if v.Exactness == verify.Bounded || v.Minimality == verify.Bounded {
			r.Verdict = verify.Bounded
		}
		return r
	}
	return progressQuery(ctx, m, v.Checked, opts, l, abstract)
}

// Run has just validated this binding under its overall deadline.
func checkProgress[S comparable](ctx context.Context, m Model[S], checked *CheckedModel, opts temporal.Options, l Limits) temporal.Result {
	return progressQuery(ctx, m, checked, opts, l, nil)
}

func progressQuery[S comparable](ctx context.Context, m Model[S], checked *CheckedModel, opts temporal.Options, l Limits, abstract *temporal.Lasso) temporal.Result {
	r := temporal.Result{Fairness: opts.Fairness}
	if err := ctx.Err(); err != nil {
		return progressFailed(r, err)
	}
	a := checked.artifact
	if a.Plan.Progress == "" {
		return progressFailed(r, errors.New("abstraction does not preserve progress"))
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	if abstract != nil {
		opts.Replay, opts.Candidates = abstract, a.Plan.Candidates
	}
	// Reject an oversized supplied word before replay. Extra copies needed
	// for concrete closure are charged with the rest of the evidence below.
	if word := opts.Replay; word != nil && l.LiftSteps > 0 && len(word.Loop) > l.LiftSteps-len(word.Prefix) {
		return progressFailed(r, errLiftSteps)
	}
	if opts.Replay != nil && abstract == nil {
		return progressCheck(ctx, progressSource(m), opts)
	}
	r = progressCheck(ctx, progressGraph(a.Quotient), opts)
	if r.Witness != nil || r.Suggestion != nil && (r.Suggestion.Impossible != nil || len(r.Suggestion.Weakened) != 0) {
		if err := liftEvidence(ctx, m, a, &r, opts.Candidates, l.LiftSteps); err != nil {
			return progressFailed(r, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return progressFailed(r, err)
	}
	return r
}

func progressFailed(r temporal.Result, err error) temporal.Result {
	r.Verdict, r.Reason = failure(err), err.Error()
	r.Witness, r.Suggestion = nil, nil
	return r
}

// temporal.Check takes a duration, not a context. Pass the remaining time,
// not a fresh timeout for each witness. Never accept a result after cancellation.
func progressCheck[S comparable](ctx context.Context, m temporal.Model[S], opts temporal.Options) temporal.Result {
	r := temporal.Result{Fairness: opts.Fairness}
	if err := ctx.Err(); err != nil {
		return progressFailed(r, err)
	}
	if deadline, ok := ctx.Deadline(); ok && opts.Timeout >= 0 {
		opts.Timeout = time.Until(deadline)
		if opts.Timeout <= 0 {
			return progressFailed(r, context.DeadlineExceeded)
		}
	}
	r = temporal.Check(m, opts)
	if err := ctx.Err(); err != nil {
		return progressFailed(r, err)
	}
	return r
}

func progressGraph(g Graph) temporal.Model[int] {
	return temporal.Model[int]{
		Names:   g.Events,
		Trigger: func(i int) bool { return g.Rows[i].Label.Trigger },
		Goal:    func(i int) bool { return g.Rows[i].Label.Goal },
		Enabled: func(i, e int) bool { return g.Rows[i].Label.Enabled[e] },
		Allowed: func(i, e int) bool { _, ok := g.Rows[i].Edge(e); return ok },
		Step:    func(i, e int) int { edge, _ := g.Rows[i].Edge(e); return edge.To },
		Taken:   func(i, e, _ int) bool { edge, _ := g.Rows[i].Edge(e); return edge.Taken },
	}
}

func progressSource[S comparable](m Model[S]) temporal.Model[S] {
	// Validate has checked explicit enabledness everywhere. Derive it afresh
	// on replay from the original allowedness and credit, not the quotient.
	t := temporal.Model[S]{
		Initial: m.Initial, Names: m.Events, Allowed: m.Allowed, Step: m.Step,
		Trigger: func(s S) bool { return m.Label(s).Trigger },
		Goal:    func(s S) bool { return m.Label(s).Goal },
	}
	if m.Output != nil {
		t.Taken = func(s S, e int, next S) bool { return m.Output(s, e, next).Taken }
	}
	return t
}
