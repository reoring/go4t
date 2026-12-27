package laws

import (
	"fmt"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// An instance uses a consecutive group of the current law's parameters. Never
// infer a substitution from untyped normal forms, or from binder spellings.
type autoLemma struct {
	law   lawGoal
	first int
}

// Only completed proofs enter checked. In particular neither a sample, a
// pending forward reference nor the current theorem can supply an equation.
func (e *evaluator) autoDependencies(law *lawGoal, proof *types.ProofInfo, checked []string) (*types.ProofInfo, error) {
	decl := *proof.Decl
	for _, name := range checked {
		if e.p.Owners[name] != e.p.Owners[law.Name] {
			continue
		}
		info := e.p.Laws[name]
		var lemma lawGoal
		for first := 0; first+len(info.ParamTypes) <= len(law.Params); first++ {
			if err := e.step(); err != nil {
				return nil, err
			}
			sub := make(map[*types.TVar]types.Type)
			matches := true
			for i, typ := range info.ParamTypes {
				if !autoTypeMatches(typ, law.Params[first+i].Type, sub) {
					matches = false
					break
				}
			}
			if !matches || len(sub) != len(info.TParams) {
				continue
			}
			if lemma.LHS == nil {
				var err error
				lemma, err = e.extractLaw(name)
				if err != nil {
					return nil, err
				}
				// The dependency pass follows rewrite references to certify the
				// recursive functions on both sides and in requires. This private
				// view is only for that pass, not a tactic or a source edit.
				decl.Body = &ast.TRewrite{Law: &ast.Ident{Name: name}, Body: decl.Body}
			}
			law.lemmas = append(law.lemmas, autoLemma{law: lemma, first: first})
			if len(info.ParamTypes) == 0 {
				break
			}
		}
	}
	if len(law.lemmas) == 0 {
		return proof, nil
	}
	dependencies := *proof
	dependencies.Decl = &decl
	return &dependencies, nil
}

// Law arguments are first-order. Match declared constructor identity, including
// all type arguments. A repeated rigid parameter must get the same type.
func autoTypeMatches(pattern, actual types.Type, sub map[*types.TVar]types.Type) bool {
	pattern, actual = types.Unalias(pattern), types.Unalias(actual)
	switch p := pattern.(type) {
	case *types.TCon:
		a, ok := actual.(*types.TCon)
		return ok && p.Name == a.Name
	case *types.TVar:
		if sub == nil {
			return p == actual
		}
		if previous := sub[p]; previous != nil {
			return autoTypeMatches(previous, actual, nil)
		}
		sub[p] = actual
		return true
	case *types.TApp:
		a, ok := actual.(*types.TApp)
		if !ok || len(p.Args) != len(a.Args) || !autoTypeMatches(p.Fun, a.Fun, sub) {
			return false
		}
		for i, arg := range p.Args {
			if !autoTypeMatches(arg, a.Args[i], sub) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

type autoSearch struct {
	*evaluator
	law  lawGoal
	env  *environment
	vars map[int]proofVar
}

func (e *evaluator) auto(law lawGoal, tactic *ast.TAuto, env *environment, vars map[string]proofVar) error {
	if condition, _, err := e.contradiction(); err != nil || condition != nil {
		return err
	}
	left, right, err := e.goal(law, env)
	if err != nil {
		return err
	}
	s := autoSearch{evaluator: e, law: law, env: env, vars: make(map[int]proofVar, len(vars))}
	for _, v := range vars {
		s.vars[v.value.id] = v
	}
	proved, err := s.search(left, right, 0)
	if err != nil || proved {
		return err
	}
	// Only the original whole equation is translated. Its requires belongs to
	// the law; branch facts, solutions and rewritten goals do not.
	if e.p.Proofs[law.Name].Decl.Body == tactic && e.assumptions == law.proofBase && e.currentGoal == nil && len(e.solutions) == 0 {
		if err := e.step(); err != nil {
			return err
		}
		if proveScalarSMT(e.p, law) {
			return nil
		}
	}
	return fmt.Errorf("auto: could not prove the goal\n%s", e.counterexample(law))
}

// A false result only means stuck. Exhaustion and evaluation errors propagate
// separately: neither is a reason to accept or try a different proof engine.
func (s *autoSearch) search(left, right *term, next int) (bool, error) {
	if err := s.step(); err != nil {
		return false, err
	}
	if alphaEqual(left, right, nil) {
		return true, nil
	}
	// As with rewrite, a rule must establish its own precondition here and
	// cannot rewrite a lone variable. Advance past each used instance on this
	// path, so even mutually inverse equations cannot form a search loop.
	for i := next; i < len(s.law.lemmas); i++ {
		lemma := s.law.lemmas[i]
		bound := child(nil)
		for j, param := range lemma.law.Params {
			bound.values[param.Name] = s.env.lookup(s.law.Params[lemma.first+j].Name)
		}
		pre, err := s.precondition(lemma.law, bound)
		if err != nil {
			return false, err
		}
		if pre.kind != "bool" || !pre.flag {
			continue
		}
		from, to, err := s.equation(lemma.law, bound)
		if err != nil {
			return false, err
		}
		if from.kind == "var" || alphaEqual(from, to, nil) {
			continue
		}
		l, err := s.replace(left, from, to)
		if err != nil {
			return false, err
		}
		r, err := s.replace(right, from, to)
		if err != nil {
			return false, err
		}
		if l != left || r != right {
			return s.resumeGoal(l, r, i+1)
		}
	}
	guard, err := s.guard(left, false)
	if err == nil && guard == nil {
		guard, err = s.guard(right, false)
	}
	if err != nil {
		return false, err
	}
	atSplit := s.fuel
	if guard != nil {
		for _, truth := range []bool{true, false} {
			s.nextBranch(atSplit)
			parent := s.assumptions
			s.addAssumption(guard, truth)
			ok, err := s.resumeGoal(left, right, next)
			s.assumptions = parent
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	}
	v := s.splitVariable(left, proofVar{})
	v = s.splitVariable(right, v)
	if v.value == nil {
		return false, nil
	}
	arms := s.inductionArms(&ast.TMatch{}, v.typ)
	for _, arm := range arms {
		s.nextBranch(atSplit)
		fields := make(map[string]proofVar)
		s.solutions[v.value.id] = s.splitPattern(arm.Pat, v, fields)
		for _, field := range fields {
			s.vars[field.value.id] = field
		}
		ok, err := s.resumeGoal(left, right, next)
		delete(s.solutions, v.value.id)
		for _, field := range fields {
			delete(s.vars, field.value.id)
		}
		if err != nil || !ok {
			return false, err
		}
	}
	return len(arms) != 0, nil
}

func (s *autoSearch) resumeGoal(left, right *term, next int) (bool, error) {
	// A constructor split can contradict an enclosing guard. Discharge that
	// branch before resuming a match pruned under the original assumptions.
	condition, _, err := s.contradiction()
	if err != nil || condition != nil {
		return condition != nil, err
	}
	left, err = s.normal(left)
	if err != nil {
		return false, err
	}
	right, err = s.normal(right)
	if err != nil {
		return false, err
	}
	return s.search(left, right, next)
}

// Only positions known to be Boolean supply guards. Split compound tests at
// their operands so differently grouped decisions can share a branch fact.
// Never lift a lambda or match-arm binder out of its scope.
func (s *autoSearch) guard(t *term, isBool bool) (*term, error) {
	switch t.kind {
	case "bool", "lambda":
		return nil, nil
	case "if":
		return s.guard(t.args[0], true)
	case "unary":
		if t.name == "!" {
			return s.guard(t.args[0], true)
		}
	case "binary":
		if t.name == "&&" || t.name == "||" {
			return s.guard(t.args[0], true)
		}
	case "primitive":
		if t.name == "rt.EqBool" {
			if t.args[0].kind != "bool" {
				return s.guard(t.args[0], true)
			}
			return s.guard(t.args[1], true)
		}
	case "match":
		// Only the first possible arm can block a match. Instantiate its
		// guard at a known scrutinee, just as resume does for selection.
		for _, arm := range t.arms {
			bindings := make(map[int]*term)
			status := matchNormal(arm.pattern, t.args[0], bindings)
			if status == mismatch {
				continue
			}
			if status == unknown {
				if arm.pattern.kind == "bool" {
					return s.guard(t.args[0], true)
				}
				break
			}
			for id, value := range bindings {
				s.solutions[id] = value
			}
			guard, err := s.normal(arm.guard)
			for id := range bindings {
				delete(s.solutions, id)
			}
			if err != nil {
				return nil, err
			}
			if guard.kind != "bool" {
				return s.guard(guard, true)
			}
			if guard.flag {
				break
			}
		}
	}
	if isBool {
		return t, nil
	}
	for _, arg := range t.args {
		if guard, err := s.guard(arg, false); err != nil || guard != nil {
			return guard, err
		}
	}
	return nil, nil
}

// Split only free variables present in the residual equation. Use the ordinary
// bare match elaborator, including every constructor and fresh field binder,
// but never refine opaque Go identities to their binding constructors.
// Prefer shallower variables so a recursive tail cannot starve other cases.
func (s *autoSearch) splitVariable(t *term, best proofVar) proofVar {
	if best.value != nil && len(best.ancestors) == 0 {
		return best
	}
	if t.kind == "var" {
		v, ok := s.vars[t.id]
		if !ok || s.solutions[t.id] != nil || best.value != nil && len(v.ancestors) >= len(best.ancestors) {
			return best
		}
		con, _ := typeHead(v.typ)
		if con == nil {
			return best
		}
		if _, handle := s.p.ForeignHandleKeys[con.Name]; handle {
			return best
		}
		if _, tuple := types.IsTuple(con); tuple || con == types.Bool || s.p.DataTypes[con.Name] != nil {
			return v
		}
	}
	for _, arg := range t.args {
		best = s.splitVariable(arg, best)
	}
	return best
}
