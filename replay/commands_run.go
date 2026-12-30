package replay

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/internal/contract"
	c "github.com/reoring/go4t/verify/conformance"
)

// CommandResult separates the executable graph denominators from successful
// applications. Executed counts applications with repetition; ExecutedProduct
// and ExecutedQuotient count distinct edges. Coverage retains Conform's model
// edge counters, command attempts and directly observed comparisons.
type CommandResult struct {
	ConformanceResult
	Product          int `json:"product"`
	Quotient         int `json:"quotient"`
	Executed         int `json:"executed"`
	ExecutedProduct  int `json:"executed_product"`
	ExecutedQuotient int `json:"executed_quotient"`
}

// ConformCommands rechecks the suite pin, plan build, ordered commands and
// every capability rule before the first reset. Leave plan.Expand nil for a
// stateful capability. If provided, it must agree with the generated rules.
// Plan.Timeout covers preflight and all paths. A match is only TESTED on
// these histories and checkpoints; intermediate states are not observed.
func ConformCommands[T any, Q comparable](ctx context.Context, suite *c.Suite, plan Plan[T], adapter Adapter[T], generated *CommandPlan[Q]) (CommandResult, error) {
	r := CommandResult{ConformanceResult: ConformanceResult{Outcome: Invalid}}
	if ctx == nil || missing(adapter) || plan.Timeout <= 0 || generated == nil || len(generated.rows) == 0 {
		return r, errors.New("conform commands requires a context, adapter, positive timeout and checked command plan")
	}
	ctx, cancel := context.WithTimeout(ctx, plan.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		r.Outcome = Inconclusive
		return r, err
	}
	p := *generated
	if p.cap.SuiteDigest != plan.SuiteDigest || p.cap.PlanBuild != plan.PlanBuild || !slices.Equal(p.cap.Commands, plan.Commands) {
		return r, errors.New("command plan differs from pinned suite, build or alphabet")
	}
	subject, err := validateBoundary(suite, plan, p.cap.Expand == nil)
	if err != nil {
		return r, err
	}
	r.Subject, r.SuiteDigest = contract.Fingerprint("go4t-commands-v1", subject), suite.Digest
	r.Coverage.Model = suite.Counts
	r.Product, r.Quotient = p.counts.Transitions, p.counts.Edges
	// No mutable caller data (including the suite) is used after this point.
	if err := p.preflight(ctx, plan.Expand); err != nil {
		if ctx.Err() != nil {
			r.Outcome = Inconclusive
			return r, ctx.Err()
		}
		return r, err
	}
	index := p.commandIndex()
	mapped := make(map[CommandOrigin]*edgeProgress)
	product := make(map[*conformStep]stepKey, r.Product)
	quotient := make(map[stepKey]bool, r.Quotient)
	traces, err := assembleTraces(ctx, p.paths, p.rows[0].Observation, &r.ConformanceResult, func(from int, cmd string) (*conformStep, error) {
		row := p.rows[from]
		e := row.edge(index[cmd])
		step := &conformStep{command: cmd, fault: e.Expansion.Fault, digest: stepDigest(cmd, e.Expansion), to: e.To, want: e.Expected, edges: make([]*edgeProgress, len(e.Detail))}
		for i, origin := range e.Detail {
			if mapped[origin] == nil {
				mapped[origin] = new(edgeProgress)
			}
			step.edges[i] = mapped[origin]
		}
		key := stepKey{row.Class, cmd}
		product[step], quotient[key] = key, true
		return step, nil
	})
	if err != nil {
		r.Outcome = Inconclusive
		return r, err
	}
	if len(product) != r.Product || len(quotient) != r.Quotient {
		return r, errors.New("incomplete command cover")
	}
	r.Coverage.Mapped = len(mapped)
	r.ConformanceResult, err = executeTraces(ctx, adapter, plan.Project, traces, r.ConformanceResult, func(step *conformStep) {
		r.Executed++
		if key, first := product[step]; first {
			delete(product, step)
			r.ExecutedProduct++
			if quotient[key] {
				delete(quotient, key)
				r.ExecutedQuotient++
			}
		}
	})
	return r, err
}

// The private product already binds each origin, successor row and expected
// observation to the validated suite. With that exact suite, reproducing the
// enabled domain, word, extra evidence and successor Q fixes every edge.
func (p *CommandPlan[Q]) preflight(ctx context.Context, expand func(int, string) (Expansion, bool)) error {
	if p.cap.Expand == nil && expand == nil {
		return ctx.Err()
	}
	for i, row := range p.rows {
		for event, cmd := range p.cap.Commands {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := row.edge(event)
			if p.cap.Expand != nil {
				next, step, allowed := p.cap.Expand(row.State, row.Capability, cmd)
				if !e.matches(step, allowed) || allowed && next != p.rows[e.To].Capability {
					return fmt.Errorf("product row %d command %q: capability changed", i, cmd)
				}
			}
			if expand != nil {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !e.matches(expand(row.State, cmd)) {
					return fmt.Errorf("product row %d command %q: plan expansion differs", i, cmd)
				}
			}
		}
	}
	return ctx.Err()
}

func (e *CommandEdge) matches(x Expansion, allowed bool) bool {
	if e == nil || !allowed {
		return (e != nil) == allowed
	}
	want := e.Expansion
	return want.Fault == x.Fault && slices.Equal(want.Events, x.Events) && slices.Equal(want.Additional, x.Additional) &&
		(want.Cost == x.Cost || want.Cost != nil && x.Cost != nil && *want.Cost == *x.Cost)
}
