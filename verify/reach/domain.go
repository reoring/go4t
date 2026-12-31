package reach

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

// Domain describes the entire State type, not an exploration frontier. At must
// enumerate each value exactly once in stable order, for 0 <= i < Size. Go
// callers supply that completeness assumption; the compiler derives the axes
// from the checked type. A size above DomainLimit never calls At.
type Domain[S comparable] struct {
	Size int
	At   func(i int) S
}

const DomainLimit = 65_536

type DomainClass string

const (
	DomainValid DomainClass = "DOMAIN_VALID"
	DomainUnsat DomainClass = "DOMAIN_UNSAT"
	Nontrivial  DomainClass = "NONTRIVIAL"
)

// A domain tautology can be useful by construction. Class says nothing about
// whether this predicate expresses the intended requirement.
type DomainResult struct {
	Class   DomainClass `json:"class,omitempty"`
	Checked int         `json:"checked"`
	Hits    int         `json:"hits"`
	Limit   int         `json:"limit"`
}

// Traversal concerns completeness, not satisfaction. In particular, Reach is
// the original plan, without the independent, unconditional Safety check.
type VacuityReport struct {
	Traversal   verify.Verdict `json:"traversal"`
	Reason      string         `json:"reason,omitempty"`
	Reach       Report         `json:"reach"`
	Safety      Result         `json:"safety"`
	Domain      DomainResult   `json:"domain"`
	Sensitivity *Sensitivity   `json:"sensitivity,omitempty"`
}

func (r VacuityReport) Success() bool {
	return r.Traversal == verify.Exhaustive && r.Domain.Class != "" && r.Reach.Success() && r.Safety.Status == Satisfied
}

var errDomainLimit = errors.New("vacuity domain limit")

// Index by value rather than ordinal so omitted destinations cannot silently
// become extra domain members. The bit records baseline reachability later.
func (d Domain[S]) index(ctx context.Context, initial S, observe func(S)) (map[S]bool, error) {
	if d.Size > DomainLimit {
		return nil, errDomainLimit
	}
	if d.Size <= 0 || d.At == nil {
		return nil, errors.New("expected nonempty State domain")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !reflect.ValueOf(initial).Comparable() {
		return nil, errors.New("expected comparable initial state")
	}
	index := make(map[S]bool, d.Size)
	for i := range d.Size {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := d.At(i)
		if !reflect.ValueOf(s).Comparable() || s != s {
			return nil, fmt.Errorf("invalid domain state at index %d", i)
		}
		if _, exists := index[s]; exists {
			return nil, fmt.Errorf("duplicate domain state at index %d", i)
		}
		index[s] = false
		if observe != nil {
			observe(s)
		}
	}
	if _, ok := index[initial]; !ok {
		return nil, errors.New("initial state outside domain")
	}
	index[initial] = true
	return index, nil
}

// AnalyzeVacuity measures the invariant on both the original graph and the
// whole type. The state and depth limits apply to each graph, not the type.
// Timeout and cancellation cover the entire analysis. Only complete mutant
// searches contribute to sensitivity counts; they do not change Reach.
func AnalyzeVacuity[S comparable](ctx context.Context, p *Plan[S], m temporal.Model[S], domain Domain[S], invariant func(S) bool, limits verify.Limits, sensitivity bool) VacuityReport {
	r := VacuityReport{Domain: DomainResult{Limit: DomainLimit}}
	if ctx == nil || p == nil || len(p.sites) == 0 || invariant == nil {
		r.Traversal, r.Reason = verify.Unsupported, "expected context, nonempty reach plan and invariant"
		return r
	}
	if limits.Depth < -1 || limits.States < 0 || limits.Timeout < 0 {
		r.Traversal, r.Reason = verify.Unsupported, "invalid reach limits"
		return r
	}
	if limits.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limits.Timeout)
		defer cancel()
	}
	if sensitivity {
		r.Sensitivity = newSensitivity(p)
	}
	// Use one BFS and its witness replay. NewPlan reserves the empty label,
	// so this private state site cannot shadow a declared obligation.
	plan := *p
	plan.sites = append(slices.Clip(p.sites), Site[S]{Kind: Always, Check: invariant})
	plan.groups = maps.Clone(p.groups)
	plan.groups[""] = append(slices.Clip(p.groups[""]), len(p.sites))
	index, domainErr := domain.index(ctx, m.Initial, func(s S) {
		if invariant(s) {
			r.Domain.Hits++
		}
		r.Domain.Checked++
	})
	// A malformed domain isn't a valid input to either traversal. A large
	// but otherwise valid type can still support a bounded baseline graph.
	if domainErr != nil && !errors.Is(domainErr, errDomainLimit) && ctx.Err() == nil {
		r.Traversal, r.Reason = verify.Unsupported, domainErr.Error()
		return r
	}
	// A caller-supplied step might escape the declared type. Even with no
	// explicit graph limit that error must not start an unbounded search.
	if limits.States == 0 {
		limits.States = DomainLimit
	}
	if domainErr == nil {
		limits.States = min(limits.States, domain.Size)
	}
	base := m
	missing := false
	if domainErr == nil && m.Step != nil {
		base.Step = func(s S, i int) S {
			next := m.Step(s, i)
			if reached, ok := index[next]; !ok {
				missing = true
			} else if !reached {
				index[next] = true
			}
			return next
		}
	}
	r.Reach = Search(ctx, &plan, base, limits)
	r.Safety = r.Reach.Sites[""]
	delete(r.Reach.Sites, "")
	r.Traversal, r.Reason = r.Reach.Traversal, r.Reach.Reason
	if missing {
		domainErr = errors.New("reach destination outside domain")
	}
	if domainErr != nil {
		r.Traversal, r.Reason = verify.Unsupported, domainErr.Error()
		if errors.Is(domainErr, errDomainLimit) || ctx.Err() != nil {
			r.Traversal = verify.Bounded
		}
		return r
	}
	if err := ctx.Err(); err != nil {
		r.Traversal, r.Reason = verify.Bounded, err.Error()
		return r
	}
	switch r.Domain.Hits {
	case 0:
		r.Domain.Class = DomainUnsat
	case domain.Size:
		r.Domain.Class = DomainValid
	default:
		r.Domain.Class = Nontrivial
	}
	if sensitivity && r.Traversal == verify.Exhaustive {
		r.Traversal, r.Reason = measureEdits(ctx, &plan, m, domain, index, limits, r.Reach.States, r.Sensitivity)
	}
	return r
}
