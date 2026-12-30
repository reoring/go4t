package conformance

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/reoring/go4t/verify"
)

// Refine checks a finite relation, not an implementation. All callbacks must
// be pure, deterministic and terminating. Both safety predicates are required.
// States and Edges bound distinct detail states and enabled detail edges;
// Depth bounds the length of a detail prefix including its last command.
// Steps bounds the total number of abstract events in the checked expansions.
// Replay does not charge these limits again. Limits are inclusive; zero means
// unlimited except for Depth (-1 unlimited). Timeout includes concrete replay.
func Refine[D, A comparable](ctx context.Context, relation Refinement[D, A], limits Limits) RefinementResult {
	var out RefinementResult
	if limits.States < 0 || limits.Edges < 0 || limits.Depth < -1 || limits.Steps < 0 || limits.Timeout < 0 {
		return out.stop(verify.Unsupported, "invalid refinement limits")
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	r := &relation
	if r.Project == nil || r.Expand == nil || r.SafeDetail == nil || r.SafeAbstract == nil ||
		!refinementModel(&r.Detail) || !refinementModel(&r.Abstract) {
		return out.stop(verify.Unsupported, "invalid refinement model or relation")
	}
	if err := ctx.Err(); err != nil {
		return out.failed(err)
	}
	initial := refinementPair[D, A]{r.Detail.Initial, r.Abstract.Initial}
	out.States = 1
	if diff, err := r.initial(&initial); err != nil {
		return out.failed(err)
	} else if diff.Kind != "" {
		return r.confirm(ctx, out, nil, initial, diff)
	}

	type node struct {
		state       refinementPair[D, A]
		parent, via int
	}
	queue := []node{{state: initial}}
	seen := map[D]bool{initial.detail: true}
	projected := map[A]bool{initial.abstract: true}
	out.Projections = 1
	remaining := limits.Steps
	for head, end, depth := 0, 1, 0; head < len(queue); head++ {
		if head == end {
			end, depth = len(queue), depth+1
		}
		from := queue[head].state
		for cmd := range r.Detail.Events {
			if err := ctx.Err(); err != nil {
				return out.failed(err)
			}
			if r.Detail.Allowed != nil && !r.Detail.Allowed(from.detail, cmd) {
				continue
			}
			if depth == limits.Depth {
				return out.stop(verify.Bounded, "depth limit")
			}
			if limits.Edges > 0 && out.Transitions == limits.Edges {
				return out.stop(verify.Bounded, "edge limit")
			}
			events := r.Expand(from.abstract, cmd)
			if limits.Steps > 0 {
				if len(events) > remaining {
					return out.stop(verify.Bounded, "step limit")
				}
				remaining -= len(events)
			}
			to := from
			diff, err := r.advance(ctx, &to, cmd, events)
			if err != nil {
				return out.failed(err)
			}
			out.Transitions++
			if len(events) == 0 {
				out.Stutters++
			} else if len(events) > 1 {
				out.Groups++
			}
			if diff.Kind != "" {
				path := make([]int, depth+1)
				path[depth] = cmd
				for at, i := head, depth; i > 0; i-- {
					path[i-1] = queue[at].via
					at = queue[at].parent
				}
				return r.confirm(ctx, out, path, to, diff)
			}
			// A self-loop can still have undeclared effects. Only merge
			// after comparing the edge, and never merge by projection.
			if seen[to.detail] {
				continue
			}
			if len(queue) == limits.States {
				return out.stop(verify.Bounded, "state limit")
			}
			seen[to.detail], projected[to.abstract] = true, true
			queue = append(queue, node{to, head, cmd})
			out.States, out.Projections = len(queue), len(projected)
		}
	}
	if err := ctx.Err(); err != nil {
		return out.failed(err)
	}
	out.Verdict = verify.Exhaustive
	return out
}

func refinementModel[S comparable](m *Model[S]) bool {
	if !validState[S]() || m.Step == nil || m.Observe == nil || len(m.Events) == 0 {
		return false
	}
	seen := make(map[string]bool, len(m.Events))
	for _, name := range m.Events {
		if strings.TrimSpace(name) == "" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

type refinementPair[D, A comparable] struct {
	detail   D
	abstract A
}

var (
	errUnsafeReference = errors.New("unsafe abstract state")
	errBadExpansion    = errors.New("invalid or disabled abstract event")
	errExpansionCost   = errors.New("abstract cost overflow")
)

func (r *Refinement[D, A]) initial(p *refinementPair[D, A]) (Difference, error) {
	if !r.SafeAbstract(p.abstract) {
		return Difference{}, errUnsafeReference
	}
	return r.compare(p, "initial", Observation{State: r.Abstract.Observe(p.abstract)}, Observation{})
}

// Compute the entire reference step before executing the detail command.
// As in Suite.Advance, a budget requires a cost on every event in a nonempty
// expansion. Intermediate states have a safety check but no detail boundary.
func (r *Refinement[D, A]) advance(ctx context.Context, p *refinementPair[D, A], cmd int, events []int) (Difference, error) {
	var want, got Observation
	var cost uint64
	budgeted := len(events) > 0 && r.Abstract.Checkpoints != nil
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return Difference{}, err
		}
		before := p.abstract
		if event < 0 || event >= len(r.Abstract.Events) || r.Abstract.Allowed != nil && !r.Abstract.Allowed(before, event) {
			return Difference{}, errBadExpansion
		}
		p.abstract = r.Abstract.Step(before, event)
		if !r.SafeAbstract(p.abstract) {
			return Difference{}, errUnsafeReference
		}
		if r.Abstract.Checkpoints != nil {
			marks, calls := r.Abstract.Checkpoints(before, event, p.abstract)
			if len(want.Marks) == 0 {
				// Never append into storage owned by a model callback.
				want.Marks = marks[:len(marks):len(marks)]
			} else {
				want.Marks = append(want.Marks, marks...)
			}
			if calls == nil {
				budgeted = false
			} else if *calls > math.MaxUint64-cost {
				return Difference{}, errExpansionCost
			} else {
				cost += *calls
			}
		}
	}
	if budgeted {
		want.Cost = &cost
	}
	want.State = r.Abstract.Observe(p.abstract)
	if err := ctx.Err(); err != nil {
		return Difference{}, err
	}
	before := p.detail
	p.detail = r.Detail.Step(before, cmd)
	if r.Detail.Checkpoints != nil {
		got.Marks, got.Cost = r.Detail.Checkpoints(before, cmd, p.detail)
	}
	return r.compare(p, r.Detail.Events[cmd], want, got)
}

func (r *Refinement[D, A]) compare(p *refinementPair[D, A], op string, want, got Observation) (Difference, error) {
	if r.Project(p.detail) != p.abstract {
		return Difference{Kind: "PROJECTION_MISMATCH", Operation: op}, nil
	}
	if !r.SafeDetail(p.detail) {
		return Difference{Kind: "SAFETY_REFLECTION", Operation: op}, nil
	}
	got.State = r.Detail.Observe(p.detail)
	return Compare(want, got)
}

// Re-execute both models from their initial values without using BFS rows.
// A changed endpoint, earlier difference or unavailable input is not evidence.
func (r *Refinement[D, A]) confirm(ctx context.Context, out RefinementResult, path []int, end refinementPair[D, A], failure Difference) RefinementResult {
	const changed = "refinement difference did not reproduce"
	p := refinementPair[D, A]{r.Detail.Initial, r.Abstract.Initial}
	if err := ctx.Err(); err != nil {
		return out.failed(err)
	}
	diff, err := r.initial(&p)
	for _, cmd := range path {
		if interrupted := ctx.Err(); interrupted != nil {
			return out.failed(interrupted)
		}
		if err != nil || diff.Kind != "" || r.Detail.Allowed != nil && !r.Detail.Allowed(p.detail, cmd) {
			return out.stop(verify.Unknown, changed)
		}
		diff, err = r.advance(ctx, &p, cmd, r.Expand(p.abstract, cmd))
	}
	if err := ctx.Err(); err != nil {
		return out.failed(err)
	}
	if err != nil || diff != failure || p != end {
		return out.stop(verify.Unknown, changed)
	}
	names := make([]string, len(path))
	for i, cmd := range path {
		names[i] = r.Detail.Events[cmd]
	}
	out.Verdict, out.Path, out.Difference = verify.Counterexample, &names, failure
	return out
}

func (out RefinementResult) failed(err error) RefinementResult {
	switch err {
	case context.Canceled, context.DeadlineExceeded:
		return out.stop(verify.Bounded, err.Error())
	case errBadExpansion, errExpansionCost:
		return out.stop(verify.Unsupported, err.Error())
	default:
		return out.stop(verify.Unknown, err.Error())
	}
}

func (out RefinementResult) stop(v verify.Verdict, reason string) RefinementResult {
	out.Verdict, out.Reason = v, reason
	return out
}
