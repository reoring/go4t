package induction

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// Bind the checked declarations to the frozen plan, not to the builder's list
// of obligations. A proof of a different theorem can pass both law checks.
func validateComposition(sys *System, plan compositionPlan, selected []compositionHelper, checked *types.Program) error {
	if len(checked.Modules) != len(sys.Modules) {
		return fmt.Errorf("composition changed the module closure")
	}
	original := sys.Modules[len(sys.Modules)-1]
	entry := checked.Modules[len(checked.Modules)-1]
	if entry.Path != original.Path || len(entry.Files) != len(original.Files)+1 {
		return fmt.Errorf("expected one appended composition proof file")
	}
	file := entry.Files[len(entry.Files)-1]
	if file.Name != sys.ProofFile || file.Package != sys.Package || len(file.Imports) != 0 {
		return fmt.Errorf("unexpected composition proof file")
	}
	prefix := compositionPrefix(sys)
	v := compositionValidator{certificateView: certificateView{
		certificate: certificate{sys: sys, state: prefix + "State", event: prefix + "Event", field: prefix + "Field"},
		p:           checked, owner: entry.Path,
	}}
	if !v.modelTypes() {
		return fmt.Errorf("composition changed the state fields or event alphabet")
	}
	for _, h := range selected {
		if h.Owner < -1 || h.Owner >= len(plan.Components) {
			return fmt.Errorf("invalid composition helper owner %d", h.Owner)
		}
	}
	count := 0
	for _, c := range plan.Components {
		count += len(c.Guarantees)
	}
	if count == 0 || len(file.Decls) < count {
		return fmt.Errorf("missing composition regions")
	}
	regions := file.Decls[:count]
	v.decls = file.Decls[count:]
	i := 0
	for owner, c := range plan.Components {
		for _, guarantee := range c.Guarantees {
			suffix := strconv.Itoa(i)
			v.region = prefix + "Region" + suffix
			if !v.regionDecl(regions[i], guarantee, owner, selected) {
				return fmt.Errorf("unexpected region %s for %s", v.region, guarantee)
			}
			base := v.law(prefix+"Base"+suffix, 0, true)
			if base == nil || !v.statement(0, base) {
				return fmt.Errorf("invalid composition base for %s", guarantee)
			}
			step := v.law(prefix+"Step"+suffix, 2, true)
			if step == nil || !v.preserves(step, c.Assumes) {
				return fmt.Errorf("invalid composition preservation for %s", guarantee)
			}
			i++
		}
	}
	for i, event := range sys.Events {
		writer := slices.IndexFunc(plan.Components, func(c component) bool { return slices.Contains(c.Events, event) })
		if writer < 0 {
			return fmt.Errorf("missing writer for %s", event)
		}
		owned := plan.Components[writer].Owns
		foreign := len(sys.Fields) - len(owned)
		if foreign == 0 {
			continue
		}
		// A top-level == is parsed as a law equation, even in parentheses.
		frame := v.law(prefix+"Frame"+strconv.Itoa(i), 1, foreign > 1)
		if frame == nil || frame.Requires != nil || !v.frame(frame, i, owned) {
			return fmt.Errorf("invalid composition frame for %s", event)
		}
	}
	goal := v.law(prefix+"Goal", 1, true)
	if goal == nil || !v.allRegions(goal.Requires, regions) || !v.predicate(goal.LHS, sys.Target) {
		return fmt.Errorf("invalid composition consequence for %s", sys.Target)
	}
	if plan.Effect != "" {
		effect := v.law(prefix+"Effect", 2, true)
		if effect == nil || !v.allRegions(effect.Requires, regions) || !v.transition(effect.LHS, plan.Effect) {
			return fmt.Errorf("invalid composition effect for %s", plan.Effect)
		}
	}
	if len(v.decls) != 0 {
		return fmt.Errorf("unexpected declarations after composition proofs")
	}
	return nil
}

type compositionValidator struct {
	certificateView
	decls []ast.Decl // remaining law/proof pairs, in ABI order
}

func (v *compositionValidator) modelTypes() bool {
	state, events := v.p.DataTypes["State"], v.p.DataTypes["Event"]
	if state == nil || events == nil || v.p.Owners[state.Name] != v.owner || v.p.Owners[events.Name] != v.owner ||
		len(state.TParams) != 0 || len(events.TParams) != 0 || len(state.Ctors) != 1 || len(events.Ctors) != len(v.sys.Events) {
		return false
	}
	ctor := state.Ctors[0]
	if ctor.Name != v.sys.Program.DataTypes["State"].Ctors[0].Name || v.p.ModuleNames[ctor.Name] != v.sys.Constructor ||
		v.p.Owners[ctor.Name] != v.owner || !slices.Equal(ctor.FieldNames, v.sys.Fields) {
		return false
	}
	for _, field := range ctor.Fields {
		if types.Unalias(field) != types.Bool {
			return false
		}
	}
	for i, event := range events.Ctors {
		if len(event.Fields) != 0 || event.Name != v.sys.Program.DataTypes["Event"].Ctors[i].Name ||
			v.p.ModuleNames[event.Name] != v.sys.Events[i] || v.p.Owners[event.Name] != v.owner {
			return false
		}
	}
	return true
}

func (v *compositionValidator) regionDecl(decl ast.Decl, guarantee string, owner int, selected []compositionHelper) bool {
	d, ok := decl.(*ast.FuncDecl)
	info := v.p.Funcs[v.region]
	if !ok || d.Name != v.region || v.p.Owners[d.Name] != v.owner || v.p.ModuleNames[d.Name] != d.Name || info == nil || info.Decl != d ||
		len(d.TParams) != 0 || len(d.Params) != 1 || d.Params[0].Name != v.state || d.Body == nil || len(d.Body.Stmts) != 0 {
		return false
	}
	sig := info.Scheme.Type
	if len(sig.Params) != 1 || !dataType(sig.Params[0], v.p.DataTypes["State"]) || types.Unalias(sig.Ret) != types.Bool {
		return false
	}
	e := d.Body.Result
	for i := len(selected) - 1; i >= 0; i-- {
		h := selected[i]
		if h.Owner != -1 && h.Owner != owner {
			continue
		}
		and, ok := e.(*ast.Binary)
		if !ok || and.Op != "&&" || !v.candidate(and.R, h.Candidate) {
			return false
		}
		e = and.L
	}
	return v.predicate(e, guarantee)
}

// Consume exactly one explicit proof. Only preservation and effect quantify
// over an event, and both must split on that event before any other tactic.
func (v *compositionValidator) law(name string, arity int, predicate bool) *ast.LawDecl {
	if len(v.decls) < 2 {
		return nil
	}
	law, ok := v.decls[0].(*ast.LawDecl)
	proof, explicit := v.decls[1].(*ast.ProofDecl)
	info := v.p.Laws[name]
	if !ok || !explicit || law.Name != name || proof.Name != name || !proof.Inline || proof.Implicit ||
		v.p.Owners[name] != v.owner || v.p.ModuleNames[name] != name || info == nil || info.Decl != law ||
		info.Proof != v.p.Proofs[name] || info.Proof.Decl != proof || law.Predicate != predicate || len(law.TParams) != 0 ||
		len(law.Params) != arity || len(info.ParamTypes) != arity || len(proof.Params) != arity {
		return nil
	}
	if predicate {
		if truth, ok := law.RHS.(*ast.BoolLit); !ok || !truth.Value {
			return nil
		}
	}
	if arity > 0 && (law.Params[0].Name != v.state || proof.Params[0].Name != v.state || !dataType(info.ParamTypes[0], v.p.DataTypes["State"])) {
		return nil
	}
	if arity == 2 {
		if law.Params[1].Name != v.event || proof.Params[1].Name != v.event || !dataType(info.ParamTypes[1], v.p.DataTypes["Event"]) || !v.coverage(proof.Body) {
			return nil
		}
	} else if !v.tactic(proof.Body) {
		return nil
	}
	for binder := range info.Proof.PatVars {
		if !strings.HasPrefix(binder.Name, v.field) {
			return nil
		}
	}
	v.decls = v.decls[2:]
	return law
}

func (v *compositionValidator) preserves(law *ast.LawDecl, assumes []string) bool {
	pre := law.Requires
	for i := len(assumes) - 1; i >= 0; i-- {
		and, ok := pre.(*ast.Binary)
		if !ok || and.Op != "&&" || !v.predicate(and.R, assumes[i]) {
			return false
		}
		pre = and.L
	}
	args, ok := v.call(law.LHS, v.region, 1)
	return ok && v.predicate(pre, v.region) && v.transition(args[0], "step")
}

func (v *compositionValidator) transition(e ast.Expr, name string) bool {
	args, ok := v.call(e, name, 2)
	return ok && proofLocal(args[0], v.state) && proofLocal(args[1], v.event)
}

func (v *compositionValidator) allRegions(e ast.Expr, regions []ast.Decl) bool {
	for i := len(regions) - 1; i >= 0; i-- {
		v.region = regions[i].(*ast.FuncDecl).Name // validated by regionDecl
		var term ast.Expr
		e, term = compositionTerm(e, i == 0)
		if !v.predicate(term, v.region) {
			return false
		}
	}
	return true
}

// Peel a left-associated conjunction from the right. Its first term has no &&.
func compositionTerm(e ast.Expr, first bool) (rest, term ast.Expr) {
	if first {
		return nil, e
	}
	if and, ok := e.(*ast.Binary); ok && and.Op == "&&" {
		return and.L, and.R
	}
	return nil, nil
}

func (v *compositionValidator) frame(law *ast.LawDecl, event int, owned []string) bool {
	e := law.LHS
	remaining := len(v.sys.Fields) - len(owned)
	for i := len(v.sys.Fields) - 1; i >= 0; i-- {
		field := v.sys.Fields[i]
		if slices.Contains(owned, field) {
			continue
		}
		remaining--
		left, right := law.LHS, law.RHS
		if law.Predicate {
			var term ast.Expr
			e, term = compositionTerm(e, remaining == 0)
			eq, ok := term.(*ast.Binary)
			if !ok || eq.Op != "==" {
				return false
			}
			left, right = eq.L, eq.R
		}
		post, ok := left.(*ast.Field)
		if !ok || post.Name != field || !v.projection(right, field) {
			return false
		}
		a := types.AnnOf(post)
		if a.Ctor != v.p.DataTypes["State"].Ctors[0] || a.FieldIndex != i || types.Unalias(a.Type) != types.Bool {
			return false
		}
		args, ok := v.call(post.X, "step", 2)
		if !ok || !proofLocal(args[0], v.state) {
			return false
		}
		id, ok := args[1].(*ast.Ident)
		ctor := v.p.DataTypes["Event"].Ctors[event]
		if !ok || id.Placeholder || id.Name != ctor.Name || types.AnnOf(id).Ref != types.RefCtor || types.AnnOf(id).Ctor != ctor {
			return false
		}
	}
	return remaining == 0
}
