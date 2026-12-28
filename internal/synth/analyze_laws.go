package synth

import "github.com/reoring/go4t/ast"

// A law parameter or field is one digit of the mixed-radix assignment number.
// A literal instead has stride zero and a fixed index in its declared domain.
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

func (a *analysis) digit(axis Axis) operand {
	return operand{typ: axis.Type, width: len(a.Domains[axis.Type]), stride: axis.Stride}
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

func (a *analysis) lawParameters(law *ast.LawDecl) (layout, int, error) {
	if a.input.record == nil {
		return a.parameters(law.Params, nil, maxInstances, "ground assignment")
	}
	if len(law.Params) != 1 {
		return layout{}, 0, analysisError(law, "UNSUPPORTED: law %s must bind exactly one input record", law.Name)
	}
	p := &law.Params[0]
	if err := valueName(p, p.Name); err != nil {
		return layout{}, 0, err
	}
	want := a.input.record.Name
	t, ok := p.Type.(*ast.TypeName)
	if !ok || len(t.Args) != 0 {
		return layout{}, 0, analysisError(p, "UNSUPPORTED: law %s must bind one %s", law.Name, want)
	}
	if t.Name != want {
		if !a.knownType(t.Name) {
			return layout{}, 0, analysisError(t, "unknown type %s", t.Name)
		}
		return layout{}, 0, analysisError(t, "type mismatch: expected %s, got %s", want, t.Name)
	}
	scope := a.input
	scope.binder = p.Name
	return scope, a.rows, nil
}

func (a *analysis) equation(law *ast.LawDecl, resultType string) error {
	scope, count, err := a.lawParameters(law)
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
	eq.guards, err = a.resolveGuards(law, scope)
	if err != nil {
		return err
	}
	call, ok := law.LHS.(*ast.Call)
	if !ok || law.Predicate || call.Pipe != nil {
		return analysisError(law.LHS, "UNSUPPORTED: law %s must be an equation %s(...) == value", law.Name, a.Target.Name)
	}
	if err := a.resolveTargetCall(law, scope, call); err != nil {
		return err
	}
	if scope.record == nil {
		for i, arg := range call.Args {
			term, err := a.operand(arg, scope, a.Axes[i].Type)
			if err != nil {
				return err
			}
			// A singleton axis contributes no digit, even in a long signature.
			if term.width != 1 {
				eq.args = append(eq.args, term)
			}
		}
	}
	eq.result, err = a.operand(law.RHS, scope, resultType)
	if err != nil {
		return err
	}
	a.equations = append(a.equations, eq)
	return nil
}

// Outside tuples a record call must pass the actual bound parameter.
// Only scalar defining laws may remap arguments.
func (a *analysis) resolveTargetCall(law *ast.LawDecl, scope layout, call *ast.Call) error {
	if err := a.targetCallee(law, scope, call); err != nil {
		return err
	}
	if scope.record != nil {
		return a.recordArgument(call.Args[0], scope)
	}
	return nil
}

func (a *analysis) targetCallee(law *ast.LawDecl, scope layout, call *ast.Call) error {
	fn, ok := call.Fn.(*ast.Ident)
	if !ok || fn.Name != a.Target.Name {
		return analysisError(call.Fn, "UNSUPPORTED: law %s must call %s directly", law.Name, a.Target.Name)
	}
	if _, bound := scope.index[fn.Name]; scope.binder == fn.Name || scope.record == nil && bound {
		return analysisError(fn, "law parameter %s shadows the synthesis target and is not callable", fn.Name)
	}
	if len(call.Args) != len(a.Target.Params) {
		return analysisError(call, "arity mismatch: want %d arguments, got %d", len(a.Target.Params), len(call.Args))
	}
	return nil
}

func (a *analysis) recordArgument(arg ast.Expr, scope layout) error {
	if id, ok := arg.(*ast.Ident); ok && id.Name == scope.binder {
		return nil
	}
	switch arg.(type) {
	case *ast.Ident, *ast.BoolLit, *ast.Field:
		if _, err := a.operand(arg, scope, scope.record.Name); err != nil {
			return err
		}
	}
	return analysisError(arg, "UNSUPPORTED: expected the whole record parameter %s", scope.binder)
}

func (a *analysis) projection(e *ast.Field, scope layout) (operand, error) {
	id, ok := e.X.(*ast.Ident)
	if !ok || scope.record == nil {
		return operand{}, analysisError(e, "UNSUPPORTED: expected a direct field of the input record")
	}
	if id.Name != scope.binder {
		return operand{}, analysisError(id, "unknown identifier %s in %s.%s", id.Name, id.Name, e.Name)
	}
	if e.Index >= 0 {
		return operand{}, analysisError(e, "tuple index requires a tuple type, got %s", a.input.record.Name)
	}
	i, ok := scope.index[e.Name]
	if !ok {
		return operand{}, analysisError(e, "unknown field %s in %s.%s", e.Name, id.Name, e.Name)
	}
	return a.digit(scope.axes[i]), nil
}

func (a *analysis) operand(e ast.Expr, scope layout, want string) (operand, error) {
	var term operand
	switch e := e.(type) {
	case *ast.BoolLit:
		term = operand{typ: "Bool", width: 2}
		if e.Value {
			term.literal = 1
		}
	case *ast.Ident:
		if i, ok := scope.index[e.Name]; scope.record == nil && ok {
			term = a.digit(scope.axes[i])
		} else if e.Name == scope.binder {
			return operand{}, analysisError(e, "type mismatch: expected %s, got %s", want, a.input.record.Name)
		} else if ctor, ok := a.constructors[e.Name]; ok {
			term = ctor
		} else {
			return operand{}, analysisError(e, "unknown identifier %s", e.Name)
		}
	case *ast.Field:
		var err error
		term, err = a.projection(e, scope)
		if err != nil {
			return operand{}, err
		}
	default:
		if scope.record != nil {
			return operand{}, analysisError(e, "UNSUPPORTED: expected a direct field, Bool literal or enum constructor")
		}
		return operand{}, analysisError(e, "UNSUPPORTED: expected a law parameter, Bool literal or enum constructor")
	}
	if term.typ != want {
		return operand{}, analysisError(e, "type mismatch: expected %s, got %s", want, term.typ)
	}
	return term, nil
}

// Each visited atom is one assumption available to the proof checker. Walk
// repeated requires clauses and explicit conjunctions in the same order.
func guards(e ast.Expr, visit func(ast.Expr, bool) error) error {
	if e == nil {
		return nil
	}
	if and, ok := e.(*ast.Binary); ok && and.Op == "&&" {
		if err := guards(and.L, visit); err != nil {
			return err
		}
		return guards(and.R, visit)
	}
	if not, ok := e.(*ast.Unary); ok && not.Op == "!" {
		return visit(not.X, false)
	}
	return visit(e, true)
}

func (a *analysis) guardOperand(e ast.Expr, scope layout) (operand, error) {
	switch x := e.(type) {
	case *ast.Ident:
		i, ok := scope.index[x.Name]
		if scope.binder == x.Name {
			return operand{}, analysisError(x, "type mismatch: expected Bool, got %s", scope.record.Name)
		}
		if !ok || scope.record != nil {
			return operand{}, analysisError(x, "unknown law parameter %s in requires", x.Name)
		}
		return a.digit(scope.axes[i]), nil
	case *ast.Field:
		return a.projection(x, scope)
	default:
		if scope.record != nil {
			return operand{}, analysisError(e, "UNSUPPORTED: requires must be a conjunction of direct Bool fields or their negations")
		}
		return operand{}, analysisError(e, "UNSUPPORTED: requires must be a conjunction of Bool parameters or their negations")
	}
}

func (a *analysis) resolveGuards(law *ast.LawDecl, scope layout) ([]requirement, error) {
	var out []requirement
	err := guards(law.Requires, func(e ast.Expr, want bool) error {
		param, err := a.guardOperand(e, scope)
		if err != nil {
			return err
		}
		if param.typ != "Bool" {
			return analysisError(e, "type mismatch: expected Bool, got %s", param.typ)
		}
		// Distinct Bool axes have distinct strides, even with singleton fields.
		for _, guard := range out {
			if guard.param.stride != param.stride {
				continue
			}
			if guard.want != want {
				var name string
				switch x := e.(type) {
				case *ast.Ident:
					name = x.Name
				case *ast.Field:
					name = scope.binder + "." + x.Name
				}
				return analysisError(e, "law %s: requires can never hold (contradictory guard on %s)", law.Name, name)
			}
			return nil
		}
		out = append(out, requirement{param: param, want: want})
		return nil
	})
	return out, err
}
