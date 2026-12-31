package reach

import (
	"context"
	"errors"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/temporal"
)

const (
	EditLimit = 4096
	// Bound even sparse tables: Search must consider disallowed events too.
	SensitivityWorkLimit = 4_194_304
)

var ErrSensitivityLimit = errors.New("sensitivity edit or table work limit")

// DestinationEdit changes just one admitted cell. Event indexes Model.Names.
type DestinationEdit[S comparable] struct {
	From          S
	Event         int
	Before, After S
}

// VisitEdits streams every single-destination replacement, including cells at
// unreachable sources. It preserves Allowed, Taken and Enabled; a monitor can
// evaluate each mutant independently. Model callbacks and the domain must be
// stable. A visit error stops enumeration. ErrSensitivityLimit means incomplete.
func VisitEdits[S comparable](ctx context.Context, m temporal.Model[S], domain Domain[S], visit func(DestinationEdit[S], temporal.Model[S]) error) error {
	if ctx == nil || visit == nil {
		return errors.New("missing context or destination edit visitor")
	}
	if _, err := alphabet(&Plan[S]{}, m); err != nil {
		return err
	}
	index, err := domain.index(ctx, m.Initial, nil)
	if err != nil {
		return err
	}
	return visitEdits(ctx, m, domain, index, visit)
}

func visitEdits[S comparable](ctx context.Context, m temporal.Model[S], domain Domain[S], index map[S]bool, visit func(DestinationEdit[S], temporal.Model[S]) error) error {
	n := domain.Size
	if len(m.Names) == 0 {
		return ctx.Err()
	}
	// Charge one table scan plus one full potential graph per edit, without
	// multiplying dimensions that could overflow or building a mutant table.
	remaining := min(EditLimit, SensitivityWorkLimit/n/len(m.Names)-1)
	if remaining < 0 {
		return ErrSensitivityLimit
	}
	for row := range n {
		from := domain.At(row)
		for event := range m.Names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if m.Allowed != nil && !m.Allowed(from, event) {
				continue
			}
			if remaining < n-1 {
				return ErrSensitivityLimit
			}
			remaining -= n - 1
			before := m.Step(from, event)
			if _, ok := index[before]; !ok {
				return errors.New("table destination outside domain")
			}
			for i := range n {
				if err := ctx.Err(); err != nil {
					return err
				}
				after := domain.At(i)
				if before == after {
					continue
				}
				mutant := m
				mutant.Step = func(s S, e int) S {
					if s == from && e == event {
						return after
					}
					return m.Step(s, e)
				}
				if err := visit(DestinationEdit[S]{from, event, before, after}, mutant); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}

// Each counter counts mutants, not states or edges. Active means the guard
// selected an observation, even if Check failed or Taken denied edge credit.
type SiteSensitivity struct {
	Active   int `json:"active"`
	Hit      int `json:"hit"`
	Vacuous  int `json:"vacuous"`
	Violated int `json:"violated"`
}

type Sensitivity struct {
	Limit             int                        `json:"limit"`
	WorkLimit         int                        `json:"work_limit"`
	Edits             int                        `json:"edits"`
	ReachedDifference int                        `json:"reached_difference"`
	ChangedReachSet   int                        `json:"changed_reach_set"`
	SafeSatisfied     int                        `json:"safe_satisfied"`
	SafeViolated      int                        `json:"safe_violated"`
	Sites             map[string]SiteSensitivity `json:"sites"`
}

func newSensitivity[S any](p *Plan[S]) *Sensitivity {
	s := &Sensitivity{Limit: EditLimit, WorkLimit: SensitivityWorkLimit, Sites: make(map[string]SiteSensitivity, len(p.sites))}
	for _, site := range p.sites {
		s.Sites[site.Name] = SiteSensitivity{}
	}
	return s
}

func measureEdits[S comparable](ctx context.Context, p *Plan[S], m temporal.Model[S], domain Domain[S], index map[S]bool, limits verify.Limits, states uint64, counts *Sensitivity) (verify.Verdict, string) {
	verdict := verify.Exhaustive
	err := visitEdits(ctx, m, domain, index, func(edit DestinationEdit[S], mutant temporal.Model[S]) error {
		r := Search(ctx, p, mutant, limits)
		if r.Traversal != verify.Exhaustive {
			verdict = r.Traversal
			return errors.New(r.Reason)
		}
		counts.Edits++
		// A shortest prefix to From never uses an outgoing edge of From. It
		// reaches the same cell on both sides, whether or not Taken credits it.
		if index[edit.From] {
			counts.ReachedDifference++
			// If After was already reachable the new set can only shrink. If
			// not, even equal cardinalities conceal a change of membership.
			if !index[edit.After] || r.States != states {
				counts.ChangedReachSet++
			}
		}
		if r.Sites[""].Status == Violated {
			counts.SafeViolated++
		} else {
			counts.SafeSatisfied++
		}
		for name, site := range counts.Sites {
			v := r.Sites[name]
			if v.Checks != 0 {
				site.Active++
			}
			if v.Hits != 0 {
				site.Hit++
			}
			switch v.Status {
			case Vacuous, Optional:
				site.Vacuous++
			case Violated:
				site.Violated++
			}
			counts.Sites[name] = site
		}
		return nil
	})
	if err == nil {
		return verify.Exhaustive, ""
	}
	if verdict == verify.Exhaustive {
		verdict = verify.Unsupported
		if errors.Is(err, ErrSensitivityLimit) || ctx.Err() != nil {
			verdict = verify.Bounded
		}
	}
	return verdict, err.Error()
}
