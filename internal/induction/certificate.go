package induction

import (
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/induction"
)

// Validate the resolved theorem, independently of the source renderer. The
// checker proves whatever it is given; it cannot detect a different target,
// extra premise, omitted conjunct or a proof by sampling on our behalf.
func (c certificate) validate(p *types.Program) error {
	entry := p.Modules[len(p.Modules)-1]
	file := entry.Files[len(entry.Files)-1]
	if file.Name != c.sys.ProofFile || file.Package != c.sys.Package || len(file.Imports) != 0 || len(file.Decls) != 7 {
		return fmt.Errorf("expected one region and three explicit proofs")
	}
	ctor := p.DataTypes["State"].Ctors[0]
	if ctor.Name != c.sys.Program.DataTypes["State"].Ctors[0].Name || p.ModuleNames[ctor.Name] != c.sys.Constructor || !slices.Equal(ctor.FieldNames, c.sys.Fields) {
		return fmt.Errorf("state constructor or field order changed")
	}
	v := certificateView{certificate: c, p: p, owner: entry.Path}
	region, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || region.Name != c.region || p.Owners[region.Name] != entry.Path || region.Body == nil || len(region.Body.Stmts) != 0 ||
		len(region.TParams) != 0 || len(region.Params) != 1 || region.Params[0].Name != c.state {
		return fmt.Errorf("unexpected region declaration")
	}
	sig := p.Funcs[region.Name].Scheme.Type
	if !dataType(sig.Params[0], p.DataTypes["State"]) || types.Unalias(sig.Ret) != types.Bool || !v.conjunction(region.Body.Result) {
		return fmt.Errorf("region differs from the selected conjunction")
	}
	for i, name := range c.names {
		law, ok := file.Decls[1+2*i].(*ast.LawDecl)
		proof, explicit := file.Decls[2+2*i].(*ast.ProofDecl)
		if !ok || !explicit || law.Name != name || proof.Name != name || !proof.Inline || proof.Implicit || p.Owners[name] != entry.Path ||
			p.Laws[name].Decl != law || p.Laws[name].Proof.Decl != proof || !v.statement(i, law) {
			return fmt.Errorf("unexpected statement or missing proof of %s", name)
		}
		if i == 1 {
			if !v.coverage(proof.Body) {
				return fmt.Errorf("preservation must match every event in declaration order")
			}
		} else if !v.tactic(proof.Body) {
			return fmt.Errorf("unexpected proof tactic in %s", name)
		}
	}
	return nil
}

type certificateView struct {
	certificate
	p     *types.Program
	owner string
}

func (v certificateView) statement(i int, law *ast.LawDecl) bool {
	truth, ok := law.RHS.(*ast.BoolLit)
	arity := [...]int{0, 2, 1}[i]
	if !law.Predicate || !ok || !truth.Value || len(law.TParams) != 0 || len(law.Params) != arity {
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
	if law.Params[0].Name != v.state || !dataType(params[0], v.p.DataTypes["State"]) || !v.predicate(law.Requires, v.region) {
		return false
	}
	if i == 2 {
		return v.predicate(law.LHS, v.sys.Target)
	}
	args, ok := v.call(law.LHS, v.region, 1)
	if !ok || law.Params[1].Name != v.event || !dataType(params[1], v.p.DataTypes["Event"]) {
		return false
	}
	step, ok := v.call(args[0], "step", 2)
	return ok && proofLocal(step[0], v.state) && proofLocal(step[1], v.event)
}

func proofLocal(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && !id.Placeholder && id.Name == name && types.AnnOf(id).Ref == types.RefLocal
}

// Match calls by resolved owner and canonical identity in both compilations.
// An entry declaration may shadow a prelude spelling and be qualified.
func (v certificateView) call(e ast.Expr, name string, arity int) ([]ast.Expr, bool) {
	call, ok := e.(*ast.Call)
	if !ok || call.Pipe != nil || len(call.Args) != arity {
		return nil, false
	}
	fn, ok := call.Fn.(*ast.Ident)
	if !ok || fn.Placeholder || types.AnnOf(fn).Ref != types.RefFunc || v.p.Owners[fn.Name] != v.owner || v.p.ModuleNames[fn.Name] != name {
		return nil, false
	}
	if name == v.region {
		return call.Args, fn.Name == v.region
	}
	original := v.sys.Program
	return call.Args, original.Funcs[fn.Name] != nil && original.Owners[fn.Name] == v.owner && original.ModuleNames[fn.Name] == name
}

func (v certificateView) predicate(e ast.Expr, name string) bool {
	args, ok := v.call(e, name, 1)
	return ok && proofLocal(args[0], v.state)
}

func (v certificateView) conjunction(e ast.Expr) bool {
	for i := len(v.selected) - 1; i >= 0; i-- {
		and, ok := e.(*ast.Binary)
		if !ok || and.Op != "&&" || !v.candidate(and.R, v.selected[i]) {
			return false
		}
		e = and.L
	}
	return v.predicate(e, v.sys.Target)
}

func (v certificateView) candidate(e ast.Expr, c engine.Candidate) bool {
	if c.Function != "" {
		return len(c.If) == 0 && c.Then == "" && v.predicate(e, c.Function)
	}
	or, ok := e.(*ast.Binary)
	if !ok || or.Op != "||" || !v.projection(or.R, c.Then) || len(c.If) < 1 || len(c.If) > 2 {
		return false
	}
	left := or.L
	if len(c.If) == 2 {
		pair, ok := left.(*ast.Binary)
		if !ok || pair.Op != "||" || !v.negated(pair.R, c.If[1]) {
			return false
		}
		left = pair.L
	}
	return v.negated(left, c.If[0])
}

func (v certificateView) negated(e ast.Expr, name string) bool {
	not, ok := e.(*ast.Unary)
	return ok && not.Op == "!" && v.projection(not.X, name)
}

func (v certificateView) projection(e ast.Expr, name string) bool {
	field, ok := e.(*ast.Field)
	if !ok || field.Name != name || !proofLocal(field.X, v.state) {
		return false
	}
	a := types.AnnOf(field)
	return a.Ctor == v.p.DataTypes["State"].Ctors[0] && v.sys.Fields[a.FieldIndex] == name && types.Unalias(a.Type) == types.Bool
}

func (v certificateView) coverage(body ast.Tactic) bool {
	m, ok := body.(*ast.TMatch)
	if !ok || m.Bare || m.Induction || m.Var == nil || !proofLocal(m.Var, v.event) || len(m.Arms) != len(v.sys.Events) {
		return false
	}
	original := v.sys.Program.DataTypes["Event"].Ctors
	events := v.p.DataTypes["Event"].Ctors
	if len(events) != len(original) || len(m.Arms) != len(events) {
		return false
	}
	for i, arm := range m.Arms {
		pat, ok := arm.Pat.(*ast.PCtor)
		if !ok || len(pat.Args) != 0 || pat.Name != events[i].Name || pat.Name != original[i].Name ||
			v.p.ModuleNames[pat.Name] != v.sys.Events[i] || !v.tactic(arm.Body) {
			return false
		}
	}
	return true
}

// A closed tactic vocabulary excludes samples, explicit rewrites and implicit
// lemma searches, even deep inside a case. Only the outer split handles events.
func (v certificateView) tactic(t ast.Tactic) bool {
	switch t := t.(type) {
	case *ast.TRefl, *ast.TAbsurd:
		return true
	case *ast.TMatch:
		if t.Bare || t.Induction {
			return false
		}
		if t.Var != nil {
			if !proofLocal(t.Var, v.state) && types.Unalias(types.AnnOf(t.Var).Type) != types.Bool {
				return false
			}
		} else if f, ok := t.Scrut.(*ast.Field); !ok || !v.projection(f, f.Name) {
			return false
		}
		for _, arm := range t.Arms {
			if !v.tactic(arm.Body) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
