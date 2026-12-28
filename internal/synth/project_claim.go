package synth

import (
	"slices"

	"github.com/reoring/go4t/ast"
)

// cofactor restricts the validated decision, not the solved table. Reduce
// both sides of a cut independently: a pinned selector can discard an arm,
// and identical residual arms can discard the entire selector. Share unchanged
// syntax; the frozen tree itself is still needed for replay and proof.
func (d *decisionReader) cofactor(expr ast.Expr, guard cube) ast.Expr {
	m, split := expr.(*ast.Match)
	if !split {
		return expr
	}
	scrut := m.Scrut
	var fixed, test bool
	if f, ok := scrut.(*ast.Field); ok {
		bit := d.stride[f.Name]
		fixed, test = guard.fixed&bit != 0, guard.positive&bit != 0
	} else {
		scrut = d.cofactor(scrut, guard)
		if b, ok := scrut.(*ast.BoolLit); ok {
			fixed, test = true, b.Value
		}
	}
	if fixed {
		if test {
			return d.cofactor(m.Arms[1].Body, guard)
		}
		return d.cofactor(m.Arms[0].Body, guard)
	}

	lo := d.cofactor(m.Arms[0].Body, guard)
	hi := d.cofactor(m.Arms[1].Body, guard)
	if sameTerm(lo, hi) {
		return lo
	}
	if scrut == m.Scrut && lo == m.Arms[0].Body && hi == m.Arms[1].Body {
		return m
	}
	reduced := *m
	reduced.Scrut, reduced.Arms = scrut, slices.Clone(m.Arms)
	reduced.Arms[0].Body, reduced.Arms[1].Body = lo, hi
	return &reduced
}

// Each leaf covers all completions of its free fields. If the property
// reads a field the decision didn't need on this path, split that field too.
// Setting every other free bit to false gives the least original row.
func (d *decisionReader) representatives(root ast.Expr, c cube, rhs int, visit func(int, string) error) error {
	value, bit := d.residual(root, c)
	if bit == 0 {
		if err := visit(c.positive, value); err != nil {
			return err
		}
		if rhs != 0 && c.fixed&rhs == 0 {
			return visit(c.positive|rhs, value)
		}
		return nil
	}
	c.fixed |= bit
	if err := d.representatives(root, c, rhs, visit); err != nil {
		return err
	}
	c.positive |= bit
	return d.representatives(root, c, rhs, visit)
}
