package nativebind

import (
	"fmt"
	"slices"

	"github.com/reoring/go4t/internal/native"
)

func projectionStage(p *native.Plan, alias string) *native.Stage {
	for i := range p.Stages {
		if p.Stages[i].Alias == alias {
			return &p.Stages[i]
		}
	}
	return nil
}

func (b *binder) projections() error {
	p := b.plan
	if len(p.Projection) == 0 {
		return nil
	}
	b.imports = make(map[string]string)
	for i := range p.Projection {
		q := &p.Projection[i]
		s := projectionStage(p, q.Stage)
		if s == nil {
			return fmt.Errorf("projection %q: unknown stage %q", q.ID, q.Stage)
		}
		var text *string
		switch {
		case q.Fact != "" && q.Expect != "" && q.Preserve == "":
			if !slices.Contains(s.Axes, q.Fact) {
				return fmt.Errorf("projection %q: unknown fact %s.%s", q.ID, q.Stage, q.Fact)
			}
			text = &q.Expect
		case q.Preserve != "" && q.Fact == "" && q.Expect == "":
			text = &q.Preserve
		default:
			return fmt.Errorf("projection %q: expected fact and expect, or preserve", q.ID)
		}
		expr, err := b.boolean(*text)
		if err != nil {
			return fmt.Errorf("projection %q: %w", q.ID, err)
		}
		*text = expr
	}
	p.ProbeImports = b.imports
	return nil
}

// CheckProjectionBudget bounds the complete walk before allocating any row
// representatives. Expect checks need no table; preserve keys on all axes.
func CheckProjectionBudget(p *native.Plan, expected uint64) error {
	const claims, evaluations, slots = 64, 16_000_000, 1_000_000
	k := uint64(len(p.Projection))
	if k == 0 {
		return nil
	}
	if k > claims {
		return fmt.Errorf("%w: more than %d projection claims", ErrLimit, claims)
	}
	if expected > evaluations/k {
		return fmt.Errorf("%w: more than %d projection evaluations", ErrLimit, evaluations)
	}
	remaining := uint64(slots)
	for _, q := range p.Projection {
		if q.Preserve == "" {
			continue
		}
		s := projectionStage(p, q.Stage)
		if s == nil {
			return fmt.Errorf("projection %q: unknown stage %q", q.ID, q.Stage)
		}
		if len(s.Axes) >= 64 {
			return fmt.Errorf("%w: projection stage %s row count overflows uint64", ErrLimit, s.Alias)
		}
		n := min(expected, uint64(1)<<len(s.Axes))
		if n > remaining {
			return fmt.Errorf("%w: more than %d projection representative slots", ErrLimit, slots)
		}
		remaining -= n
	}
	return nil
}
