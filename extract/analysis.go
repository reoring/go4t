package extract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// A decision is a closed set of typed Go bodies. Keep the resolved calls so
// lowering cannot independently choose which helpers or library calls to trust.
type decision struct {
	*Package
	roots  []*types.Func
	bodies map[*types.Func]*ast.FuncDecl // nil while visiting a helper
	calls  map[*ast.CallExpr]callee
	shapes map[*types.Struct]shape
}

// Only a deliberate subset rejection unwinds analysis or translation.
type unsupported struct{ error }

func (s *Package) fail(pos token.Pos, format string, args ...any) {
	panic(unsupported{fmt.Errorf("%s: %s", s.fset.Position(pos), fmt.Sprintf(format, args...))})
}

func extractError(name *string, err *error) {
	if r := recover(); r != nil {
		failure, ok := r.(unsupported)
		if !ok {
			panic(r)
		}
		*err = fmt.Errorf("extract %s: %w", *name, failure.error)
	}
}

func (s *Package) analyze(requested []string) (out *decision, err error) {
	d := &decision{
		Package: s,
		roots:   make([]*types.Func, len(requested)),
		bodies:  make(map[*types.Func]*ast.FuncDecl),
		calls:   make(map[*ast.CallExpr]callee),
		shapes:  make(map[*types.Struct]shape),
	}
	for i, name := range requested {
		fn, ok := s.pkg.Scope().Lookup(name).(*types.Func)
		if !ok {
			return nil, fmt.Errorf("extract %s: no package-level function in %s", name, s.path)
		}
		d.roots[i] = fn
	}
	var name string
	defer extractError(&name, &err)
	for _, fn := range d.roots {
		name = fn.Name()
		d.function(fn, fn.Pos())
	}
	return d, nil
}

func (d *decision) function(fn *types.Func, pos token.Pos) {
	if body, seen := d.bodies[fn]; seen {
		if body == nil {
			d.fail(pos, "unsupported recursive call to %s", fn.Name())
		}
		return
	}
	sig := fn.Type().(*types.Signature)
	decl := d.decls[fn]
	if decl == nil || decl.Body == nil || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() != 1 {
		d.fail(fn.Pos(), "unsupported function %s: require a non-generic, non-variadic Go body with one result", fn.Name())
	}
	result := sig.Results().At(0).Type()
	if d.value(result, fn.Pos()) == projected {
		d.fail(fn.Pos(), "unsupported result of projected Go type %s", result)
	}
	for i := range sig.Params().Len() {
		d.value(sig.Params().At(i).Type(), fn.Pos())
	}
	d.bodies[fn] = nil
	if d.block(decl.Body.List) {
		d.fail(decl.End(), "unsupported fallthrough in %s", fn.Name())
	}
	d.bodies[fn] = decl
}

// A record may carry opaque fields through a decision as long as it never
// observes, constructs, compares or returns them. This is independent of the
// target language's scalar types, integer widths and record representation.
type shape uint8

const (
	scalarValue shape = iota
	projected
	reference
)

func (s *Package) isTime(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg() != s.pkg && n.Obj().Pkg().Path() == "time" && n.Obj().Name() == "Time"
}

func (d *decision) shape(t types.Type) shape {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Kind() != types.UnsafePointer && u.Kind() != types.UntypedNil {
			return scalarValue
		}
	case *types.Struct:
		if d.isTime(t) {
			return scalarValue
		}
		if kind, ok := d.shapes[u]; ok {
			return kind
		}
		kind := scalarValue
		for i := range u.NumFields() {
			if d.shape(u.Field(i).Type()) != scalarValue {
				kind = projected
				break
			}
		}
		d.shapes[u] = kind
		return kind
	case *types.Array:
		if d.shape(u.Elem()) == scalarValue {
			return scalarValue
		}
	}
	return reference
}

func (d *decision) value(t types.Type, pos token.Pos) shape {
	kind := d.shape(t)
	if kind == reference {
		d.fail(pos, "unsupported Go type %s", t)
	}
	return kind
}

func (d *decision) construct(t types.Type, pos token.Pos) {
	if d.value(t, pos) == projected {
		d.fail(pos, "unsupported construction of projected Go type %s", t)
	}
}

func (d *decision) equality(x ast.Expr, pos token.Pos) {
	if t := d.info.TypeOf(x); d.shape(t) != scalarValue {
		d.fail(pos, "unsupported equality on Go type %s", t)
	}
}

// Only parameters, results and local variables can be read or rebound. Go's
// typed scopes already distinguish shadowing, including mixed := assignments.
func (d *decision) local(v *types.Var) bool {
	return v.Pkg() == d.pkg && v.Parent() != d.pkg.Scope()
}

func (d *decision) target(x ast.Expr) *ast.Ident {
	id, ok := ast.Unparen(x).(*ast.Ident)
	if !ok {
		d.fail(x.Pos(), "unsupported assignment target %s", types.ExprString(x))
	}
	return id
}

// The result says whether control can reach the following statement. Do not
// follow calls after an unconditional return, including across branch joins.
func (d *decision) block(list []ast.Stmt) bool {
	for _, stmt := range list {
		if !d.stmt(stmt) {
			return false
		}
	}
	return true
}

func (d *decision) stmt(stmt ast.Stmt) bool {
	switch s := stmt.(type) {
	case nil, *ast.EmptyStmt:
	case *ast.BlockStmt:
		return d.block(s.List)
	case *ast.ReturnStmt:
		for _, x := range s.Results {
			d.expr(x)
		}
		return false
	case *ast.AssignStmt:
		if len(s.Lhs) != len(s.Rhs) {
			d.fail(s.Lhs[0].Pos(), "unsupported multiple-result assignment")
		}
		for _, x := range s.Rhs {
			d.expr(x)
		}
		for _, x := range s.Lhs {
			id := d.target(x)
			if id.Name != "_" && !d.local(d.info.ObjectOf(id).(*types.Var)) {
				d.fail(x.Pos(), "unsupported assignment to nonlocal variable %s", id.Name)
			}
		}
	case *ast.IncDecStmt:
		d.expr(d.target(s.X))
	case *ast.ExprStmt:
		d.expr(s.X)
	case *ast.DeclStmt:
		decl := s.Decl.(*ast.GenDecl)
		if decl.Tok == token.CONST {
			return true
		}
		if decl.Tok != token.VAR {
			d.fail(s.Pos(), "unsupported local declaration %s", decl.Tok)
		}
		for _, spec := range decl.Specs {
			v := spec.(*ast.ValueSpec)
			if len(v.Values) != 0 && len(v.Names) != len(v.Values) {
				d.fail(v.Names[0].Pos(), "unsupported multiple-result assignment")
			}
			for _, x := range v.Values {
				d.expr(x)
			}
			for _, id := range v.Names {
				if len(v.Values) == 0 {
					d.construct(d.info.Defs[id].Type(), id.Pos())
				} else if id.Name != "_" {
					d.value(d.info.Defs[id].Type(), id.Pos())
				}
			}
		}
	case *ast.IfStmt:
		d.stmt(s.Init)
		d.expr(s.Cond)
		yes, no := d.block(s.Body.List), d.stmt(s.Else)
		return yes || no
	case *ast.SwitchStmt:
		d.stmt(s.Init)
		if s.Tag != nil {
			d.expr(s.Tag)
			d.equality(s.Tag, s.Tag.Pos())
		}
		open := false
		fallback := switchCases(s, func(tests []ast.Expr, body []ast.Stmt) {
			for _, x := range tests {
				d.expr(x)
			}
			open = d.block(body) || open
		})
		return d.block(fallback) || open
	default:
		d.fail(s.Pos(), "unsupported Go statement %T", s)
	}
	return true
}

// A trailing break has the same continuation as the end of a case. The
// default body is the fallback regardless of its position in the source.
func switchCases(s *ast.SwitchStmt, visit func([]ast.Expr, []ast.Stmt)) []ast.Stmt {
	var fallback []ast.Stmt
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
		} else {
			visit(clause.List, body)
		}
	}
	return fallback
}
