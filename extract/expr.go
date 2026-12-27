package extract

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	gt "github.com/reoring/go4t/ast"
)

func ident(name string) *gt.Ident { return &gt.Ident{Name: name} }

func (f *function) expr(env bindings, x ast.Expr) gt.Expr {
	x = ast.Unparen(x)
	tv := f.info.Types[x]
	switch x := x.(type) {
	case *ast.Ident:
		switch obj := f.info.Uses[x].(type) {
		case *types.Var:
			if name := env[obj]; name != "" {
				return ident(name)
			}
			f.fail(x.Pos(), "unsupported read of nonlocal variable %s", x.Name)
		case *types.Const:
			return f.literal(x.Pos(), tv)
		}
	case *ast.BasicLit:
		return f.literal(x.Pos(), tv)
	case *ast.UnaryExpr:
		switch x.Op {
		case token.ADD:
			return f.expr(env, x.X)
		case token.SUB, token.NOT:
			// The positive operand of -9223372036854775808 cannot itself
			// be represented by a go4t Int.
			if _, ok := ast.Unparen(x.X).(*ast.BasicLit); ok && tv.Value != nil {
				return f.literal(x.Pos(), tv)
			}
			return &gt.Unary{Op: x.Op.String(), X: f.expr(env, x.X)}
		}
		f.fail(x.Pos(), "unsupported unary operation %s", x.Op)
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM,
			token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ, token.LAND, token.LOR:
			left, right := f.expr(env, x.X), f.expr(env, x.Y)
			// Untyped Go constants have arbitrary precision. Never lower an
			// out-of-range intermediate to wrapping run-time arithmetic.
			if tv.Value != nil {
				return f.literal(x.Pos(), tv)
			}
			return &gt.Binary{Op: x.Op.String(), L: left, R: right}
		}
		f.fail(x.OpPos, "unsupported binary operation %s", x.Op)
	case *ast.CallExpr:
		if f.info.Types[x.Fun].IsType() {
			// A conversion is erasable only when both sides have the same
			// representation. In particular, string(int64) is not a cast.
			arg := x.Args[0]
			if f.typ(tv.Type, x.Pos()).Name != f.typ(f.info.TypeOf(arg), arg.Pos()).Name {
				f.fail(x.Pos(), "unsupported conversion to %s", tv.Type)
			}
			return f.expr(env, arg)
		}
		id, ok := ast.Unparen(x.Fun).(*ast.Ident)
		if !ok {
			f.fail(x.Pos(), "unsupported external, method or indirect call to %s", types.ExprString(x.Fun))
		}
		fn, ok := f.info.Uses[id].(*types.Func)
		if !ok {
			f.fail(x.Pos(), "unsupported builtin or indirect call to %s", id.Name)
		}
		call := &gt.Call{Fn: ident(f.function(fn, x.Pos()))}
		for _, arg := range x.Args {
			call.Args = append(call.Args, f.expr(env, arg))
		}
		return call
	case *ast.CompositeLit:
		return f.record(env, tv.Type, x.Elts, x.Pos())
	case *ast.SelectorExpr:
		sel := f.info.Selections[x]
		if sel == nil || sel.Kind() != types.FieldVal || sel.Indirect() {
			f.fail(x.Pos(), "unsupported selector %s", types.ExprString(x))
		}
		value, t := f.expr(env, x.X), sel.Recv()
		for _, index := range sel.Index() {
			c := f.constructor(t, x.Pos())
			value = &gt.Field{X: value, Index: -1, Name: c.FieldNames[index]}
			t = t.Underlying().(*types.Struct).Field(index).Type()
		}
		return value
	}
	f.fail(x.Pos(), "unsupported Go expression %T: %s", x, types.ExprString(x))
	return nil
}

func (e *extractor) literal(pos token.Pos, tv types.TypeAndValue) gt.Expr {
	switch e.typ(tv.Type, pos).Name {
	case "Bool":
		return &gt.BoolLit{Value: constant.BoolVal(tv.Value)}
	case "String":
		return &gt.StringLit{Value: constant.StringVal(tv.Value)}
	default:
		n, ok := constant.Int64Val(constant.ToInt(tv.Value))
		if !ok {
			e.fail(pos, "constant %s is outside int64", tv.Value)
		}
		return &gt.IntLit{Value: n}
	}
}

func (e *extractor) constructor(t types.Type, pos token.Pos) *gt.Ctor {
	e.typ(t, pos)
	return e.records[types.Unalias(t).(*types.Named)]
}

func (f *function) zero(t types.Type, pos token.Pos) gt.Expr {
	switch f.typ(t, pos).Name {
	case "Bool":
		return &gt.BoolLit{}
	case "String":
		return &gt.StringLit{}
	case "Int":
		return &gt.IntLit{}
	}
	return f.record(nil, t, nil, pos)
}

// Keep explicit initializers in Go evaluation order; omitted fields are
// filled afterwards with their recursively constructed zero values.
func (f *function) record(env bindings, t types.Type, elts []ast.Expr, pos token.Pos) gt.Expr {
	c := f.constructor(t, pos)
	st := t.Underlying().(*types.Struct)
	lit := &gt.RecordLit{Ctor: c.Name}
	set := make([]bool, st.NumFields())
	for i, elt := range elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			_, index, _ := types.LookupFieldOrMethod(t, false, f.pkg, kv.Key.(*ast.Ident).Name)
			i, elt = index[0], kv.Value
		}
		set[i] = true
		lit.Names = append(lit.Names, c.FieldNames[i])
		lit.Values = append(lit.Values, f.expr(env, elt))
	}
	for i, present := range set {
		if !present {
			lit.Names = append(lit.Names, c.FieldNames[i])
			lit.Values = append(lit.Values, f.zero(st.Field(i).Type(), pos))
		}
	}
	return lit
}
