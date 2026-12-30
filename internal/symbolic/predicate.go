package symbolic

import (
	"strconv"
	"strings"
)

// Render the resolved field indices, never the names of locals in the source
// functions. In particular a let binding can shadow their state parameter.
func render(m *Model, x *Expr, binder string) string {
	var out strings.Builder
	var write func(*Expr)
	write = func(x *Expr) {
		switch x.Op {
		case "field":
			out.WriteString(binder)
			out.WriteByte('.')
			out.WriteString(m.Fields[x.N].Name)
		case "const":
			switch x.Type {
			case "Bool":
				out.WriteString(strconv.FormatBool(x.N != 0))
			case "Int":
				out.WriteString(strconv.FormatInt(x.N, 10))
			default:
				out.WriteString(m.Enums[x.Type][x.N])
			}
		case "!":
			out.WriteString("(!")
			write(x.A)
			out.WriteByte(')')
		case "ite":
			out.WriteString("(if ")
			write(x.A)
			out.WriteString(" { ")
			write(x.B)
			out.WriteString(" } else { ")
			write(x.C)
			out.WriteString(" })")
		default:
			// A constructor test may come from a match on a type with no Eq.
			if x.Op == "==" || x.Op == "!=" {
				a, b := x.A, x.B
				if a.Op == "const" {
					a, b = b, a
				}
				if labels := m.Enums[b.Type]; b.Op == "const" && len(labels) != 0 {
					if len(labels) == 1 {
						out.WriteString(strconv.FormatBool(x.Op == "=="))
						return
					}
					out.WriteString("(match ")
					write(a)
					out.WriteString(" { ")
					write(b)
					if x.Op == "==" {
						out.WriteString(" => true | _ => false })")
					} else {
						out.WriteString(" => false | _ => true })")
					}
					return
				}
			}
			out.WriteByte('(')
			write(x.A)
			out.WriteByte(' ')
			out.WriteString(x.Op)
			out.WriteByte(' ')
			write(x.B)
			out.WriteByte(')')
		}
	}
	write(x)
	return out.String()
}

// A predicate and its complement split exactly the same blocks. On simplified
// terms !=, >= and <= have already been reduced to negations of == or <.
func predicateKey(x *Expr) *Expr {
	if x.Op == "!" {
		return x.A
	}
	return x
}

// Structural order with literals on the right. Interning lets us skip equal
// sub-DAGs, without comparing addresses or expanding a tree to source text.
func predicateLess(a, b *Expr) bool {
	if a.Op != b.Op {
		if a.Op == "const" || b.Op == "const" {
			return b.Op == "const"
		}
		return a.Op < b.Op
	}
	if a.Type != b.Type {
		return a.Type < b.Type
	}
	if a.N != b.N {
		return a.N < b.N
	}
	if a.A != b.A {
		return predicateLess(a.A, b.A)
	}
	if a.B != b.B {
		return predicateLess(a.B, b.B)
	}
	return a.C != b.C && predicateLess(a.C, b.C)
}

type simplifier struct {
	m    *Model
	done map[*Expr]*Expr
}

func simplify(m *Model, x *Expr) *Expr {
	s := simplifier{m, make(map[*Expr]*Expr)}
	return s.visit(x)
}

func (s *simplifier) visit(x *Expr) *Expr {
	if x == nil || x.Op == "const" {
		return x
	}
	if x.Op == "field" {
		if len(s.m.Enums[x.Type]) == 1 {
			return s.m.literal(x.Type, 0)
		}
		return x
	}
	if y := s.done[x]; y != nil {
		return y
	}
	y := s.fold(x.Op, x.Type, s.visit(x.A), s.visit(x.B), s.visit(x.C))
	s.done[x] = y
	return y
}

func (s *simplifier) not(a *Expr) *Expr {
	switch a.Op {
	case "const":
		return s.m.boolean(a.N == 0)
	case "!":
		return a.A
	}
	return s.m.op("!", "Bool", a, nil, nil)
}

func (s *simplifier) conditional(a, b, c *Expr) *Expr {
	if a.Op == "!" {
		a, b, c = a.A, c, b
	}
	if a.Op == "const" {
		if a.N != 0 {
			return b
		}
		return c
	}
	if b.Op == "ite" && b.A == a {
		b = b.B
	}
	if c.Op == "ite" && c.A == a {
		c = c.C
	}
	if b == c {
		return b
	}
	if b.Type == "Bool" {
		if predicateKey(b) == a {
			b = s.m.boolean(b == a)
		}
		if predicateKey(c) == a {
			c = s.m.boolean(c != a)
		}
		switch {
		case b.Op == "const" && b.N == 1:
			return s.fold("||", "Bool", a, c, nil)
		case b.Op == "const":
			return s.fold("&&", "Bool", s.not(a), c, nil)
		case c.Op == "const" && c.N == 1:
			return s.fold("||", "Bool", s.not(a), b, nil)
		case c.Op == "const":
			return s.fold("&&", "Bool", a, b, nil)
		}
	}
	return s.m.op("ite", b.Type, a, b, c)
}

// fold receives simplified operands. In particular it never infers an order
// from an increment: even signed constants are folded with wrapping Value.
func (s *simplifier) fold(op, typ string, a, b, c *Expr) *Expr {
	m := s.m
	switch op {
	case "!":
		return s.not(a)
	case "ite":
		return s.conditional(a, b, c)
	case "!=":
		return s.not(s.fold("==", typ, a, b, nil))
	case ">=":
		return s.not(s.fold("<", typ, a, b, nil))
	case "<=":
		return s.not(s.fold("<", typ, b, a, nil))
	case ">":
		op, a, b = "<", b, a
	case "&&", "||", "==", "+", "*":
		if predicateLess(b, a) {
			a, b = b, a
		}
	}
	if a.Op == "const" && b.Op == "const" {
		x := Expr{Op: op, Type: typ, A: a, B: b}
		return m.literal(typ, x.Value(nil))
	}
	switch op {
	case "&&", "||":
		if a == b {
			return a
		}
		if predicateKey(a) == predicateKey(b) {
			return m.boolean(op == "||")
		}
		if b.Op == "const" {
			if (b.N == 1) == (op == "&&") {
				return a
			}
			return b
		}
		if a.Op == op && (a.A == b || a.B == b) {
			return a
		}
		if b.Op == op && (b.A == a || b.B == a) {
			return b
		}
	case "+", "-":
		if b.Op == "const" && b.N == 0 {
			return a
		}
		if op == "-" && a == b {
			return m.literal("Int", 0)
		}
	case "*":
		if b.Op == "const" {
			switch b.N {
			case 0:
				return b
			case 1:
				return a
			}
		}
	case "==", "<":
		if a == b {
			return m.boolean(op == "==")
		}
		if op == "==" && (a.Op == "!" || b.Op == "!") {
			eq := s.fold(op, typ, predicateKey(a), predicateKey(b), nil)
			if (a.Op == "!") != (b.Op == "!") {
				return s.not(eq)
			}
			return eq
		}
		if op == "==" && b.Op == "const" {
			if b.Type == "Bool" {
				if b.N == 0 {
					return s.not(a)
				}
				return a
			}
			if len(m.Enums[b.Type]) == 2 && b.N == 1 {
				return s.not(s.fold(op, typ, a, m.literal(b.Type, 0), nil))
			}
		}
		// Lowering records puts conditionals on individual fields. Recover
		// the branch comparisons, but don't cross-product unrelated guards.
		compare := func(l, r *Expr) *Expr { return s.visit(m.op(op, typ, l, r, nil)) }
		switch {
		case a.Op == "ite" && b.Op == "ite":
			if a.A == b.A {
				return s.conditional(a.A, compare(a.B, b.B), compare(a.C, b.C))
			}
		case a.Op == "ite":
			return s.conditional(a.A, compare(a.B, b), compare(a.C, b))
		case b.Op == "ite":
			return s.conditional(b.A, compare(a, b.B), compare(a, b.C))
		}
	}
	return m.op(op, typ, a, b, nil)
}
