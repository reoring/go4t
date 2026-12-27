package extract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"github.com/reoring/go4t/internal/freshness"
)

// Freshness reports the requirements reached on each abstract execution of a
// Go function. A call summary is trusted; no callee bodies are followed. The
// caller must check for empty results, missing guards and stability of each use.
func Freshness(path, function string, b freshness.Bindings) (uses []freshness.Use, err error) {
	s, err := Load(path)
	if err != nil {
		return nil, fmt.Errorf("freshness %s: %w", function, err)
	}
	defer func() {
		if r := recover(); r != nil {
			if failure, ok := r.(unsupported); ok {
				uses, err = nil, fmt.Errorf("freshness %s: %w", function, failure.error)
			} else {
				panic(r)
			}
		}
	}()
	f := &freshnessFlow{
		extractor: &extractor{Package: s}, bindings: b,
		clocks: make(map[string]bool), paths: 1,
	}
	for _, obs := range b.Observe {
		if obs.Clock != "" {
			f.clocks[obs.Clock] = true
		}
	}
	decl := f.root(function)
	if decl == nil || decl.Body == nil {
		return nil, fmt.Errorf("freshness %s: no Go function body in %s", function, path)
	}
	sig := s.info.Defs[decl.Name].Type().(*types.Signature)
	if sig.TypeParams().Len() != 0 || sig.RecvTypeParams().Len() != 0 {
		f.fail(decl.Pos(), "unsupported generic function")
	}
	p := &freshPath{
		env: make(map[*types.Var]freshValue), known: make(map[*freshSource]bool),
		guards: make(map[freshness.Fact]*freshSource),
	}
	if v := sig.Recv(); v != nil {
		p.env[v] = opaqueValue(v.Type())
	}
	for i := range sig.Params().Len() {
		v := sig.Params().At(i)
		p.env[v] = opaqueValue(v.Type())
	}
	for i := range sig.Results().Len() {
		p.env[sig.Results().At(i)] = freshValue{} // zero-initialized named results
	}
	f.block(p, decl.Body.List, func(*freshPath) {})
	return f.uses, nil
}

type freshnessFlow struct {
	*extractor
	bindings freshness.Bindings
	clocks   map[string]bool
	paths    int
	uses     []freshness.Use
}

func (f *freshnessFlow) root(name string) *ast.FuncDecl {
	if fn, ok := f.pkg.Scope().Lookup(name).(*types.Func); ok {
		return f.decls[fn]
	}
	// Load indexes only package-level functions. Use the same receiver
	// identity as at a method call, not the spelling of its receiver variable.
	for _, file := range f.files {
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil {
				sig := f.info.Defs[fn.Name].Type().(*types.Signature)
				if f.methodName(sig.Recv().Type(), fn.Name.Name) == name {
					return fn
				}
			}
		}
	}
	return nil
}

func (f *freshnessFlow) methodName(t types.Type, method string) string {
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj().Parent() != f.pkg.Scope() {
		return ""
	}
	return n.Obj().Name() + "." + method
}

// A source is immutable. Copies of a Boolean share its identity, including
// across negation. A clock source has a site but no fact; an opaque Boolean
// has neither. Only an actual test of a Boolean can establish its signed fact.
type freshSource struct {
	site  freshness.Site
	since int // index in the path's interference history at observation time
	fact  string
}

type freshValue struct {
	source *freshSource
	neg    bool // with a nil source, the Boolean constant itself
}

func booleanType(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsBoolean != 0
}

func opaqueValue(t types.Type) freshValue {
	if booleanType(t) {
		return freshValue{source: &freshSource{}}
	}
	return freshValue{}
}

type freshPath struct {
	env     map[*types.Var]freshValue
	known   map[*freshSource]bool
	guards  map[freshness.Fact]*freshSource
	changes []freshness.Change
}

func (p *freshPath) truth(v freshValue) (bool, bool) {
	if v.source == nil {
		return v.neg, true
	}
	truth, ok := p.known[v.source]
	return truth != v.neg, ok
}

// Comparing with a known Boolean preserves provenance, possibly inverted.
// Equality between unrelated unknown bits proves neither bit individually.
func (p *freshPath) boolEquality(a, b freshValue) freshValue {
	if a.source == b.source {
		return freshValue{neg: a.neg == b.neg}
	}
	truth, known := p.truth(a)
	if !known {
		truth, known = p.truth(b)
		b = a
	}
	if !known {
		return opaqueValue(types.Typ[types.Bool])
	}
	if !truth {
		b.neg = !b.neg
	}
	return b
}

func (p *freshPath) assume(src *freshSource, truth bool) {
	p.known[src] = truth
	if src.fact != "" {
		fact := freshness.Fact{Name: src.fact, Negated: !truth}
		// Testing an old alias again must not displace a newer recheck.
		if prev := p.guards[fact]; prev == nil || src.since >= prev.since {
			p.guards[fact] = src
		}
	}
}

// Explore both continuations in source order. Count complete paths, including
// exits, rather than truncating the set of answers at a particular sink.
func (f *freshnessFlow) test(p *freshPath, pos token.Pos, v freshValue, next func(*freshPath, bool)) {
	if truth, ok := p.truth(v); ok {
		next(p, truth)
		return
	}
	const pathBudget = 1024
	f.paths++
	if f.paths > pathBudget {
		f.fail(pos, "freshness path budget exceeded (%d)", pathBudget)
	}
	// The prefix can be shared, but neither branch may append into the other.
	p.changes = slices.Clip(p.changes)
	other := &freshPath{
		env: maps.Clone(p.env), known: maps.Clone(p.known),
		guards: maps.Clone(p.guards), changes: p.changes,
	}
	p.assume(v.source, !v.neg)
	other.assume(v.source, v.neg)
	next(p, true)
	next(other, false)
}

// A continuation is invoked once for each path still open. Return evaluates
// its operands for effects but never invokes the rest of the enclosing block.
type freshNext func(*freshPath)

func (f *freshnessFlow) block(p *freshPath, list []ast.Stmt, next freshNext) {
	if len(list) == 0 {
		next(p)
		return
	}
	f.stmt(p, list[0], func(p *freshPath) { f.block(p, list[1:], next) })
}

func (f *freshnessFlow) stmt(p *freshPath, stmt ast.Stmt, next freshNext) {
	switch s := stmt.(type) {
	case nil, *ast.EmptyStmt:
		next(p)
	case *ast.BlockStmt:
		f.block(p, s.List, next)
	case *ast.ReturnStmt:
		f.values(p, s.Results, func(*freshPath, []freshValue) {})
	case *ast.ExprStmt:
		f.expr(p, s.X, func(p *freshPath, _ freshValue) { next(p) })
	case *ast.AssignStmt:
		if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
			f.fail(s.Pos(), "unsupported assignment %s", s.Tok)
		}
		f.assign(p, s.Lhs, s.Rhs, next)
	case *ast.DeclStmt:
		d := s.Decl.(*ast.GenDecl)
		switch d.Tok {
		case token.CONST:
			next(p) // go/types resolves constants at each use
		case token.VAR:
			f.vars(p, d.Specs, next)
		default:
			f.fail(s.Pos(), "unsupported local declaration %s", d.Tok)
		}
	case *ast.IfStmt:
		f.stmt(p, s.Init, func(p *freshPath) {
			f.expr(p, s.Cond, func(p *freshPath, v freshValue) {
				f.test(p, s.Cond.Pos(), v, func(p *freshPath, yes bool) {
					if yes {
						f.block(p, s.Body.List, next)
					} else {
						f.stmt(p, s.Else, next)
					}
				})
			})
		})
	default:
		f.fail(s.Pos(), "unsupported Go statement %T", s)
	}
}

func (f *freshnessFlow) vars(p *freshPath, specs []ast.Spec, next freshNext) {
	if len(specs) == 0 {
		next(p)
		return
	}
	s := specs[0].(*ast.ValueSpec)
	lhs := make([]ast.Expr, len(s.Names))
	for i, id := range s.Names {
		lhs[i] = id
	}
	f.assign(p, lhs, s.Values, func(p *freshPath) { f.vars(p, specs[1:], next) })
}

func (f *freshnessFlow) assign(p *freshPath, lhs, rhs []ast.Expr, next freshNext) {
	if len(rhs) != 0 && len(lhs) != len(rhs) {
		f.fail(lhs[0].Pos(), "unsupported multiple-result assignment")
	}
	// All RHS expressions see the old bindings, even for swaps and :=.
	f.values(p, rhs, func(p *freshPath, values []freshValue) {
		for i, x := range lhs {
			id, ok := ast.Unparen(x).(*ast.Ident)
			if !ok {
				f.fail(x.Pos(), "unsupported assignment target %s", types.ExprString(x))
			}
			if id.Name == "_" {
				continue
			}
			v := f.info.ObjectOf(id).(*types.Var)
			if _, local := p.env[v]; !local && f.info.Defs[id] == nil {
				f.fail(x.Pos(), "unsupported assignment to nonlocal variable %s", id.Name)
			}
			var value freshValue
			if len(values) != 0 {
				value = values[i]
			}
			p.env[v] = value
		}
		next(p)
	})
}
