package extract

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Inspect operands for effects, not for a particular encoding of the operator
// or literal. For example, a shift needs no special permission in original Go.
func (d *decision) expr(x ast.Expr) {
	x = ast.Unparen(x)
	switch x := x.(type) {
	case *ast.Ident:
		switch obj := d.info.Uses[x].(type) {
		case *types.Const:
			return
		case *types.Var:
			if !d.local(obj) {
				d.fail(x.Pos(), "unsupported read of nonlocal variable %s", x.Name)
			}
			return
		}
	case *ast.BasicLit:
		return
	case *ast.UnaryExpr:
		switch x.Op {
		case token.SUB, token.NOT:
			if d.info.Types[x].Value != nil {
				return // the operand of a folded constant is not evaluated
			}
		case token.ADD, token.XOR:
		default:
			d.fail(x.Pos(), "unsupported unary operation %s", x.Op)
		}
		d.expr(x.X)
		return
	case *ast.BinaryExpr:
		d.expr(x.X)
		d.expr(x.Y)
		if x.Op == token.EQL || x.Op == token.NEQ {
			d.equality(x.X, x.OpPos)
		}
		return
	case *ast.CallExpr:
		if d.info.Types[x.Fun].IsType() {
			d.value(d.info.TypeOf(x), x.Pos())
			d.expr(x.Args[0])
		} else {
			d.call(x)
		}
		return
	case *ast.CompositeLit:
		d.construct(d.info.TypeOf(x), x.Pos())
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			d.expr(elt)
		}
		return
	case *ast.SelectorExpr:
		if _, ok := d.info.Uses[x.Sel].(*types.Const); ok {
			return
		}
		sel := d.info.Selections[x]
		if sel == nil || sel.Kind() != types.FieldVal || sel.Indirect() {
			d.fail(x.Pos(), "unsupported selector %s", types.ExprString(x))
		}
		d.expr(x.X)
		if d.shape(sel.Type()) == reference {
			t := sel.Recv()
			path := sel.Index()
			for _, i := range path[:len(path)-1] {
				t = t.Underlying().(*types.Struct).Field(i).Type()
			}
			d.fail(x.Pos(), "unsupported Go field %s.%s of type %s", t, x.Sel.Name, sel.Type())
		}
		return
	}
	d.fail(x.Pos(), "unsupported Go expression %T: %s", x, types.ExprString(x))
}

type libraryCall uint8

const (
	equalFold libraryCall = iota + 1
	trimSpace
	timeBefore
	timeIsZero
	timeAdd
)

type callee struct {
	local  *types.Func
	op     libraryCall
	method *types.Selection
}

// Method values supply the receiver implicitly, method expressions as the
// first argument. In both cases it must be inspected before the arguments.
func (c callee) operands(x *ast.CallExpr) (ast.Expr, []ast.Expr) {
	if c.method == nil {
		return nil, x.Args
	}
	if c.method.Kind() == types.MethodExpr {
		return x.Args[0], x.Args[1:]
	}
	return ast.Unparen(x.Fun).(*ast.SelectorExpr).X, x.Args
}

func (d *decision) call(x *ast.CallExpr) {
	var fn *types.Func
	var sel *types.Selection
	switch fun := ast.Unparen(x.Fun).(type) {
	case *ast.Ident:
		fn, _ = d.info.Uses[fun].(*types.Func)
		if fn == nil {
			d.fail(x.Pos(), "unsupported builtin or indirect call to %s", fun.Name)
		}
	case *ast.SelectorExpr:
		fn, _ = d.info.Uses[fun.Sel].(*types.Func)
		sel = d.info.Selections[fun]
	}
	var c callee
	if fn != nil {
		switch {
		case sel == nil && fn.Pkg() == d.pkg:
			d.function(fn, x.Pos())
			c.local = fn
		case sel == nil && fn.Pkg().Path() == "strings":
			switch fn.Name() {
			case "EqualFold":
				c.op = equalFold
			case "TrimSpace":
				c.op = trimSpace
			}
		case sel != nil && !sel.Indirect() && d.isTime(fn.Type().(*types.Signature).Recv().Type()):
			c.method = sel
			switch fn.Name() {
			case "Before":
				c.op = timeBefore
			case "IsZero":
				c.op = timeIsZero
			case "Add":
				c.op = timeAdd
			}
		}
	}
	if c.local == nil && c.op == 0 {
		d.fail(x.Pos(), "unsupported external, method or indirect call to %s", types.ExprString(x.Fun))
	}
	d.calls[x] = c
	receiver, args := c.operands(x)
	if receiver != nil {
		d.expr(receiver)
	}
	for _, arg := range args {
		d.expr(arg)
	}
}
