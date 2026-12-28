package synth

import (
	"math/bits"
	"strings"

	"github.com/reoring/go4t/ast"
)

// A permission arm is checked by analysis. Stop at the first unresolved
// operand: even x || true stays neutral in the checker until x is known.
func (d *decisionReader) permission(expr ast.Expr, c cube) (bool, int) {
	switch x := expr.(type) {
	case *ast.BoolLit:
		return x.Value, 0
	case *ast.Field:
		bit := d.stride[x.Name]
		return c.positive&bit != 0, bit &^ c.fixed
	case *ast.Unary:
		value, bit := d.permission(x.X, c)
		return !value, bit
	case *ast.Binary:
		left, bit := d.permission(x.L, c)
		if bit != 0 || x.Op == "&&" && !left || x.Op == "||" && left {
			return left, bit
		}
		return d.permission(x.R, c)
	}
	panic("unreachable: invalid permission arm")
}

func (e *emitter) relationProof(t *Table, d *decisionReader, law *ast.LawDecl, plan claimPlan, r *ObligationReport, generate bool) (*ast.ProofDecl, error) {
	root := d.root
	var err error
	r.Premises, r.Examined = plan.guard.count(len(t.Results)), 0
	r.Input, r.Expected, r.Actual = nil, "", ""
	var arms map[string]ast.Expr
	if plan.predicate != nil {
		m := plan.predicate.Body.Result.(*ast.Match)
		arms = make(map[string]ast.Expr, len(m.Arms))
		for _, arm := range m.Arms {
			arms[arm.Pat.(*ast.PCtor).Name] = arm.Body
		}
	}

	// Refine the original binder, not a product of the individual calls.
	// Earlier tuple components have already reduced to their expected values
	// throughout this cube. A write pins a test only for the current call.
	first := len(t.Results)
	var steps []int
	var visit func(cube, int)
	visit = func(c cube, call int) {
		var bit int
		for ; call < len(plan.updates); call++ {
			var value string
			value, bit = d.residual(root, c.overlay(plan.updates[call]))
			if bit != 0 {
				break
			}
			var ok bool
			if arms != nil {
				ok, bit = d.permission(arms[value], c)
				if bit != 0 {
					break
				}
			} else {
				ok = value == plan.expected[call]
			}
			if !ok {
				// Every completion fails. Traversal order need not be row
				// order; setting all remaining fields false minimizes this row.
				first = min(first, c.positive)
				break
			}
		}
		// Record just one preorder refinement trace (zero means refl). A
		// proof limit must not mask a counterexample in the remaining cubes.
		if generate && first == len(t.Results) && err == nil {
			if e.search >= maxProofSearch {
				err = analysisError(law, "UNKNOWN: proof search limit exceeded (%d) for law %s", maxProofSearch, law.Name)
			} else {
				e.search++
				steps = append(steps, bit)
			}
		}
		if bit == 0 {
			r.Examined++
			return
		}
		c.fixed |= bit
		visit(c, call)
		c.positive |= bit
		visit(c, call)
	}
	visit(plan.guard, 0)
	if first < len(t.Results) {
		expected, actual := "true", "false"
		if arms == nil {
			// A failing prefix was enough to refute the tuple. Recover all
			// components on the least original row for ordinary ground replay.
			row := cube{fixed: -1, positive: first}
			values := make([]string, len(plan.updates))
			for i, update := range plan.updates {
				values[i], _ = d.residual(root, row.overlay(update))
			}
			expected = "(" + strings.Join(plan.expected, ", ") + ")"
			actual = "(" + strings.Join(values, ", ") + ")"
		}
		return nil, reportCounterexample(t, root, law, r, first, expected, actual)
	}
	if !generate || err != nil {
		return nil, err
	}
	return e.relationScript(law, steps, r.Examined)
}

// Preflight the entire script before allocating tactics. Every internal
// node is a two-arm projection match; leaves each print one refl.
func (e *emitter) relationScript(law *ast.LawDecl, steps []int, leaves int) (*ast.ProofDecl, error) {
	values, split := e.split("Bool")
	nodes := 1 + len(law.Params) + (split+1)*(len(steps)-leaves) + leaves
	if nodes > e.remaining {
		return nil, nodeLimit(law)
	}
	e.remaining -= nodes
	var build func() ast.Tactic
	build = func() ast.Tactic {
		bit := steps[0]
		steps = steps[1:]
		if bit == 0 {
			return &ast.TRefl{}
		}
		axis := e.Axes[len(e.Axes)-bits.Len(uint(bit))]
		x := &ast.Ident{Name: law.Params[0].Name}
		m := &ast.TMatch{Scrut: &ast.Field{X: x, Name: axis.Field, Index: -1}, Arms: make([]ast.TacticArm, len(values))}
		for i, value := range values {
			m.Arms[i] = ast.TacticArm{Pat: pattern(value), Body: build()}
		}
		return m
	}
	return &ast.ProofDecl{Name: law.Name, Inline: true, Body: build()}, nil
}
