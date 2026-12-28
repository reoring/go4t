package synth

import "github.com/reoring/go4t/ast"

// A law parameter is one digit of the mixed-radix assignment number. A
// literal instead has stride zero and a fixed index in its declared domain.
type operand struct {
	typ     string
	width   int
	stride  int
	literal int
}

func (o operand) value(assignment int) int {
	if o.stride == 0 {
		return o.literal
	}
	return assignment / o.stride % o.width
}

type requirement struct {
	param operand
	want  bool
}

type equation struct {
	law    *ast.LawDecl
	count  int
	guards []requirement
	args   []operand
	result operand
}

func (a *analysis) equation(law *ast.LawDecl, resultType string) error {
	scope, count, err := a.parameters(law.Params, maxInstances, "ground assignment")
	if err != nil {
		return err
	}
	// Count assignments before filtering by the guard, including one for a
	// closed law. Never infer coverage from the number of satisfying cases.
	if count > maxInstances-a.instances {
		return analysisError(law, "UNKNOWN: ground assignment limit exceeded (%d)", maxInstances)
	}
	a.instances += count
	eq := equation{law: law, count: count}
	if law.Requires != nil {
		if err := eq.guard(law.Requires, scope); err != nil {
			return err
		}
	}
	call, ok := law.LHS.(*ast.Call)
	if !ok || law.Predicate || call.Pipe != nil {
		return analysisError(law.LHS, "UNSUPPORTED: law %s must be an equation %s(...) == value", law.Name, a.Target.Name)
	}
	fn, ok := call.Fn.(*ast.Ident)
	if !ok || fn.Name != a.Target.Name {
		return analysisError(call.Fn, "UNSUPPORTED: law %s must call %s directly", law.Name, a.Target.Name)
	}
	if _, shadowed := scope[fn.Name]; shadowed {
		return analysisError(fn, "law parameter %s shadows the synthesis target and is not callable", fn.Name)
	}
	if len(call.Args) != len(a.Target.Params) {
		return analysisError(call, "arity mismatch: want %d arguments, got %d", len(a.Target.Params), len(call.Args))
	}
	for i, arg := range call.Args {
		want := a.Target.Params[i].Type.(*ast.TypeName).Name
		term, err := a.operand(arg, scope, want)
		if err != nil {
			return err
		}
		// A singleton axis contributes no digit, even in a long signature.
		if term.width != 1 {
			eq.args = append(eq.args, term)
		}
	}
	eq.result, err = a.operand(law.RHS, scope, resultType)
	if err != nil {
		return err
	}
	a.equations = append(a.equations, eq)
	return nil
}

func (a *analysis) operand(e ast.Expr, scope map[string]operand, want string) (operand, error) {
	var term operand
	switch e := e.(type) {
	case *ast.BoolLit:
		term = operand{typ: "Bool", width: 2}
		if e.Value {
			term.literal = 1
		}
	case *ast.Ident:
		var ok bool
		term, ok = scope[e.Name]
		if !ok {
			term, ok = a.constructors[e.Name]
		}
		if !ok {
			return operand{}, analysisError(e, "unknown identifier %s", e.Name)
		}
	default:
		return operand{}, analysisError(e, "UNSUPPORTED: expected a law parameter, Bool literal or enum constructor")
	}
	if term.typ != want {
		return operand{}, analysisError(e, "type mismatch: expected %s, got %s", want, term.typ)
	}
	return term, nil
}

func (eq *equation) guard(e ast.Expr, scope map[string]operand) error {
	if and, ok := e.(*ast.Binary); ok && and.Op == "&&" {
		if err := eq.guard(and.L, scope); err != nil {
			return err
		}
		return eq.guard(and.R, scope)
	}
	want := true
	if not, ok := e.(*ast.Unary); ok && not.Op == "!" {
		e, want = not.X, false
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return analysisError(e, "UNSUPPORTED: requires must be a conjunction of Bool parameters or their negations")
	}
	param, ok := scope[id.Name]
	if !ok {
		return analysisError(id, "unknown law parameter %s in requires", id.Name)
	}
	if param.typ != "Bool" {
		return analysisError(id, "type mismatch: expected Bool, got %s", param.typ)
	}
	// There are at most log2(maxInstances) Bool binders. Distinct ones
	// have distinct strides, even when singleton parameters intervene.
	for _, guard := range eq.guards {
		if guard.param.stride == param.stride {
			if guard.want != want {
				return analysisError(id, "law %s: requires can never hold (contradictory guard on %s)", eq.law.Name, id.Name)
			}
			return nil
		}
	}
	eq.guards = append(eq.guards, requirement{param: param, want: want})
	return nil
}
