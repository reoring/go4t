package laws

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// Only projections of the original parameter and variables introduced by our
// record pattern are in scope. A residual match may bind names of its own.
func (s *symbolicSearch) field(t *term) (ast.Expr, types.Type) {
	if s.fields == nil && t.kind == "field" && t.ctor == s.ctor && t.args[0] == s.state.value {
		x := &ast.Ident{Name: s.state.value.name}
		return &ast.Field{X: x, Name: s.ctor.FieldNames[t.index], Index: -1}, types.Unalias(s.ctor.Fields[t.index])
	}
	if t.kind == "var" && s.solutions[t.id] == nil {
		for i, field := range s.fields {
			if field.id == t.id {
				return &ast.Ident{Name: field.name}, types.Unalias(s.ctor.Fields[i])
			}
		}
	}
	return nil, nil
}

// Follow the eliminator blocking reduction, not record declaration order.
// For a match on a known event it may be the guard rather than the scrutinee.
func (s *symbolicSearch) discriminator(t *term) (*symbolicSplit, error) {
	switch t.kind {
	case "lambda":
		return nil, nil
	case "if":
		return s.discriminator(t.args[0])
	case "match":
		d, err := s.discriminator(t.args[0])
		if err != nil || d != nil || len(t.arms) == 0 {
			return d, err
		}
		return s.discriminator(t.arms[0].guard)
	case "field", "var":
		if expr, typ := s.field(t); expr != nil && typ != types.Int && s.assume(t) == t {
			return &symbolicSplit{t, typ, expr}, nil
		}
	case "primitive":
		// scalarComparison already orients >, >=, <= and != using <,
		// == and negation. Keep those operands, including wrapping sums.
		if f, ok := comparisonFact(t); ok && f.domain == "Int" {
			a, err := s.integerExpr(f.a)
			if err != nil {
				return nil, err
			}
			b, err := s.integerExpr(f.b)
			if err != nil {
				return nil, err
			}
			if a != nil && b != nil {
				value, err := s.normal(t)
				if err != nil || value.kind == "bool" {
					return nil, err
				}
				return &symbolicSplit{value, types.Bool, &ast.Binary{Op: f.op, L: a, R: b}}, nil
			}
		}
	}
	for _, arg := range t.args {
		if d, err := s.discriminator(arg); err != nil || d != nil {
			return d, err
		}
	}
	return nil, nil
}

// Read back the normalizer's polynomial as ordinary source arithmetic. An
// atom we cannot name (e.g. an open conditional) must be refined first. Charge
// expansion of powers: a small term need not have a small source spelling.
func (s *symbolicSearch) integerExpr(t *term) (ast.Expr, error) {
	switch t.kind {
	case "int":
		return &ast.IntLit{Value: t.number}, nil
	case "sum", "product":
		var result ast.Expr
		op := "+"
		if t.kind == "product" {
			op = "*"
			if t.number != 1 {
				result = &ast.IntLit{Value: t.number}
			}
		}
		for i, arg := range t.args {
			x, err := s.integerExpr(arg)
			if err != nil || x == nil {
				return nil, err
			}
			n := 1
			if t.kind == "product" {
				n = t.indexes[i]
			}
			for range n {
				if err := s.step(); err != nil {
					return nil, err
				}
				if result == nil {
					result = x
				} else {
					result = &ast.Binary{Op: op, L: result, R: x}
				}
			}
		}
		return result, nil
	}
	x, typ := s.field(t)
	if typ != types.Int {
		return nil, nil
	}
	return x, nil
}
