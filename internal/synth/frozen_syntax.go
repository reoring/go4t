package synth

import (
	"slices"

	"github.com/reoring/go4t/ast"
)

// Authored tactics can contain ordinary expressions and patterns beyond the
// finite synthesis fragment. Compare parsed syntax, never positions, inferred
// annotations or checker expansions. Unknown forms fail closed.
func sameTactic(want, got ast.Tactic) bool {
	switch w := want.(type) {
	case *ast.TRefl:
		_, ok := got.(*ast.TRefl)
		return ok
	case *ast.TAuto:
		_, ok := got.(*ast.TAuto)
		return ok
	case *ast.TAbsurd:
		_, ok := got.(*ast.TAbsurd)
		return ok
	case *ast.TIf:
		g, ok := got.(*ast.TIf)
		return ok && sameTerm(w.Cond, g.Cond) && sameTactic(w.Then, g.Then) && sameTactic(w.Else, g.Else)
	case *ast.TRewrite:
		g, ok := got.(*ast.TRewrite)
		return ok && sameIdent(w.Law, g.Law) && slices.EqualFunc(w.Args, g.Args, sameTerm) && sameTactic(w.Body, g.Body)
	case *ast.TMatch:
		g, ok := got.(*ast.TMatch)
		return ok && w.Induction == g.Induction && w.Bare == g.Bare && sameIdent(w.Var, g.Var) &&
			sameTerm(w.Scrut, g.Scrut) && slices.EqualFunc(w.Arms, g.Arms, func(a, b ast.TacticArm) bool {
			return samePattern(a.Pat, b.Pat) && sameTactic(a.Body, b.Body)
		})
	}
	return false
}

func samePattern(want, got ast.Pattern) bool {
	switch w := want.(type) {
	case nil:
		return got == nil
	case *ast.PWild:
		_, ok := got.(*ast.PWild)
		return ok
	case *ast.PVar:
		g, ok := got.(*ast.PVar)
		return ok && w.Name == g.Name
	case *ast.PLit:
		g, ok := got.(*ast.PLit)
		return ok && sameTerm(w.X, g.X)
	case *ast.PCtor:
		g, ok := got.(*ast.PCtor)
		return ok && w.Name == g.Name && w.List == g.List && slices.EqualFunc(w.Args, g.Args, samePattern)
	case *ast.PTuple:
		g, ok := got.(*ast.PTuple)
		return ok && slices.EqualFunc(w.Elems, g.Elems, samePattern)
	case *ast.PRecord:
		g, ok := got.(*ast.PRecord)
		return ok && w.Ctor == g.Ctor && w.Rest == g.Rest && slices.Equal(w.Names, g.Names) &&
			slices.EqualFunc(w.Pats, g.Pats, samePattern)
	case *ast.PAs:
		g, ok := got.(*ast.PAs)
		return ok && w.Name == g.Name && samePattern(w.Pat, g.Pat)
	case *ast.POr:
		g, ok := got.(*ast.POr)
		return ok && slices.EqualFunc(w.Alts, g.Alts, samePattern)
	}
	return false
}

func sameParameter(want, got ast.Param) bool {
	// The parser names placeholder binders from their source coordinates.
	return want.Display == got.Display && (want.Display == "_" || want.Name == got.Name) &&
		sameType(want.Type, got.Type) && samePattern(want.Pat, got.Pat)
}

func sameIdent(w, g *ast.Ident) bool {
	if w == nil || g == nil {
		return w == g
	}
	return w.Placeholder == g.Placeholder && (w.Placeholder || w.Name == g.Name)
}

func sameType(want, got ast.Type) bool {
	switch w := want.(type) {
	case nil:
		return got == nil
	case *ast.TypeName:
		g, ok := got.(*ast.TypeName)
		return ok && w.Name == g.Name && slices.EqualFunc(w.Args, g.Args, sameType)
	case *ast.FuncType:
		g, ok := got.(*ast.FuncType)
		return ok && slices.EqualFunc(w.Params, g.Params, sameType) && sameType(w.Ret, g.Ret)
	case *ast.TupleType:
		g, ok := got.(*ast.TupleType)
		return ok && slices.EqualFunc(w.Elems, g.Elems, sameType)
	}
	return false
}

func sameTerm(want, got ast.Expr) bool {
	switch w := want.(type) {
	case nil:
		return got == nil
	case *ast.Ident:
		g, ok := got.(*ast.Ident)
		return ok && sameIdent(w, g)
	case *ast.Field:
		g, ok := got.(*ast.Field)
		return ok && w.Index == g.Index && w.Name == g.Name && sameTerm(w.X, g.X)
	case *ast.BoolLit:
		g, ok := got.(*ast.BoolLit)
		return ok && w.Value == g.Value
	case *ast.IntLit:
		g, ok := got.(*ast.IntLit)
		return ok && w.Value == g.Value && w.Text == g.Text
	case *ast.FloatLit:
		g, ok := got.(*ast.FloatLit)
		return ok && w.Value == g.Value
	case *ast.StringLit:
		g, ok := got.(*ast.StringLit)
		return ok && w.Value == g.Value
	case *ast.Interp:
		g, ok := got.(*ast.Interp)
		return ok && slices.Equal(w.Texts, g.Texts) && slices.EqualFunc(w.Exprs, g.Exprs, sameTerm)
	case *ast.Unary:
		g, ok := got.(*ast.Unary)
		return ok && w.Op == g.Op && sameTerm(w.X, g.X)
	case *ast.Binary:
		g, ok := got.(*ast.Binary)
		return ok && w.Op == g.Op && sameTerm(w.L, g.L) && sameTerm(w.R, g.R)
	case *ast.Call:
		g, ok := got.(*ast.Call)
		if !ok {
			return false
		}
		if w.Pipe != nil || g.Pipe != nil {
			// Fn and Args are derived from Pipe and share its subtrees. Walk
			// only the written form to keep chains of pipes linear.
			return w.Pipe != nil && g.Pipe != nil && sameTerm(w.Pipe, g.Pipe)
		}
		return sameTerm(w.Fn, g.Fn) && slices.EqualFunc(w.Args, g.Args, sameTerm)
	case *ast.Match:
		g, ok := got.(*ast.Match)
		return ok && sameTerm(w.Scrut, g.Scrut) && slices.EqualFunc(w.Arms, g.Arms, func(a, b ast.Arm) bool {
			return samePattern(a.Pat, b.Pat) && sameTerm(a.Guard, b.Guard) && sameTerm(a.Body, b.Body)
		})
	case *ast.If:
		g, ok := got.(*ast.If)
		return ok && sameTerm(w.Cond, g.Cond) && sameTerm(w.Then, g.Then) && sameTerm(w.Else, g.Else)
	case *ast.RecordLit:
		g, ok := got.(*ast.RecordLit)
		return ok && w.Ctor == g.Ctor && slices.Equal(w.Names, g.Names) && slices.EqualFunc(w.Values, g.Values, sameTerm)
	case *ast.RecordUpdate:
		g, ok := got.(*ast.RecordUpdate)
		return ok && sameTerm(w.X, g.X) && slices.Equal(w.Names, g.Names) && slices.EqualFunc(w.Values, g.Values, sameTerm)
	case *ast.ListLit:
		g, ok := got.(*ast.ListLit)
		return ok && slices.EqualFunc(w.Elems, g.Elems, sameTerm)
	case *ast.TupleLit:
		g, ok := got.(*ast.TupleLit)
		return ok && slices.EqualFunc(w.Elems, g.Elems, sameTerm)
	case *ast.Lambda:
		g, ok := got.(*ast.Lambda)
		return ok && w.Partial == g.Partial && w.Section == g.Section &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameTerm(w.Body, g.Body)
	case *ast.BlockExpr:
		g, ok := got.(*ast.BlockExpr)
		return ok && sameBlock(w.Block, g.Block)
	case *ast.Do:
		g, ok := got.(*ast.Do)
		return ok && slices.EqualFunc(w.Stmts, g.Stmts, sameDoStatement) && sameTerm(w.Result, g.Result)
	}
	return false
}

func sameBlock(w, g *ast.Block) bool {
	return slices.EqualFunc(w.Stmts, g.Stmts, func(want, got ast.Stmt) bool {
		switch w := want.(type) {
		case *ast.LetStmt:
			g, ok := got.(*ast.LetStmt)
			return ok && w.Name == g.Name && samePattern(w.Pat, g.Pat) && sameType(w.Type, g.Type) && sameTerm(w.Value, g.Value)
		case *ast.ExprStmt:
			g, ok := got.(*ast.ExprStmt)
			return ok && sameTerm(w.X, g.X)
		case *ast.FuncDecl:
			g, ok := got.(*ast.FuncDecl)
			return ok && SameStatement(w, g)
		}
		return false
	}) && sameTerm(w.Result, g.Result)
}

func sameDoStatement(want, got ast.DoStmt) bool {
	switch w := want.(type) {
	case *ast.DoBind:
		g, ok := got.(*ast.DoBind)
		return ok && w.Name == g.Name && samePattern(w.Pat, g.Pat) && sameTerm(w.X, g.X)
	case *ast.DoLet:
		g, ok := got.(*ast.DoLet)
		return ok && w.Name == g.Name && samePattern(w.Pat, g.Pat) && sameType(w.Type, g.Type) && sameTerm(w.Value, g.Value)
	case *ast.DoExpr:
		g, ok := got.(*ast.DoExpr)
		return ok && sameTerm(w.X, g.X)
	case *ast.FuncDecl:
		g, ok := got.(*ast.FuncDecl)
		return ok && SameStatement(w, g)
	}
	return false
}
