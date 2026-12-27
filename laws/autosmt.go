package laws

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/smt"
)

// proveScalarSMT checks the original, dependency-checked law, never a subgoal
// with branch assumptions or rewrites. Only this fallback trusts Z3's UNSAT.
func proveScalarSMT(p *types.Program, law lawGoal) bool {
	e := newEvaluator(p)
	f, requires, ok := e.scalarFormula(law)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if law.Requires != nil {
		// UNSAT of a guarded difference alone could be vacuous. Require a
		// model of the guard and replay it without any proof assumptions.
		model := smt.Solve(ctx, verify.Formula{Sorts: f.Sorts, Difference: requires})
		if model.Verdict != verify.Counterexample {
			return false
		}
		env := child(nil)
		for i, input := range model.Inputs {
			name := law.Params[i].Name
			switch v := input.(type) {
			case int64:
				env.values[name] = integer(v)
			case bool:
				env.values[name] = boolean(v)
			default:
				return false
			}
		}
		if holds, err := e.preconditionHolds(law, env); err != nil || !holds {
			return false
		}
	}
	return smt.Solve(ctx, f).Verdict == verify.Proved
}

type scalarSMT struct {
	e      *evaluator
	params map[string]string
	out    strings.Builder
}

func (e *evaluator) scalarFormula(law lawGoal) (verify.Formula, string, bool) {
	s := scalarSMT{e: e, params: make(map[string]string, len(law.Params))}
	sorts := make([]string, len(law.Params))
	for i, param := range law.Params {
		switch types.Unalias(param.Type) {
		case types.Bool:
			sorts[i] = "Bool"
		case types.Int:
			sorts[i] = "(_ BitVec 64)"
		default:
			return verify.Formula{}, "", false
		}
		s.params[param.Name] = "x" + strconv.Itoa(i)
	}
	var requires string
	if law.Requires != nil {
		s.out.WriteString("(and ")
		start := s.out.Len()
		if !s.expr(law.Requires) {
			return verify.Formula{}, "", false
		}
		requires = s.out.String()[start:]
		s.out.WriteByte(' ')
	}
	// The outer law equality is definitional, not an Eq method call.
	if !s.apply("distinct", law.LHS, law.RHS) {
		return verify.Formula{}, "", false
	}
	if law.Requires != nil {
		s.out.WriteByte(')')
	}
	return verify.Formula{Sorts: sorts, Difference: s.out.String()}, requires, true
}

func (s *scalarSMT) apply(op string, args ...ast.Expr) bool {
	s.out.WriteByte('(')
	s.out.WriteString(op)
	for _, arg := range args {
		s.out.WriteByte(' ')
		if !s.expr(arg) {
			return false
		}
	}
	s.out.WriteByte(')')
	return true
}

// Visit even dead branches and short-circuited operands: SMT expressions
// denote total functions, so no partial operation may enter the translation.
func (s *scalarSMT) expr(expr ast.Expr) bool {
	if s.e.step() != nil {
		return false
	}
	ann := types.AnnOf(expr)
	if t := types.Unalias(ann.Type); t != types.Int && t != types.Bool {
		return false
	}
	switch x := expr.(type) {
	case *ast.Ident:
		name, ok := s.params[x.Name]
		if !ok || ann.Ref != types.RefLocal {
			return false
		}
		s.out.WriteString(name)
		return true
	case *ast.BoolLit:
		s.out.WriteString(strconv.FormatBool(x.Value))
		return true
	case *ast.IntLit:
		fmt.Fprintf(&s.out, "#x%016x", uint64(x.Value))
		return true
	case *ast.BlockExpr:
		return len(x.Block.Stmts) == 0 && s.expr(x.Block.Result)
	case *ast.If:
		return s.apply("ite", x.Cond, x.Then, x.Else)
	case *ast.Unary:
		switch x.Op {
		case "!":
			return s.apply("not", x.X)
		case "-":
			return s.apply("bvneg", x.X)
		}
	case *ast.Binary:
		switch x.Op {
		case "+":
			return s.apply("bvadd", x.L, x.R)
		case "-":
			return s.apply("bvsub", x.L, x.R)
		case "*":
			return s.apply("bvmul", x.L, x.R)
		case "&&":
			return s.apply("and", x.L, x.R)
		case "||":
			return s.apply("or", x.L, x.R)
		case "==":
			return s.trusted(x, "Eq") && s.apply("=", x.L, x.R)
		case "!=":
			return s.trusted(x, "Eq") && s.apply("distinct", x.L, x.R)
		case "<", "<=", ">", ">=":
			return s.trusted(x, "Ord") && s.order(x)
		}
	}
	return false
}

func (s *scalarSMT) trusted(x *ast.Binary, class string) bool {
	refs := types.AnnOf(x).Dicts
	if len(refs) != 1 || refs[0].Kind != types.DictInstance || len(refs[0].Args) != 0 {
		return false
	}
	// A filesystem override keeps the logical import path but not the
	// embedded prelude's resolved identity. Its methods may be arbitrary.
	inst := refs[0].Instance
	return inst != nil && s.e.p.Owners[class] == "std/prelude" && inst.Class == s.e.p.Classes[class] &&
		inst.TypeCon == types.Unalias(types.AnnOf(x.L).Type) && s.e.trustedMapInstance(inst)
}

func (s *scalarSMT) order(x *ast.Binary) bool {
	a, b := x.L, x.R
	if x.Op == ">" || x.Op == ">=" {
		a, b = b, a
	}
	strict := x.Op == "<" || x.Op == ">"
	if types.Unalias(types.AnnOf(a).Type) == types.Bool {
		// false < true: a <= b is implication, a < b is !(b <= a).
		if !strict {
			return s.apply("=>", a, b)
		}
		s.out.WriteString("(not ")
		if !s.apply("=>", b, a) {
			return false
		}
		s.out.WriteByte(')')
		return true
	}
	if strict {
		return s.apply("bvslt", a, b)
	}
	return s.apply("bvsle", a, b)
}
