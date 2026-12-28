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
		if v, ok := f.info.Uses[x].(*types.Var); ok {
			return ident(env[v])
		}
		return f.literal(x.Pos(), tv)
	case *ast.BasicLit:
		return f.literal(x.Pos(), tv)
	case *ast.UnaryExpr:
		switch x.Op {
		case token.ADD:
			return f.expr(env, x.X)
		case token.SUB, token.NOT:
			// The positive operand of -9223372036854775808, including a
			// reference to an untyped package constant, cannot fit in Int.
			if tv.Value != nil {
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
			if x.Op == token.EQL || x.Op == token.NEQ {
				f.requireEquality(f.info.TypeOf(x.X), x.OpPos)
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
		return f.call(env, x)
	case *ast.CompositeLit:
		return f.record(env, tv.Type, x.Elts, x.Pos())
	case *ast.SelectorExpr:
		if _, ok := f.info.Uses[x.Sel].(*types.Const); ok {
			return f.literal(x.Pos(), tv)
		}
		return f.field(env, x.X, f.info.Selections[x].Index())
	}
	f.fail(x.Pos(), "unsupported Go expression %T: %s", x, types.ExprString(x))
	return nil
}

func (f *function) field(env bindings, x ast.Expr, indices []int) gt.Expr {
	value, t := f.expr(env, x), f.info.TypeOf(x)
	for _, index := range indices {
		r := f.recordOf(t)
		field := t.Underlying().(*types.Struct).Field(index)
		if r == nil || r.fields[index] == "" {
			f.fail(x.Pos(), "unsupported Go field %s.%s of type %s", t, field.Name(), field.Type())
		}
		value = &gt.Field{X: value, Index: -1, Name: r.fields[index]}
		t = field.Type()
	}
	return value
}

var libraryNames = [...]struct{ module, name string }{
	equalFold:  {"string", "equalFold"},
	trimSpace:  {"string", "trim"},
	timeBefore: {"timepoint", "before"},
	timeIsZero: {"timepoint", "isZero"},
	timeAdd:    {"timepoint", "add"},
}

func (f *function) call(env bindings, x *ast.CallExpr) gt.Expr {
	c := f.decision.calls[x]
	var name string
	if c.local != nil {
		name = f.function(c.local)
	} else {
		op := libraryNames[c.op]
		name = f.std(op.module) + "." + op.name
	}
	call := &gt.Call{Fn: ident(name)}
	receiver, args := c.operands(x)
	if receiver != nil {
		path := c.method.Index()
		call.Args = append(call.Args, f.field(env, receiver, path[:len(path)-1]))
	}
	for _, arg := range args {
		call.Args = append(call.Args, f.expr(env, arg))
	}
	return call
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
	f.typ(t, pos)
	r := f.recordOf(t)
	if r == nil {
		f.fail(pos, "unsupported construction of %s", t)
	}
	if r.projected {
		f.fail(pos, "unsupported construction of projected Go type %s", t)
	}
	st := t.Underlying().(*types.Struct)
	lit := &gt.RecordLit{Ctor: r.name}
	set := make([]bool, st.NumFields())
	for i, elt := range elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			_, index, _ := types.LookupFieldOrMethod(t, false, f.pkg, kv.Key.(*ast.Ident).Name)
			i, elt = index[0], kv.Value
		}
		set[i] = true
		lit.Names = append(lit.Names, r.fields[i])
		lit.Values = append(lit.Values, f.expr(env, elt))
	}
	for i, present := range set {
		if !present {
			lit.Names = append(lit.Names, r.fields[i])
			lit.Values = append(lit.Values, f.zero(st.Field(i).Type(), pos))
		}
	}
	return lit
}
