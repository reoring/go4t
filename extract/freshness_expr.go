package extract

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"

	"github.com/reoring/go4t/internal/freshness"
)

type freshYield func(*freshPath, freshValue)

// A short-circuit expression may fork in the middle of an argument list or
// parallel assignment. The evaluated prefix belongs to both continuations.
func (f *freshnessFlow) values(p *freshPath, xs []ast.Expr, next func(*freshPath, []freshValue)) {
	if len(xs) == 0 {
		next(p, nil)
		return
	}
	values := make([]freshValue, len(xs))
	var visit func(*freshPath, int)
	visit = func(p *freshPath, i int) {
		if i == len(xs) {
			next(p, values)
			return
		}
		f.expr(p, xs[i], func(p *freshPath, v freshValue) {
			values[i] = v
			visit(p, i+1)
		})
	}
	visit(p, 0)
}

func (f *freshnessFlow) expr(p *freshPath, x ast.Expr, next freshYield) {
	x = ast.Unparen(x)
	tv := f.info.Types[x]
	if tv.Value != nil {
		next(p, freshValue{neg: tv.Value.Kind() == constant.Bool && constant.BoolVal(tv.Value)})
		return
	}
	// Side-effect-free computations outside the Boolean fragment cannot
	// establish facts or turn a computed timestamp into a clock observation.
	opaque := func(p *freshPath, _ freshValue) { next(p, opaqueValue(tv.Type)) }
	switch x := x.(type) {
	case *ast.Ident:
		switch obj := f.info.Uses[x].(type) {
		case *types.Var:
			if v, ok := p.env[obj]; ok {
				next(p, v)
			} else {
				// Each nonlocal read may observe a different value.
				next(p, opaqueValue(obj.Type()))
			}
			return
		case *types.Nil:
			next(p, freshValue{})
			return
		}
	case *ast.SelectorExpr:
		if sel := f.info.Selections[x]; sel != nil && sel.Kind() == types.FieldVal {
			f.expr(p, x.X, opaque)
			return
		}
	case *ast.UnaryExpr:
		switch x.Op {
		case token.NOT:
			f.expr(p, x.X, func(p *freshPath, v freshValue) {
				v.neg = !v.neg
				next(p, v)
			})
			return
		case token.ADD, token.SUB, token.XOR:
			f.expr(p, x.X, opaque)
			return
		case token.AND:
			if _, ok := ast.Unparen(x.X).(*ast.CompositeLit); ok {
				f.expr(p, x.X, opaque)
				return
			}
		}
	case *ast.CompositeLit:
		if _, ok := tv.Type.Underlying().(*types.Struct); ok {
			fields := make([]ast.Expr, len(x.Elts))
			for i, e := range x.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					e = kv.Value
				}
				fields[i] = e
			}
			f.values(p, fields, func(p *freshPath, _ []freshValue) { next(p, freshValue{}) })
			return
		}
	case *ast.BinaryExpr:
		f.expr(p, x.X, func(p *freshPath, left freshValue) {
			if x.Op == token.LAND || x.Op == token.LOR {
				f.test(p, x.OpPos, left, func(p *freshPath, truth bool) {
					if truth == (x.Op == token.LOR) {
						next(p, freshValue{neg: truth})
					} else {
						f.expr(p, x.Y, next)
					}
				})
				return
			}
			f.expr(p, x.Y, func(p *freshPath, right freshValue) {
				if (x.Op == token.EQL || x.Op == token.NEQ) && booleanType(f.info.TypeOf(x.X)) && booleanType(f.info.TypeOf(x.Y)) {
					v := p.boolEquality(left, right)
					if x.Op == token.NEQ {
						v.neg = !v.neg
					}
					next(p, v)
					return
				}
				next(p, opaqueValue(tv.Type))
			})
		})
		return
	case *ast.CallExpr:
		if f.info.Types[x.Fun].IsType() {
			arg := x.Args[0]
			if booleanType(tv.Type) && booleanType(f.info.TypeOf(arg)) {
				f.expr(p, arg, next)
			} else {
				f.expr(p, arg, opaque)
			}
			return
		}
		name, receiver, args := f.callee(p, x)
		call := func(p *freshPath, _ freshValue) {
			f.values(p, args, func(p *freshPath, values []freshValue) {
				next(p, f.apply(p, x, name, values))
			})
		}
		if receiver != nil {
			f.expr(p, receiver, call)
		} else {
			call(p, freshValue{})
		}
		return
	}
	f.fail(x.Pos(), "unsupported Go expression %T: %s", x, types.ExprString(x))
}

// Match resolved local functions or methods on named local types (including
// interfaces). In particular, a variable or function field with a policy name
// is not a direct call. A method expression supplies its receiver explicitly.
func (f *freshnessFlow) callee(p *freshPath, x *ast.CallExpr) (string, ast.Expr, []ast.Expr) {
	switch fun := ast.Unparen(x.Fun).(type) {
	case *ast.Ident:
		if fn, ok := f.info.Uses[fun].(*types.Func); ok && f.decls[fn] != nil {
			return fn.Name(), nil, x.Args
		}
	case *ast.SelectorExpr:
		if sel := f.info.Selections[fun]; sel != nil && sel.Kind() != types.FieldVal {
			if name := f.methodName(sel.Recv(), sel.Obj().Name()); name != "" {
				if sel.Kind() == types.MethodExpr {
					return name, x.Args[0], x.Args[1:]
				}
				// Go can implicitly take &v for a pointer receiver. Such a
				// call could overwrite a cached bit or timestamp in place.
				if id, ok := ast.Unparen(fun.X).(*ast.Ident); ok {
					v, _ := f.info.Uses[id].(*types.Var)
					if v != nil && (booleanType(v.Type()) || p.env[v].source != nil) {
						recv := sel.Obj().Type().(*types.Signature).Recv()
						if _, ptr := types.Unalias(recv.Type()).(*types.Pointer); ptr {
							f.fail(id.Pos(), "unsupported mutable receiver %s", id.Name)
						}
					}
				}
				return name, fun.X, x.Args
			}
		}
	}
	f.fail(x.Pos(), "unsupported external, builtin or indirect call to %s", types.ExprString(x.Fun))
	return "", nil, nil
}

func (f *freshnessFlow) apply(p *freshPath, x *ast.CallExpr, name string, args []freshValue) freshValue {
	site := freshness.Site{Call: name, At: f.fset.PositionFor(x.Pos(), false).String()}
	// Arguments have already run. Requirements hold on entry, so this call's
	// own interference must appear only at subsequent uses.
	for _, fact := range f.bindings.Require[name] {
		u := freshness.Use{Fact: fact, Consumed: site}
		if src := p.guards[fact]; src != nil {
			u.Established = &src.site
			if src.since < len(p.changes) {
				u.Changes = slices.Clip(p.changes[src.since:])
			}
		}
		f.uses = append(f.uses, u)
	}
	var result freshValue
	obs, observes := f.bindings.Observe[name]
	under := f.bindings.Interfere[name]
	t := f.info.TypeOf(x)
	switch {
	case observes:
		if obs.Fact == "" || !booleanType(t) || f.clocks[name] {
			f.fail(x.Pos(), "unsupported Boolean observation %s", name)
		}
		src := &freshSource{site: site, since: len(p.changes), fact: obs.Fact}
		if obs.Clock != "" {
			var clock *freshSource
			for _, arg := range args {
				if arg.source != nil && !arg.neg && arg.source.fact == "" && arg.source.site.Call == obs.Clock {
					if clock != nil {
						f.fail(x.Pos(), "ambiguous clock argument %s for %s", obs.Clock, name)
					}
					clock = arg.source
				}
			}
			if clock == nil {
				f.fail(x.Pos(), "missing clock argument %s for %s", obs.Clock, name)
			}
			src.site, src.since = clock.site, clock.since
		}
		result.source = src
	case f.clocks[name]:
		if _, tuple := t.(*types.Tuple); tuple {
			f.fail(x.Pos(), "unsupported clock %s: require one result", name)
		}
		result.source = &freshSource{site: site, since: len(p.changes)}
	case under != "" || len(f.bindings.Require[name]) != 0 || f.bindings.Pure[name]:
		result = opaqueValue(t)
	default:
		f.fail(x.Pos(), "unclassified call to %s", name)
	}
	if under != "" {
		p.changes = append(p.changes, freshness.Change{Site: site, Under: under})
	}
	return result
}
