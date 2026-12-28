package synth

import "github.com/reoring/go4t/ast"

// Search counts visits, independently of the size of the printed script.
const maxProofSearch = 1 << 17

type proofTree struct {
	*emitter
	law    *ast.LawDecl
	pinned map[string]bool
}

// Follow the next eliminator that blocks normalization. A cut's selector
// must reduce to a Bool before the outer match can select a residual tree.
// Keep that match as a continuation, not a copied tree or a new proof fact.
// Each path visits distinct axes, so only a copied RHS needs tracking.
func (p *proofTree) refine(decision ast.Expr, cut *ast.Match, rhs string) (ast.Tactic, error) {
	if p.planned {
		if p.search >= maxProofSearch {
			return nil, analysisError(p.law, "UNKNOWN: proof search limit exceeded (%d) for law %s", maxProofSearch, p.law.Name)
		}
		p.search++ // includes pinned tests and every visit to a shared residual
	}

	var field string
	m, split := decision.(*ast.Match)
	if split {
		if selector, ok := m.Scrut.(*ast.Match); ok && cut == nil {
			return p.refine(selector, m, rhs)
		}
		projection, ok := m.Scrut.(*ast.Field)
		if !ok {
			return nil, p.invalidSelector()
		}
		field = projection.Name
		if want, fixed := p.pinned[field]; fixed {
			// The opposite arm is already excluded by requires. Matching a
			// decided Bool (even with an absurd arm) is not a legal tactic.
			return p.follow(m, want, cut, rhs)
		}
	} else if cut != nil {
		bit, ok := decision.(*ast.BoolLit)
		if !ok {
			return nil, p.invalidSelector()
		}
		return p.follow(cut, bit.Value, nil, rhs)
	} else if rhs != "" {
		// Even a singleton copy can remain neutral after the decision ends.
		field = rhs
	} else {
		// With a literal result, a predicate (including negation or an enum
		// match) also reduces. Only the ordinary checker may accept this refl.
		if p.remaining == 0 {
			return nil, nodeLimit(p.law)
		}
		p.remaining--
		return &ast.TRefl{}, nil
	}

	if field == rhs {
		rhs = ""
	}
	v := p.fields[field]
	typ := v.typ
	if p.planned {
		typ = "Bool" // the planned profile has only Boolean input fields
	}
	values, nodes := p.split(typ)
	if len(values) == 0 || split && len(m.Arms) != len(values) {
		return nil, p.invalidSelector()
	}
	if p.planned {
		nodes++ // projection in addition to its receiver
	}
	if len(values) > p.remaining-nodes { // at least one tactic per arm
		return nil, nodeLimit(p.law)
	}
	p.remaining -= nodes
	arms := make([]ast.TacticArm, len(values))
	for i, value := range values {
		child := decision
		if split {
			child = m.Arms[i].Body
		}
		body, err := p.refine(child, cut, rhs)
		if err != nil {
			return nil, err
		}
		arms[i] = ast.TacticArm{Pat: pattern(value), Body: body}
	}
	if p.planned {
		x := &ast.Ident{Name: p.law.Params[0].Name}
		return &ast.TMatch{Scrut: &ast.Field{X: x, Name: field, Index: -1}, Arms: arms}, nil
	}
	return &ast.TMatch{Var: &ast.Ident{Name: v.name}, Arms: arms}, nil
}

func (p *proofTree) follow(m *ast.Match, value bool, cut *ast.Match, rhs string) (ast.Tactic, error) {
	if len(m.Arms) != 2 {
		return nil, p.invalidSelector()
	}
	i := 0 // the emitter orders Bool arms false, true
	if value {
		i = 1
	}
	return p.refine(m.Arms[i].Body, cut, rhs)
}

func (p *proofTree) invalidSelector() error {
	return analysisError(p.law, "UNKNOWN: cannot refine decision selector for law %s", p.law.Name)
}
