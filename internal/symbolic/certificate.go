package symbolic

import (
	"fmt"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Proving a different true law, even about the same model, is not evidence.
// Bind the typed claims independently of the producer and its proof tactics.
func (c certificate) validate(p *types.Program, region string) (int, error) {
	entry := p.Modules[len(p.Modules)-1]
	file := entry.Files[len(entry.Files)-1]
	if file.Name != c.m.ProofFile || len(file.Decls) != 7 {
		return 0, fmt.Errorf("expected one region and three explicit proofs")
	}
	v := certificateView{c, p, entry.Path}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || fn.Name != c.region || p.Owners[fn.Name] != entry.Path || p.Funcs[fn.Name].Decl != fn ||
		len(fn.TParams) != 0 || len(fn.Params) != 1 || fn.Params[0].Name != c.state || fn.Body == nil || len(fn.Body.Stmts) != 0 {
		return 0, fmt.Errorf("unexpected region declaration")
	}
	want, err := parser.ParseExpr(region, ast.Pos{Line: 1, Col: 1})
	if err != nil {
		return 0, fmt.Errorf("parsing region: %w", err)
	}
	sig := p.Funcs[fn.Name].Scheme.Type
	if !v.data(sig.Params[0], "State") || types.Unalias(sig.Ret) != types.Bool || !v.regionMatches(fn.Body.Result, want) {
		return 0, fmt.Errorf("region differs from the selected target and strengthening")
	}
	branches := 0
	for i, name := range c.names {
		law, ok := file.Decls[1+2*i].(*ast.LawDecl)
		proof, explicit := file.Decls[2+2*i].(*ast.ProofDecl)
		if !ok || !explicit || law.Name != name || proof.Name != name || !proof.Inline || proof.Implicit ||
			p.Owners[name] != entry.Path || p.Laws[name].Decl != law || p.Laws[name].Proof.Decl != proof || !v.statement(i, law) {
			return 0, fmt.Errorf("unexpected statement or missing proof of %s", name)
		}
		if i == 1 && !v.coverage(proof.Body) {
			return 0, fmt.Errorf("preservation must match every event in declaration order")
		}
		n, valid := proofTactic(proof.Body)
		if !valid {
			return 0, fmt.Errorf("unexpected proof tactic in %s", name)
		}
		branches += n
	}
	return branches, nil
}

type certificateView struct {
	certificate
	p     *types.Program
	owner string
}

func (v certificateView) data(t types.Type, name string) bool {
	con, ok := types.Unalias(t).(*types.TCon)
	return ok && con.Name == name && v.p.Owners[name] == v.owner && v.m.Program.Owners[name] == v.owner
}

func (v certificateView) statement(i int, law *ast.LawDecl) bool {
	truth, ok := law.RHS.(*ast.BoolLit)
	if !law.Predicate || !ok || !truth.Value || len(law.TParams) != 0 || len(law.Params) != [...]int{0, 2, 1}[i] {
		return false
	}
	if i == 0 {
		args, ok := v.call(law.LHS, v.region, 1)
		if !ok || law.Requires != nil {
			return false
		}
		_, ok = v.call(args[0], "initial", 0)
		return ok
	}
	params := v.p.Laws[law.Name].ParamTypes
	if law.Params[0].Name != v.state || !v.data(params[0], "State") {
		return false
	}
	if i == 2 {
		return v.predicate(law.Requires, v.region) && v.predicate(law.LHS, v.m.Target)
	}
	premise, goal := law.Requires, law.LHS
	if premise == nil && v.m.Allowed == "" {
		or, ok := goal.(*ast.Binary)
		if !ok || or.Op != "||" {
			return false
		}
		not, ok := or.L.(*ast.Unary)
		if !ok || not.Op != "!" {
			return false
		}
		premise, goal = not.X, or.R
	}
	if v.m.Allowed != "" {
		and, ok := premise.(*ast.Binary)
		if !ok || and.Op != "&&" || !v.transition(and.R, v.m.Allowed) {
			return false
		}
		premise = and.L
	}
	args, ok := v.call(goal, v.region, 1)
	return ok && law.Params[1].Name == v.event && v.data(params[1], "Event") && v.predicate(premise, v.region) && v.transition(args[0], "step")
}

func proofLocal(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && !id.Placeholder && id.Name == name && types.AnnOf(id).Ref == types.RefLocal
}

// A name shadowing the prelude can be qualified by the compiler. Check both
// its canonical identity and the source spelling in the original module.
func (v certificateView) call(e ast.Expr, name string, arity int) ([]ast.Expr, bool) {
	call, ok := e.(*ast.Call)
	if !ok || call.Pipe != nil || len(call.Args) != arity {
		return nil, false
	}
	id, ok := call.Fn.(*ast.Ident)
	if !ok || id.Placeholder || types.AnnOf(id).Ref != types.RefFunc || v.p.Owners[id.Name] != v.owner || v.p.ModuleNames[id.Name] != name {
		return nil, false
	}
	if name == v.region {
		return call.Args, id.Name == v.region
	}
	p := v.m.Program
	return call.Args, p.Funcs[id.Name] != nil && p.Owners[id.Name] == v.owner && p.ModuleNames[id.Name] == name
}

func (v certificateView) predicate(e ast.Expr, name string) bool {
	args, ok := v.call(e, name, 1)
	return ok && proofLocal(args[0], v.state)
}

func (v certificateView) transition(e ast.Expr, name string) bool {
	args, ok := v.call(e, name, 2)
	return ok && proofLocal(args[0], v.state) && proofLocal(args[1], v.event)
}

// Match the expression on the external binder s, not an equivalent formula
// or a declaration supplied by the artifact. Its first conjunct is mandatory.
func (v certificateView) regionMatches(got, want ast.Expr) bool {
	for {
		and, ok := got.(*ast.Binary)
		if !ok || and.Op != "&&" {
			break
		}
		other, ok := want.(*ast.Binary)
		if !ok || other.Op != "&&" || !v.scalar(and.R, other.R) {
			return false
		}
		got, want = and.L, other.L
	}
	call, ok := want.(*ast.Call)
	if !ok || call.Pipe != nil || len(call.Args) != 1 {
		return false
	}
	fn, ok := call.Fn.(*ast.Ident)
	return ok && fn.Name == v.m.Target && sourceState(call.Args[0]) && v.predicate(got, v.m.Target)
}

func sourceState(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && !id.Placeholder && id.Name == "s"
}

// Only scalar renderings can strengthen the region. In particular a block
// cannot introduce a binding that changes what a later field denotes.
func (v certificateView) scalar(got, want ast.Expr) bool {
	switch x := got.(type) {
	case *ast.BoolLit:
		y, ok := want.(*ast.BoolLit)
		return ok && x.Value == y.Value
	case *ast.IntLit:
		y, ok := want.(*ast.IntLit)
		return ok && x.Value == y.Value
	case *ast.Ident:
		y, ok := want.(*ast.Ident)
		a := types.AnnOf(x)
		return ok && a.Ref == types.RefCtor && len(a.Ctor.Fields) == 0 && v.constructor(x.Name, y.Name)
	case *ast.Field:
		y, ok := want.(*ast.Field)
		a := types.AnnOf(x)
		return ok && x.Name == y.Name && sourceState(y.X) && proofLocal(x.X, v.state) && a.Ctor == v.p.DataTypes["State"].Ctors[0] &&
			a.Ctor.Name == v.m.Program.DataTypes["State"].Ctors[0].Name && v.m.Fields[a.FieldIndex].Name == y.Name
	case *ast.Unary:
		y, ok := want.(*ast.Unary)
		return ok && x.Op == y.Op && v.scalar(x.X, y.X)
	case *ast.Binary:
		y, ok := want.(*ast.Binary)
		switch x.Op {
		case "&&", "||", "==", "!=", "<", "<=", ">", ">=", "+", "-", "*":
			return ok && x.Op == y.Op && v.scalar(x.L, y.L) && v.scalar(x.R, y.R)
		}
	case *ast.If:
		y, ok := want.(*ast.If)
		return ok && v.scalar(x.Cond, y.Cond) && v.scalar(x.Then, y.Then) && v.scalar(x.Else, y.Else)
	case *ast.Match:
		y, ok := want.(*ast.Match)
		if !ok {
			return false
		}
		id, positive, checked := proofEnumTest(x)
		name, polarity, requested := proofEnumTest(y)
		return checked && requested && positive == polarity && v.constructor(id, name) && v.scalar(x.Scrut, y.Scrut)
	case *ast.BlockExpr:
		y, ok := want.(*ast.BlockExpr)
		return ok && len(x.Block.Stmts) == 0 && len(y.Block.Stmts) == 0 && v.scalar(x.Block.Result, y.Block.Result)
	}
	return false
}

func (v certificateView) constructor(id, name string) bool {
	return v.p.Owners[id] == v.owner && v.p.ModuleNames[id] == name &&
		v.m.Program.Owners[id] == v.owner && v.m.Program.ModuleNames[id] == name
}

// A constructor test needs no Eq instance. No guards, variable binders or
// other expressions can hide a different test inside the two branch bodies.
func proofEnumTest(x *ast.Match) (label string, positive, ok bool) {
	if x.SourceArms != nil || len(x.Arms) != 2 || x.Arms[0].Guard != nil || x.Arms[1].Guard != nil {
		return "", false, false
	}
	ctor, first := x.Arms[0].Pat.(*ast.PCtor)
	_, rest := x.Arms[1].Pat.(*ast.PWild)
	a, left := x.Arms[0].Body.(*ast.BoolLit)
	b, right := x.Arms[1].Body.(*ast.BoolLit)
	if !first || len(ctor.Args) != 0 || !rest || !left || !right || a.Value == b.Value {
		return "", false, false
	}
	return ctor.Name, a.Value, true
}

func (v certificateView) coverage(t ast.Tactic) bool {
	match, ok := t.(*ast.TMatch)
	if !ok || match.Var == nil || !proofLocal(match.Var, v.event) || len(match.Arms) != len(v.m.Events) {
		return false
	}
	original := v.m.Program.DataTypes["Event"].Ctors
	events := v.p.DataTypes["Event"].Ctors
	if len(events) != len(original) || len(events) != len(match.Arms) {
		return false
	}
	for i, arm := range match.Arms {
		pat, ok := arm.Pat.(*ast.PCtor)
		if !ok || len(pat.Args) != 0 || pat.Name != events[i].Name || pat.Name != original[i].Name || v.p.ModuleNames[pat.Name] != v.m.Events[i] {
			return false
		}
	}
	return true
}

// Count the emitted branches so independent replay needs no search history.
func proofTactic(t ast.Tactic) (branches int, valid bool) {
	valid = true
	ast.Walk(t, func(node ast.Node) {
		switch n := node.(type) {
		case *ast.TRefl, *ast.TAbsurd:
		case *ast.TMatch:
			valid = valid && !n.Bare && !n.Induction
			branches += len(n.Arms)
		case *ast.TIf:
			branches += 2
		case ast.Tactic, ast.Decl, *ast.LetStmt, *ast.DoLet, *ast.DoBind:
			valid = false
		}
	})
	return branches, valid
}
