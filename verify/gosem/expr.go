package gosem

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
)

// Each let encloses all subsequent operations. Sharing is important even for
// straight-line Go: repeatedly doubling a local must not double the formula.
func (p *program) op(operator string, args ...string) string {
	name := "v" + strconv.Itoa(p.next)
	p.next++
	p.terms.WriteString("(let ((")
	p.terms.WriteString(name)
	p.terms.WriteString(" (")
	p.terms.WriteString(operator)
	for _, arg := range args {
		p.terms.WriteByte(' ')
		p.terms.WriteString(arg)
	}
	p.terms.WriteString("))) ")
	return name
}

func (f *frame) expr(e ast.Expr) (string, error) {
	e = ast.Unparen(e)
	tv := f.info.Types[e]
	if sortOf(tv.Type) == "" && tv.Type != types.Typ[types.UntypedInt] && tv.Type != types.Typ[types.UntypedBool] {
		return "", fmt.Errorf("unsupported scalar expression %T of type %v", e, tv.Type)
	}
	// Go compares untyped constants at arbitrary precision. Truncating one
	// before a signed comparison would not in general preserve that result.
	var literal int64
	if tv.Value != nil && tv.Value.Kind() == constant.Int {
		var ok bool
		if literal, ok = constant.Int64Val(tv.Value); !ok {
			return "", fmt.Errorf("constant outside int64: %s", tv.Value)
		}
	}
	switch x := e.(type) {
	case *ast.Ident:
		obj := f.info.Uses[x]
		if obj == types.Universe.Lookup("true") || obj == types.Universe.Lookup("false") {
			return x.Name, nil
		}
		for scope := f; scope != nil; scope = scope.parent {
			if value, ok := scope.vars[obj]; ok {
				return value, nil
			}
		}
		return "", fmt.Errorf("unsupported nonlocal value %s", x)
	case *ast.BasicLit:
		if x.Kind == token.INT {
			return bits(literal), nil
		}
	case *ast.UnaryExpr:
		// -9223372036854775808 fits, although its unsigned magnitude does not.
		if lit, ok := ast.Unparen(x.X).(*ast.BasicLit); ok && lit.Kind == token.INT && x.Op == token.SUB {
			return bits(literal), nil
		}
		arg, err := f.expr(x.X)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case token.ADD:
			return arg, nil
		case token.SUB:
			return f.op("bvneg", arg), nil
		case token.XOR:
			return f.op("bvnot", arg), nil
		case token.NOT:
			return f.op("not", arg), nil
		}
		return "", fmt.Errorf("unsupported unary operator %s", x.Op)
	case *ast.BinaryExpr:
		// Both sides of && and || must independently be pure and total.
		left, err := f.expr(x.X)
		if err != nil {
			return "", err
		}
		right, err := f.expr(x.Y)
		if err != nil {
			return "", err
		}
		return f.binary(x.Op, left, right)
	case *ast.CallExpr:
		return f.call(x)
	}
	return "", fmt.Errorf("unsupported expression %T", e)
}

func bits(n int64) string { return fmt.Sprintf("#x%016x", uint64(n)) }

func (p *program) binary(tok token.Token, a, b string) (string, error) {
	var op string
	switch tok {
	case token.ADD, token.ADD_ASSIGN:
		op = "bvadd"
	case token.SUB, token.SUB_ASSIGN:
		op = "bvsub"
	case token.MUL, token.MUL_ASSIGN:
		op = "bvmul"
	case token.AND, token.AND_ASSIGN:
		op = "bvand"
	case token.OR, token.OR_ASSIGN:
		op = "bvor"
	case token.XOR, token.XOR_ASSIGN:
		op = "bvxor"
	case token.AND_NOT, token.AND_NOT_ASSIGN:
		op, b = "bvand", p.op("bvnot", b)
	case token.EQL:
		op = "="
	case token.NEQ:
		op = "distinct"
	case token.LSS:
		op = "bvslt"
	case token.LEQ:
		op = "bvsle"
	case token.GTR:
		op = "bvsgt"
	case token.GEQ:
		op = "bvsge"
	case token.LAND:
		op = "and"
	case token.LOR:
		op = "or"
	default:
		// Division, remainder and signed shift counts can panic in Go.
		return "", fmt.Errorf("unsupported binary operator %s", tok)
	}
	return p.op(op, a, b), nil
}

func (f *frame) expressions(list []ast.Expr) ([]string, error) {
	values := make([]string, len(list))
	for i, e := range list {
		value, err := f.expr(e)
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

func (f *frame) call(call *ast.CallExpr) (string, error) {
	args, err := f.expressions(call.Args)
	if err != nil {
		return "", err
	}
	switch callee := ast.Unparen(call.Fun).(type) {
	case *ast.FuncLit:
		sig := f.info.TypeOf(callee).(*types.Signature)
		return f.invoke(sig, callee.Body, f, args)
	case *ast.Ident:
		obj := f.info.Uses[callee]
		if obj == types.Universe.Lookup("int64") || obj == types.Universe.Lookup("bool") {
			// The argument must itself be a supported scalar, not a narrowing
			// conversion from another Go type.
			return args[0], nil
		}
		if decl := f.funcs[callee.Name]; decl != nil && obj == f.info.Defs[decl.Name] {
			sig := obj.Type().(*types.Signature)
			return f.invoke(sig, decl.Body, nil, args)
		}
	}
	return "", fmt.Errorf("unsupported indirect call, builtin or conversion: %s", types.ExprString(call.Fun))
}
