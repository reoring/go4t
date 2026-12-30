package symbolic

import (
	"fmt"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// Extending a scope never changes an earlier binding. A local helper captures
// its declaration group, not the caller's bindings or later shadowing lets.
type lowerEnv struct {
	outer    *lowerEnv
	name     string
	value    lowerValue
	fn       *ast.FuncDecl
	captured *lowerEnv
}

func (env *lowerEnv) lookup(name string) *lowerEnv {
	for env != nil && env.name != name {
		env = env.outer
	}
	return env
}

func (l *lowerer) call(fn *ast.FuncDecl, env *lowerEnv, args []lowerValue) (lowerValue, error) {
	if fn.Extern != nil {
		return lowerValue{}, fmt.Errorf("%w: extern %s", ErrUnsupported, fn.Name)
	}
	for i, param := range fn.Params {
		env = &lowerEnv{outer: env, name: param.Name, value: args[i]}
	}
	return l.block(env, fn.Body)
}

func (l *lowerer) block(env *lowerEnv, block *ast.Block) (lowerValue, error) {
	if err := l.charge(len(block.Stmts)); err != nil {
		return lowerValue{}, err
	}
	for i := 0; i < len(block.Stmts); i++ {
		switch stmt := block.Stmts[i].(type) {
		case *ast.LetStmt:
			v, err := l.expr(env, stmt.Value)
			if err != nil {
				return lowerValue{}, err
			}
			if stmt.Pat == nil {
				env = &lowerEnv{outer: env, name: stmt.Name, value: v}
			} else {
				// The type checker has already proved irrefutability.
				types.BindStructuralPattern(stmt.Pat, v, l.Program.RecordPats, func(r lowerValue, i int) lowerValue {
					return lowerValue{scalar: r.fields[i]}
				}, func(name string, value lowerValue) {
					env = &lowerEnv{outer: env, name: name, value: value}
				})
			}
		case *ast.ExprStmt:
			if _, err := l.expr(env, stmt.X); err != nil {
				return lowerValue{}, err
			}
		case *ast.FuncDecl:
			outer := env
			for ; i < len(block.Stmts); i++ {
				fn, ok := block.Stmts[i].(*ast.FuncDecl)
				if !ok {
					break
				}
				env = &lowerEnv{outer: env, name: fn.Name, fn: fn}
			}
			i--
			for p := env; p != outer; p = p.outer {
				p.captured = env
			}
		}
	}
	return l.expr(env, block.Result)
}

func (l *lowerer) scalar(env *lowerEnv, e ast.Expr) (*Expr, error) {
	v, err := l.expr(env, e)
	if err == nil && v.scalar == nil {
		err = fmt.Errorf("%w: %s: expected a scalar", ErrUnsupported, e.GetPos())
	}
	return v.scalar, err
}

func (l *lowerer) expr(env *lowerEnv, e ast.Expr) (lowerValue, error) {
	if err := l.charge(1); err != nil {
		return lowerValue{}, err
	}
	ann := types.AnnOf(e)
	switch x := e.(type) {
	case *ast.IntLit:
		return lowerValue{scalar: l.literal("Int", x.Value)}, nil
	case *ast.BoolLit:
		return lowerValue{scalar: l.boolean(x.Value)}, nil
	case *ast.Ident:
		switch ann.Ref {
		case types.RefLocal:
			if b := env.lookup(x.Name); b != nil && b.fn == nil {
				return b.value, nil
			}
		case types.RefCtor:
			if l.enum(ann.Ctor.Data) {
				return lowerValue{scalar: l.tags[ann.Ctor.Name]}, nil
			}
		case types.RefFunc:
			if f := l.Program.Funcs[x.Name]; f.Constant != nil {
				return l.call(f.Decl, nil, nil)
			}
		}
	case *ast.Call:
		id, ok := x.Fn.(*ast.Ident)
		if !ok {
			break
		}
		var fn *ast.FuncDecl
		var scope *lowerEnv
		switch a := types.AnnOf(id); a.Ref {
		case types.RefCtor:
			return l.record(env, a.Ctor, nil, nil, x.Args)
		case types.RefFunc:
			fn = l.Program.Funcs[id.Name].Decl
		case types.RefLocal:
			if b := env.lookup(id.Name); b != nil {
				fn, scope = b.fn, b.captured
			}
		}
		if fn == nil {
			break
		}
		args := make([]lowerValue, len(x.Args))
		for i, arg := range x.Args {
			v, err := l.expr(env, arg)
			if err != nil {
				return lowerValue{}, err
			}
			args[i] = v
		}
		return l.call(fn, scope, args)
	case *ast.BlockExpr:
		return l.block(env, x.Block)
	case *ast.RecordLit:
		return l.record(env, ann.Ctor, nil, ann.FieldIndexes, x.Values)
	case *ast.RecordUpdate:
		base, err := l.expr(env, x.X)
		if err != nil {
			return lowerValue{}, err
		}
		return l.record(env, ann.Ctor, base.fields, ann.FieldIndexes, x.Values)
	case *ast.Field:
		base, err := l.expr(env, x.X)
		if err != nil {
			return lowerValue{}, err
		}
		return lowerValue{scalar: base.fields[ann.FieldIndex]}, nil
	case *ast.If:
		cond, err := l.scalar(env, x.Cond)
		if err != nil {
			return lowerValue{}, err
		}
		yes, err := l.expr(env, x.Then)
		if err != nil {
			return lowerValue{}, err
		}
		no, err := l.expr(env, x.Else)
		if err != nil {
			return lowerValue{}, err
		}
		return l.choose(cond, yes, no)
	case *ast.Match:
		return l.match(env, x)
	case *ast.Binary:
		return l.binary(env, x)
	case *ast.Unary:
		a, err := l.scalar(env, x.X)
		if err != nil {
			return lowerValue{}, err
		}
		switch x.Op {
		case "-":
			return lowerValue{scalar: l.combine("-", "Int", l.literal("Int", 0), a, nil)}, nil
		case "!":
			return lowerValue{scalar: l.combine("!", "Bool", a, nil, nil)}, nil
		}
	}
	return lowerValue{}, fmt.Errorf("%w: %s: unsupported expression %T", ErrUnsupported, e.GetPos(), e)
}

// Checked Arms already expand alternatives in order. Build the first-match
// decision from the end; exhaustiveness makes the last body a valid fallback.
func (l *lowerer) match(env *lowerEnv, x *ast.Match) (lowerValue, error) {
	scrut, err := l.scalar(env, x.Scrut)
	if err != nil {
		return lowerValue{}, err
	}
	if scrut.Type == "Int" {
		return lowerValue{}, fmt.Errorf("%w: %s: expected Bool or enum match", ErrUnsupported, x.Pos)
	}
	var result lowerValue
	for i := len(x.Arms) - 1; i >= 0; i-- {
		arm := x.Arms[i]
		branch, when, err := l.pattern(env, arm.Pat, scrut)
		if err != nil {
			return lowerValue{}, err
		}
		if arm.Guard != nil {
			guard, err := l.scalar(branch, arm.Guard)
			if err != nil {
				return lowerValue{}, err
			}
			when = l.combine("&&", "Bool", when, guard, nil)
		}
		body, err := l.expr(branch, arm.Body)
		if err != nil {
			return lowerValue{}, err
		}
		if i == len(x.Arms)-1 {
			result = body
		} else if result, err = l.choose(when, body, result); err != nil {
			return lowerValue{}, err
		}
	}
	return result, nil
}

func (l *lowerer) pattern(env *lowerEnv, pat ast.Pattern, x *Expr) (*lowerEnv, *Expr, error) {
	switch p := pat.(type) {
	case *ast.PWild:
		return env, l.boolean(true), nil
	case *ast.PVar:
		return &lowerEnv{outer: env, name: p.Name, value: lowerValue{scalar: x}}, l.boolean(true), nil
	case *ast.PAs:
		return l.pattern(&lowerEnv{outer: env, name: p.Name, value: lowerValue{scalar: x}}, p.Pat, x)
	case *ast.PLit:
		if b, ok := p.X.(*ast.BoolLit); ok {
			if b.Value {
				return env, x, nil
			}
			return env, l.combine("!", "Bool", x, nil, nil), nil
		}
	case *ast.PCtor:
		if tag := l.tags[p.Name]; tag != nil {
			return env, l.combine("==", "Bool", x, tag, nil), nil
		}
	}
	return nil, nil, fmt.Errorf("%w: %s: unsupported pattern %T", ErrUnsupported, pat.GetPos(), pat)
}
