package extract

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"sort"
	"strings"

	gt "github.com/reoring/go4t/ast"
)

type function struct {
	*extractor
	result *types.Var
	ret    gt.Type
}

// A path is an unfinished block and its current SSA names. Go object identity
// distinguishes shadowing from assignment even in if and switch initializers.
type bindings map[*types.Var]string

type path struct {
	block *gt.Block
	env   bindings
}

func (p *path) branch() *path {
	return &path{block: &gt.Block{}, env: maps.Clone(p.env)}
}

func (p *path) emit(s gt.Stmt) { p.block.Stmts = append(p.block.Stmts, s) }

func (f *function) bind(p *path, v *types.Var, value gt.Expr) {
	name := f.used.fresh(valueName(v.Name()))
	p.emit(&gt.LetStmt{Name: name, Type: f.typ(v.Type(), v.Pos()), Value: value})
	p.env[v] = name
}

func (f *function) assign(p *path, lhs, rhs []ast.Expr, op token.Token) {
	if len(lhs) != len(rhs) {
		f.fail(lhs[0].Pos(), "unsupported multiple-result assignment")
	}
	// Resolve every RHS before publishing even the first new name (x,y=y,x).
	values := make([]gt.Expr, len(rhs))
	for i, x := range rhs {
		values[i] = f.expr(p.env, x)
	}
	for i, x := range lhs {
		id, ok := ast.Unparen(x).(*ast.Ident)
		if !ok {
			f.fail(x.Pos(), "unsupported assignment target %s", types.ExprString(x))
		}
		if id.Name == "_" {
			p.emit(&gt.ExprStmt{X: values[i]})
			continue
		}
		v := f.info.ObjectOf(id).(*types.Var)
		if f.info.Defs[id] == nil && p.env[v] == "" {
			f.fail(x.Pos(), "unsupported assignment to nonlocal variable %s", id.Name)
		}
		switch op {
		case token.ASSIGN, token.DEFINE:
		case token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN, token.REM_ASSIGN:
			values[i] = &gt.Binary{Op: strings.TrimSuffix(op.String(), "="), L: ident(p.env[v]), R: values[i]}
		default:
			f.fail(x.Pos(), "unsupported assignment %s", op)
		}
		f.bind(p, v, values[i])
	}
}

func (f *function) block(p *path, list []ast.Stmt) *path {
	for _, stmt := range list {
		if p == nil {
			break
		}
		p = f.stmt(p, stmt)
	}
	return p
}

func (f *function) stmt(p *path, stmt ast.Stmt) *path {
	switch s := stmt.(type) {
	case nil, *ast.EmptyStmt:
	case *ast.BlockStmt:
		return f.block(p, s.List)
	case *ast.ReturnStmt:
		if len(s.Results) == 0 {
			p.block.Result = ident(p.env[f.result])
		} else {
			p.block.Result = f.expr(p.env, s.Results[0])
		}
		return nil
	case *ast.AssignStmt:
		f.assign(p, s.Lhs, s.Rhs, s.Tok)
	case *ast.IncDecStmt:
		id, ok := ast.Unparen(s.X).(*ast.Ident)
		if !ok {
			f.fail(s.Pos(), "unsupported assignment target %s", types.ExprString(s.X))
		}
		old := f.expr(p.env, id)
		f.bind(p, f.info.ObjectOf(id).(*types.Var), &gt.Binary{Op: s.Tok.String()[:1], L: old, R: &gt.IntLit{Value: 1}})
	case *ast.ExprStmt:
		p.emit(&gt.ExprStmt{X: f.expr(p.env, s.X)})
	case *ast.DeclStmt:
		d := s.Decl.(*ast.GenDecl)
		if d.Tok == token.CONST {
			return p // constants are lowered at each use
		}
		if d.Tok != token.VAR {
			f.fail(s.Pos(), "unsupported local declaration %s", d.Tok)
		}
		for _, spec := range d.Specs {
			v := spec.(*ast.ValueSpec)
			if len(v.Values) == 0 {
				for _, id := range v.Names {
					obj := f.info.Defs[id].(*types.Var)
					f.bind(p, obj, f.zero(obj.Type(), id.Pos()))
				}
				continue
			}
			lhs := make([]ast.Expr, len(v.Names))
			for i, id := range v.Names {
				lhs[i] = id
			}
			f.assign(p, lhs, v.Values, token.DEFINE)
		}
	case *ast.IfStmt:
		f.stmt(p, s.Init)
		yes, no := p.branch(), p.branch()
		p.block.Result = &gt.If{Cond: f.expr(p.env, s.Cond), Then: blockExpr(yes), Else: blockExpr(no)}
		return f.join(p, f.block(yes, s.Body.List), f.stmt(no, s.Else))
	case *ast.SwitchStmt:
		return f.switchStmt(p, s)
	default:
		f.fail(s.Pos(), "unsupported Go statement %T", s)
	}
	return p
}

func blockExpr(p *path) gt.Expr { return &gt.BlockExpr{Block: p.block} }

func (f *function) switchStmt(p *path, s *ast.SwitchStmt) *path {
	f.stmt(p, s.Init)
	var tag string
	if s.Tag != nil {
		tag = f.used.fresh("_tag")
		p.emit(&gt.LetStmt{Name: tag, Value: f.expr(p.env, s.Tag)})
		f.requireEquality(f.info.TypeOf(s.Tag), s.Tag.Pos())
	}
	var exits []*path
	var fallback []ast.Stmt
	current := p
	for _, stmt := range s.Body.List {
		clause := stmt.(*ast.CaseClause)
		body := clause.Body
		if n := len(body); n > 0 {
			if b, ok := body[n-1].(*ast.BranchStmt); ok && b.Tok == token.BREAK && b.Label == nil {
				body = body[:n-1]
			}
		}
		if clause.List == nil {
			fallback = body
			continue
		}
		var cond gt.Expr
		for _, x := range clause.List {
			test := f.expr(p.env, x)
			if tag != "" {
				test = &gt.Binary{Op: "==", L: ident(tag), R: test}
			}
			if cond == nil {
				cond = test
			} else {
				cond = &gt.Binary{Op: "||", L: cond, R: test}
			}
		}
		yes, no := p.branch(), p.branch()
		current.block.Result = &gt.If{Cond: cond, Then: blockExpr(yes), Else: blockExpr(no)}
		exits = append(exits, f.block(yes, body))
		current = no
	}
	return f.join(p, append(exits, f.block(current, fallback))...)
}

// A single open branch takes the remaining statements directly. At a merge,
// share the tail in a local function instead of copying it exponentially.
// Only bindings changed on an incoming edge need new parameters.
func (f *function) join(p *path, paths ...*path) *path {
	open := paths[:0]
	for _, branch := range paths {
		if branch != nil {
			open = append(open, branch)
		}
	}
	if len(open) == 0 {
		return nil
	}
	if len(open) == 1 {
		return open[0]
	}
	var changed []*types.Var
	for v, old := range p.env {
		for _, branch := range open {
			if branch.env[v] != old {
				changed = append(changed, v)
				break
			}
		}
	}
	sort.Slice(changed, func(i, j int) bool { return changed[i].Pos() < changed[j].Pos() })
	next := &gt.FuncDecl{Name: f.used.fresh("_next"), Ret: f.ret, Body: &gt.Block{}}
	for _, v := range changed {
		name := f.used.fresh(valueName(v.Name()))
		next.Params = append(next.Params, gt.Param{Name: name, Type: f.typ(v.Type(), v.Pos())})
		p.env[v] = name
	}
	for _, branch := range open {
		call := &gt.Call{Fn: ident(next.Name)}
		for _, v := range changed {
			call.Args = append(call.Args, ident(branch.env[v]))
		}
		branch.block.Result = call
	}
	p.emit(next)
	return &path{block: next.Body, env: p.env}
}
