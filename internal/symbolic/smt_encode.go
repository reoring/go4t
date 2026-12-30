package symbolic

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

type smtTransition struct {
	sorts, pre, post []string
	head, tail       string
	frame            uint64
}

var smtOps = map[string]string{
	"!": "not", "&&": "and", "||": "or", "ite": "ite", "==": "=", "!=": "distinct",
	"<": "bvslt", "<=": "bvsle", ">": "bvsgt", ">=": "bvsge",
	"+": "bvadd", "-": "bvsub", "*": "bvmul",
}

// All variables are incoming fields. Substitution, including in the arms of
// an ite, reads them simultaneously. Nested lets keep the DAG linear in size.
func encodeSMT(m *Model, active []Predicate, event int) *smtTransition {
	var b strings.Builder
	refs := make(map[*Expr]string)
	var term func(*Expr) string
	term = func(x *Expr) string {
		switch x.Op {
		case "field":
			return "x" + strconv.FormatInt(x.N, 10)
		case "const":
			if x.Type == "Bool" {
				return strconv.FormatBool(x.N != 0)
			}
			return fmt.Sprintf("#x%016x", uint64(x.N))
		}
		if name := refs[x]; name != "" {
			return name
		}
		op := smtOps[x.Op]
		if op == "" {
			panic("invalid symbolic operator: " + x.Op)
		}
		args := term(x.A)
		if x.B != nil {
			args += " " + term(x.B)
		}
		if x.C != nil {
			args += " " + term(x.C)
		}
		name := "v" + strconv.Itoa(len(refs))
		fmt.Fprintf(&b, "(let ((%s (%s %s))) ", name, op, args)
		refs[x] = name
		return name
	}

	q := &smtTransition{sorts: make([]string, len(m.Fields)), pre: make([]string, len(active)), post: make([]string, len(active))}
	permit := term(m.Permit[event])
	for i, p := range active {
		next := postExpr(m, p.Expr, event)
		if next == p.Expr {
			q.frame |= 1 << i
		}
		q.pre[i], q.post[i] = term(p.Expr), term(next)
	}
	b.WriteString("(and ")
	b.WriteString(permit)
	for i, f := range m.Fields {
		if f.Type == "Bool" {
			q.sorts[i] = "Bool"
			continue
		}
		q.sorts[i] = "(_ BitVec 64)"
		if f.Type != "Int" {
			// An unsigned bound excludes both negative and unused codes.
			fmt.Fprintf(&b, " (bvult x%d (_ bv%d 64))", i, len(m.Enums[f.Type]))
		}
	}
	q.head, q.tail = b.String(), strings.Repeat(")", len(refs)+1)
	return q
}

func (q *smtTransition) formula(from uint64, to v.Cube) verify.Formula {
	var b strings.Builder
	b.WriteString(q.head)
	literal := func(term string, positive bool) {
		if positive {
			b.WriteByte(' ')
			b.WriteString(term)
		} else {
			b.WriteString(" (not ")
			b.WriteString(term)
			b.WriteByte(')')
		}
	}
	for i, pre := range q.pre {
		bit := uint64(1) << i
		literal(pre, from&bit != 0)
		if to.Known&bit != 0 && q.frame&bit == 0 {
			literal(q.post[i], to.Value&bit != 0)
		}
	}
	b.WriteString(q.tail)
	return verify.Formula{Sorts: q.sorts, Difference: b.String()}
}
