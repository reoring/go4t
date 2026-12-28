package synth

import "github.com/reoring/go4t/ast"

// Collect declarations before resolving their uses. A helper is checked once,
// in its own scope, but each call must pass its own law's whole record.
type claimHelper struct {
	decl  *ast.FuncDecl
	used  bool
	guard cube
}

func (a *analysis) helperCall(e ast.Expr) (*ast.Call, *claimHelper) {
	call, ok := e.(*ast.Call)
	if !ok || call.Pipe != nil {
		return nil, nil
	}
	id, ok := call.Fn.(*ast.Ident)
	if !ok {
		return nil, nil
	}
	return call, a.helpers[id.Name]
}

// A guard takes just the record. A permission predicate also takes the
// decision's enum result; the caller checks that argument as a target call.
func (a *analysis) useHelper(call *ast.Call, h *claimHelper, scope layout, resultType string) error {
	d := h.decl
	if d.Name == scope.binder {
		return analysisError(call.Fn, "law parameter %s shadows the invariant helper and is not callable", d.Name)
	}
	arity := 1
	if resultType != "" {
		if resultType == "Bool" {
			return analysisError(call, "UNSUPPORTED: permission helper requires an enum result")
		}
		arity = 2
	}
	if len(call.Args) != arity {
		return analysisError(call, "arity mismatch: want %d arguments, got %d", arity, len(call.Args))
	}
	if err := a.recordArgument(call.Args[0], scope); err != nil {
		return err
	}
	if len(d.Params) != arity {
		return analysisError(d, "UNSUPPORTED: invariant helper %s must take %d parameters", d.Name, arity)
	}
	if h.used {
		return nil
	}
	if len(d.TParams) != 0 || len(d.Body.Stmts) != 0 {
		return analysisError(d, "UNSUPPORTED: invariant helper %s must be monomorphic with one expression", d.Name)
	}
	if _, err := bindNames(d.Params); err != nil {
		return err
	}
	for i := range d.Params {
		p := &d.Params[i]
		if a.hasFunction(p.Name) || a.constructors[p.Name].typ != "" {
			return analysisError(p, "helper parameter %s shadows a function or constructor", p.Name)
		}
		want := scope.record.Name
		if i == 1 {
			want = resultType
		}
		if t, ok := p.Type.(*ast.TypeName); !ok || len(t.Args) != 0 || t.Name != want {
			return analysisError(p.Type, "UNSUPPORTED: helper parameter %s must have type %s", p.Name, want)
		}
	}
	if ret, ok := d.Ret.(*ast.TypeName); !ok || len(ret.Args) != 0 || ret.Name != "Bool" {
		return analysisError(d.Ret, "UNSUPPORTED: invariant helper %s must return Bool", d.Name)
	}
	scope.binder = d.Params[0].Name
	if arity == 1 {
		guard, err := a.claimGuard(d.Body.Result, scope, false)
		if err != nil {
			return err
		}
		h.guard = guard
	} else {
		m, ok := d.Body.Result.(*ast.Match)
		if !ok {
			return analysisError(d.Body.Result, "UNSUPPORTED: permission helper %s must match its result parameter", d.Name)
		}
		if id, ok := m.Scrut.(*ast.Ident); !ok || id.Name != d.Params[1].Name {
			return analysisError(m.Scrut, "UNSUPPORTED: expected a match on result parameter %s", d.Params[1].Name)
		}
		if err := a.invariantArms(m, resultType, &scope); err != nil {
			return err
		}
	}
	h.used = true
	return nil
}

// Only the claim itself may invoke helpers, and only as positive conjuncts.
// All axes here are Bool, so their original strides are disjoint bits.
func (a *analysis) claimGuard(e ast.Expr, scope layout, helpers bool) (cube, error) {
	var out cube
	merge := func(atom ast.Expr, pins cube) error {
		conflict := out.fixed & pins.fixed & (out.positive ^ pins.positive)
		if conflict != 0 {
			for _, axis := range scope.axes {
				if conflict&axis.Stride != 0 {
					return analysisError(atom, "requires can never hold (contradictory guard on %s.%s)", scope.binder, axis.Field)
				}
			}
		}
		out = out.overlay(pins)
		return nil
	}
	err := guards(e, func(atom ast.Expr, want bool) error {
		if helpers && want {
			if call, h := a.helperCall(atom); h != nil {
				if err := a.useHelper(call, h, scope, ""); err != nil {
					return err
				}
				return merge(atom, h.guard)
			}
		}
		field, err := a.guardOperand(atom, scope)
		if err != nil {
			return err
		}
		pin := cube{fixed: field.stride}
		if want {
			pin.positive = field.stride
		}
		return merge(atom, pin)
	})
	return out, err
}

func (a *analysis) permissionExpr(e ast.Expr, scope layout) error {
	switch x := e.(type) {
	case *ast.BoolLit:
		return nil
	case *ast.Field:
		_, err := a.projection(x, scope)
		return err
	case *ast.Unary:
		if x.Op == "!" {
			return a.permissionExpr(x.X, scope)
		}
	case *ast.Binary:
		if x.Op == "&&" || x.Op == "||" {
			if err := a.permissionExpr(x.L, scope); err != nil {
				return err
			}
			return a.permissionExpr(x.R, scope)
		}
	}
	return analysisError(e, "UNSUPPORTED: permission arms allow only direct Bool fields, Bool literals, !, && and ||")
}

func (a *analysis) tupleInvariant(law *ast.LawDecl, scope layout, lhs *ast.TupleLit, resultType string, plan *claimPlan) error {
	rhs, ok := law.RHS.(*ast.TupleLit)
	if !ok || len(rhs.Elems) != len(lhs.Elems) {
		return analysisError(law.RHS, "UNSUPPORTED: expected a tuple of %d result literals", len(lhs.Elems))
	}
	plan.updates = make([]cube, len(lhs.Elems))
	plan.expected = make([]string, len(lhs.Elems))
	for i, e := range lhs.Elems {
		call, ok := e.(*ast.Call)
		if !ok || call.Pipe != nil {
			return analysisError(e, "UNSUPPORTED: expected a direct call to %s in invariant tuple", a.Target.Name)
		}
		if err := a.targetCallee(law, scope, call); err != nil {
			return err
		}
		if err := a.tupleArgument(call.Args[0], scope, &plan.updates[i]); err != nil {
			return err
		}
		value := rhs.Elems[i]
		switch value.(type) {
		case *ast.Ident, *ast.BoolLit:
		default:
			return analysisError(value, "UNSUPPORTED: expected a %s literal in invariant tuple", resultType)
		}
		term, err := a.operand(value, scope, resultType)
		if err != nil {
			return err
		}
		plan.expected[i] = a.result[term.literal]
	}
	return nil
}

// Updates describe a single call and never constrain the input guard.
func (a *analysis) tupleArgument(arg ast.Expr, scope layout, update *cube) error {
	u, ok := arg.(*ast.RecordUpdate)
	if !ok {
		return a.recordArgument(arg, scope)
	}
	if err := a.recordArgument(u.X, scope); err != nil {
		return err
	}
	for i, name := range u.Names {
		index, ok := scope.index[name]
		if !ok {
			return analysisError(u, "unknown field %s in record update", name)
		}
		bit := scope.axes[index].Stride
		if update.fixed&bit != 0 {
			return analysisError(u, "duplicate field %s in record update", name)
		}
		value, ok := u.Values[i].(*ast.BoolLit)
		if !ok {
			return analysisError(u.Values[i], "UNSUPPORTED: record update for %s requires a Bool literal", name)
		}
		update.fixed |= bit
		if value.Value {
			update.positive |= bit
		}
	}
	return nil
}
