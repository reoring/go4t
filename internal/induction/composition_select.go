package induction

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	engine "github.com/reoring/go4t/verify/induction"
)

func selectComposition(ctx context.Context, sys *System, plan compositionPlan, req Request) ([]engine.Candidate, engine.Selection, []compositionHelper, error) {
	if !req.Automatic && len(req.Candidates) == 0 {
		return nil, engine.Selection{}, nil, nil
	}
	projection, err := projectComposition(plan, req)
	if err != nil {
		return nil, engine.Selection{Bound: err.Error()}, nil, nil
	}
	view, err := compositionSelectionView(sys, plan, req)
	if err != nil {
		return projection.pool, engine.Selection{}, nil, err
	}
	// Do not spend the reachability budget on the synthetic conjunction.
	// Trace only the user's original state and effect predicates on failure.
	obs, err := observeModel(ctx, view, projection.pool, req.Limits, false)
	if err != nil {
		return projection.pool, engine.Selection{}, nil, err
	}
	return projection.pool, obs.Selection, projection.retained(obs.Selection), nil
}

type compositionProjection struct {
	pool   []engine.Candidate
	owners []int // parallel to pool; -1 for explicit or shared templates
}

func projectComposition(plan compositionPlan, req Request) (compositionProjection, error) {
	var p compositionProjection
	positions := make(map[[3]string]int)
	add := func(owner int, names, fields []string) error {
		group, err := engine.Pool(names, fields, len(fields) != 0)
		if err != nil {
			return err
		}
		for _, c := range group {
			key := [3]string{c.ID}
			if len(c.If) == 2 {
				// Overlapping groups can reverse an unordered antecedent pair.
				// Keep the first spelling and expression in the ordered pool.
				a, b := c.If[0], c.If[1]
				key = [3]string{min(a, b), max(a, b), c.Then}
			}
			if i, ok := positions[key]; ok {
				p.owners[i] = -1
				continue
			}
			if len(p.pool) == engine.MaxCandidates {
				return fmt.Errorf("candidate limit exceeded (maximum %d)", engine.MaxCandidates)
			}
			positions[key] = len(p.pool)
			p.pool = append(p.pool, c)
			p.owners = append(p.owners, owner)
		}
		return nil
	}
	if err := add(-1, req.Candidates, nil); err != nil {
		return compositionProjection{}, err
	}
	if req.Automatic {
		for owner, part := range plan.Components {
			fields := append(slices.Clip(part.Owns), part.Reads...)
			if err := add(owner, nil, fields); err != nil {
				return compositionProjection{}, err
			}
		}
	}
	return p, nil
}

func (p compositionProjection) retained(s engine.Selection) []compositionHelper {
	if s.Problem != "" || s.Bound != "" || s.Witness != nil || s.Initial != nil || len(s.Kept) == 0 {
		return nil
	}
	// Kept has been validated as an ordered subset of this exact pool.
	selected := make([]compositionHelper, 0, len(s.Kept))
	for i, c := range p.pool {
		if c.ID == s.Kept[len(selected)] {
			selected = append(selected, compositionHelper{Candidate: c, Owner: p.owners[i]})
			if len(selected) == len(s.Kept) {
				break
			}
		}
	}
	return selected
}

// Keep guarantees fixed during both elimination and subset reduction. Only the
// candidate vocabulary is projected; the driver sees every field and event.
func compositionSelectionView(sys *System, plan compositionPlan, req Request) (*System, error) {
	predicates := []string{sys.Target}
	for _, part := range plan.Components {
		for _, name := range part.Guarantees {
			// The resolved plan has unique providers, but may provide the target.
			if name != sys.Target {
				predicates = append(predicates, name)
			}
		}
	}
	if len(predicates) == 1 {
		return sys, nil
	}
	// The diagnostic driver needs an exported predicate and a fresh local binder.
	target := "composeTarget"
	for canonical, source := range sys.Program.ModuleNames {
		for strings.HasPrefix(canonical, target) || strings.HasPrefix(source, target) {
			target += "_"
		}
	}
	state := compositionPrefix(sys) + "State"
	call := "(" + state + ")"
	files := maps.Clone(req.Files)
	files[sys.ProofFile] = fmt.Appendf(nil, "package %s\nfunc %s(%s State) Bool { %s%s }\n",
		sys.Package, target, state, strings.Join(predicates, call+" && "), call)
	return Load(files, target, req.Candidates, req.Tool)
}
