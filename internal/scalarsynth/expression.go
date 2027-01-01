package scalarsynth

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
)

func term(e *expr) string {
	switch e.Op {
	case "field":
		return fmt.Sprintf("x%d", e.N)
	case "const":
		if e.Type == "Bool" {
			return strconv.FormatBool(e.N != 0)
		}
		return bits(e.N)
	case "ite":
		return "(ite " + term(e.A) + " " + term(e.B) + " " + term(e.C) + ")"
	}
	op := map[string]string{"+": "bvadd", "-": "bvsub", "<": "bvslt"}[e.Op]
	return "(" + op + " " + term(e.A) + " " + term(e.B) + ")"
}

func body(e *expr, args []string) ast.Expr {
	switch e.Op {
	case "field":
		return &ast.Ident{Name: args[e.N]}
	case "const":
		if e.Type == "Bool" {
			return &ast.BoolLit{Value: e.N != 0}
		}
		return &ast.IntLit{Value: e.N}
	case "ite":
		arm := func(x *expr) ast.Expr {
			return &ast.BlockExpr{Block: &ast.Block{Result: body(x, args)}}
		}
		return &ast.If{Cond: body(e.A, args), Then: arm(e.B), Else: arm(e.C)}
	default:
		return &ast.Binary{Op: e.Op, L: body(e.A, args), R: body(e.B, args)}
	}
}

// Copy only the supported scalar operators. Calls are leaves: spec expands
// result into a call; proof generation binds that entire call to one value.
func mapScalar(x ast.Expr, leaf func(ast.Expr) ast.Expr) ast.Expr {
	switch a := x.(type) {
	case *ast.Binary:
		return &ast.Binary{ExprBase: a.ExprBase, Op: a.Op, L: mapScalar(a.L, leaf), R: mapScalar(a.R, leaf)}
	case *ast.Unary:
		return &ast.Unary{ExprBase: a.ExprBase, Op: a.Op, X: mapScalar(a.X, leaf)}
	case *ast.If:
		return &ast.If{ExprBase: a.ExprBase, Cond: mapScalar(a.Cond, leaf), Then: mapScalar(a.Then, leaf), Else: mapScalar(a.Else, leaf)}
	case *ast.BlockExpr:
		block := *a.Block
		block.Result = mapScalar(block.Result, leaf)
		return &ast.BlockExpr{ExprBase: a.ExprBase, Block: &block}
	default:
		return leaf(x)
	}
}

func callArgs(x ast.Expr, target string) []string {
	call, ok := x.(*ast.Call)
	if !ok || len(call.Args) != 2 {
		return nil
	}
	fn, ok := call.Fn.(*ast.Ident)
	a, left := call.Args[0].(*ast.Ident)
	b, right := call.Args[1].(*ast.Ident)
	if !ok || fn.Name != target || !left || !right || a.Name == b.Name {
		return nil
	}
	return []string{a.Name, b.Name}
}

func isSwap(law *ast.LawDecl, name string) bool {
	if law.Requires != nil || law.Predicate || len(law.Params) != 2 || len(law.TParams) != 0 {
		return false
	}
	left, right := callArgs(law.LHS, name), callArgs(law.RHS, name)
	return left != nil && right != nil && left[0] == right[1] && left[1] == right[0] &&
		slices.Contains(left, law.Params[0].Name) && slices.Contains(left, law.Params[1].Name)
}

func pinned(args []int64) string {
	var p strings.Builder
	p.WriteString("(and")
	for i, v := range args {
		fmt.Fprintf(&p, " (= x%d %s)", i, bits(v))
	}
	return p.String() + ")"
}
