// Package laws checks source-level equational proofs after type checking and
// generates explicit sampled-law tests. Normalization uses Int ring laws,
// constructor induction, rewriting, and branch-local Boolean assumptions.
package laws

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

type parameter struct {
	Name string
	Type types.Type
}

type lawGoal struct {
	Name     string
	Params   []parameter
	LHS, RHS ast.Expr
	Requires ast.Expr

	lemmas    []autoLemma
	proofBase *assumption // requires only, before entering any proof branch
}

// StepLimit bounds each proof path, including all its ancestors. Exhaustion
// is an error, never evidence of equality. Sibling cases may reuse the fuel
// available at a split, up to a total of ten paths' worth per law.
const StepLimit = 10000

const proofLimit = 10 * StepLimit

// IsFuelFailure distinguishes an exhausted proof from a refutation. Readback
// and diagnostic search can also exhaust fuel, but never change this cause.
func IsFuelFailure(err *types.Error) bool {
	return err != nil && err.Cause == errStepLimit
}

// Checking one constructor should not consume another constructor's path
// budget. Charge the reserve only for actual work, including nested splits.
func (e *evaluator) nextBranch(atSplit int) {
	refill := min(atSplit-e.fuel, e.branchFuel)
	e.fuel += refill
	e.branchFuel -= refill
}

// CheckProgram verifies proofs and validates sampled laws, including imports.
// It returns positioned failures; accepted samples are never proof evidence.
// Non-fatal law diagnostics are added to p.Warnings, the compiler's warning
// channel. Source nodes and annotations are never modified. Callers must finish
// law checking before publishing warnings and must not share p concurrently.
func CheckProgram(p *types.Program) []*types.Error {
	return CheckIndependent(p, nil)
}

// CheckIndependent performs the same checks as CheckProgram, but omits the
// named laws from auto's implicit lemmas. This lets independently generated
// goals share a compilation without changing one another's search or fuel.
// Explicit rewrite dependencies are still checked normally.
func CheckIndependent(p *types.Program, independent map[string]bool) []*types.Error {
	return checkProgram(p, independent, "", nil)
}

// RewriteStep shows the goal passed to the next tactic, not a proof verdict.
type RewriteStep struct {
	File, Law, Lemma          string
	Pos                       ast.Pos
	LHS, RHS                  string
	LeftChanged, RightChanged bool
	// Pattern is the instantiated left side sought by an unchanged rewrite.
	Pattern string
}

// CheckWithRewriteTrace checks the entire program and reports explicit
// rewrites in execution order, even if the next tactic fails. A nonempty
// law restricts output by source name, not which proofs are checked.
func CheckWithRewriteTrace(p *types.Program, law string, emit func(RewriteStep)) []*types.Error {
	return checkProgram(p, nil, law, emit)
}

func checkProgram(p *types.Program, independent map[string]bool, filter string, emit func(RewriteStep)) []*types.Error {
	if p == nil {
		return []*types.Error{{Msg: "nil checked program"}}
	}
	files := make(map[ast.Node]string)
	for _, file := range p.Files {
		for _, decl := range file.Decls {
			files[decl] = file.Name
		}
	}
	diagnostic := func(node ast.Node, name, message string) *types.Error {
		separator := ": "
		if strings.HasPrefix(message, "depends on ") {
			separator = " "
		}
		return &types.Error{Pos: node.GetPos(), End: node.GetEnd(), File: files[node], Msg: "law " + sourceName(p, name) + separator + message}
	}
	var names []string
	for name := range p.Laws {
		names = append(names, name)
	}
	edges := make(map[string][]string)
	automatic := make(map[string]bool)
	for _, name := range names {
		if proof := p.Proofs[name]; proof != nil {
			set := make(map[string]bool)
			ast.Walk(proof.Decl, func(node ast.Node) {
				switch tactic := node.(type) {
				case *ast.TAuto:
					automatic[name] = true
				case *ast.TRewrite:
					if tactic.Law.Name != name {
						set[tactic.Law.Name] = true
					}
				}
			})
			for to := range set {
				edges[name] = append(edges[name], to)
			}
			sort.Strings(edges[name])
		}
	}
	sort.Strings(names)
	if len(automatic) != 0 {
		// Visit independent laws in declaration order, not spelling order.
		// Explicit dependencies still come first, even for forward rewrites.
		order := make(map[string]int)
		for _, file := range p.Files {
			for _, decl := range file.Decls {
				if law, ok := decl.(*ast.LawDecl); ok {
					order[law.Name] = len(order) + 1
				}
			}
		}
		sort.SliceStable(names, func(i, j int) bool { return order[names[i]] < order[names[j]] })
	}
	var checked []string
	var errors []*types.Error
	valid := make(map[string]bool)
	for _, component := range lawComponents(names, edges) {
		if len(component) > 1 {
			members := make([]string, len(component))
			for i, name := range component {
				members[i] = sourceName(p, name)
			}
			name := component[0]
			errors = append(errors, diagnostic(p.Laws[name].Decl, name, "law dependency cycle: "+strings.Join(members, ", ")))
			continue
		}
		name := component[0]
		info := p.Laws[name]
		ok := true
		for _, dep := range edges[name] {
			if !valid[dep] {
				ok = false
			}
		}
		if !ok {
			continue
		}
		proof := p.Proofs[name]
		if _, sampled := proof.Decl.Body.(*ast.TSample); sampled {
			if err := checkSample(p, info); err != nil {
				errors = append(errors, diagnostic(info.Decl, name, err.Error()))
			}
			// A sample never becomes a proved rewrite dependency.
			continue
		}
		e := newEvaluator(p)
		if emit != nil && (filter == "" || filter == sourceName(p, name)) {
			e.trace = emit
			e.proofFile = files[proof.Decl]
		}
		law, err := e.extractLaw(name)
		dependencies := proof
		if err == nil && automatic[name] {
			dependencies, err = e.autoDependencies(&law, proof, checked)
		}
		if err == nil {
			err = e.checkDependencies(info, dependencies)
		}
		if err != nil {
			d := diagnostic(info.Decl, name, err.Error())
			if err == errStepLimit {
				d.Cause = errStepLimit
			}
			errors = append(errors, d)
			continue
		}
		env, vars := e.proofEnvironment(law, proof)
		err = e.assumePrecondition(law, env)
		if err == nil {
			law.proofBase = e.assumptions
			e.branchFuel = proofLimit - StepLimit
			err = e.prove(law, proof.Decl.Body, env, vars)
		}
		if err != nil {
			node := ast.Node(proof.Decl)
			message := err.Error()
			if failure, yes := err.(*proofFailure); yes {
				node, message = failure.node, failure.message
			}
			if proof.Decl.Implicit && node != law.Requires {
				node = proof.Decl.Body
				message += "\nno proof was written for this law; it was checked by refl"
			}
			d := diagnostic(node, name, message)
			if failure, ok := err.(*proofFailure); err == errStepLimit || ok && failure.exhausted {
				d.Cause = errStepLimit
			}
			d.File = files[proof.Decl]
			if node == law.Requires || proof.Decl.Implicit {
				d.File = files[info.Decl]
			}
			errors = append(errors, d)
			continue
		}
		valid[name] = true
		if len(automatic) != 0 && !independent[name] {
			checked = append(checked, name)
		}
		if law.Requires != nil {
			result := e.searchCandidates(law, true)
			if !result.witness {
				d := diagnostic(law.Requires, name, fmt.Sprintf("no arguments satisfying requires were found in %d candidates; the law may say nothing", result.attempts))
				d.File = files[info.Decl]
				duplicate := false
				for _, warning := range p.Warnings {
					if warning.File == d.File && warning.Pos == d.Pos && warning.End == d.End && warning.Msg == d.Msg {
						duplicate = true
						break
					}
				}
				if !duplicate {
					p.Warnings = append(p.Warnings, d)
				}
			}
		}
	}
	return errors
}

// Components are emitted dependency-first. A recursive component is diagnosed
// once, even when it contains several overlapping cycles. Self edges are
// excluded by the caller: they are checked as structural induction hypotheses.
func lawComponents(names []string, edges map[string][]string) [][]string {
	index, low := make(map[string]int), make(map[string]int)
	active := make(map[string]bool)
	next := 0
	var stack []string
	var components [][]string
	var visit func(string)
	visit = func(name string) {
		next++
		index[name], low[name], active[name] = next, next, true
		stack = append(stack, name)
		for _, to := range edges[name] {
			if index[to] == 0 {
				visit(to)
				if low[to] < low[name] {
					low[name] = low[to]
				}
			} else if active[to] && index[to] < low[name] {
				low[name] = index[to]
			}
		}
		if low[name] != index[name] {
			return
		}
		var component []string
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			active[last] = false
			component = append(component, last)
			if last == name {
				break
			}
		}
		sort.Strings(component)
		components = append(components, component)
	}
	for _, name := range names {
		if index[name] == 0 {
			visit(name)
		}
	}
	return components
}

func sourceName(p *types.Program, name string) string {
	if original := p.ModuleNames[name]; original != "" {
		return original
	}
	return name
}

type proofVar struct {
	value     *term
	typ       types.Type
	ancestors []int
}

type proofFailure struct {
	node      ast.Node
	message   string
	exhausted bool
}

func (f *proofFailure) Error() string { return f.message }

func (e *evaluator) proofEnvironment(law lawGoal, proof *types.ProofInfo) (*environment, map[string]proofVar) {
	env := child(nil)
	vars := make(map[string]proofVar)
	for i, param := range law.Params {
		name := proof.Decl.Params[i].Name
		v := e.fresh(name)
		env.values[param.Name] = v
		vars[name] = proofVar{value: v, typ: param.Type}
	}
	return env, vars
}

func proofScope(vars map[string]proofVar) *environment {
	env := child(nil)
	for name, v := range vars {
		env.values[name] = v.value
	}
	return env
}

func (e *evaluator) condition(expr ast.Expr, vars map[string]proofVar) (*term, error) {
	value, err := e.eval(expr, proofScope(vars), nil)
	if err != nil {
		return nil, err
	}
	return e.normal(value)
}

func (e *evaluator) prove(law lawGoal, proof ast.Tactic, env *environment, vars map[string]proofVar) (err error) {
	defer func() {
		if err == nil {
			return
		}
		if _, ok := err.(*proofFailure); ok {
			return
		}
		message := err.Error()
		// Preserve the actual failure when the diagnostic's readback also runs
		// out of fuel or encounters a forbidden dependency.
		if left, right, readErr := e.goal(law, env); readErr == nil && !strings.Contains(message, "\nLHS: ") {
			d := e.displayTerms(left, right)
			message += fmt.Sprintf("\nLHS: %s\nRHS: %s", d.display(left), d.display(right))
		}
		err = &proofFailure{node: proof, message: message, exhausted: errors.Is(err, errStepLimit)}
	}()
	if err = e.step(); err != nil {
		return err
	}
	switch tactic := proof.(type) {
	case *ast.TAbsurd:
		return e.absurd()
	case *ast.TAuto:
		return e.auto(law, tactic, env, vars)
	case *ast.TRefl:
		left, right, err := e.goal(law, env)
		if err != nil {
			return err
		}
		if !alphaEqual(left, right, nil) {
			d := e.displayTerms(left, right)
			stuck, differs := d.diagnose(left, right)
			message := "stuck normal forms differ"
			if stuck != "" {
				message += "\n" + stuck
			}
			message += "\n" + differs
			condition, value, err := e.contradiction()
			if err != nil {
				return err
			}
			var advice string
			if condition != nil {
				d := e.displayTerms(condition, value)
				advice = fmt.Sprintf("this case cannot happen: %s is %s here; close it with absurd", d.display(condition), d.display(value))
			} else {
				advice = e.counterexample(law)
			}
			return fmt.Errorf("%s\nLHS: %s\nRHS: %s\n%s", message, d.display(left), d.display(right), advice)
		}
	case *ast.TRewrite:
		rule, err := e.rewriteRule(law, tactic, env, vars)
		if err != nil {
			return err
		}
		left, right, err := e.goal(law, env)
		if err != nil {
			return err
		}
		beforeLeft, beforeRight := left, right
		left, err = e.replace(left, rule.left, rule.right)
		if err != nil {
			return err
		}
		right, err = e.replace(right, rule.left, rule.right)
		if err != nil {
			return err
		}
		parent := e.currentGoal
		e.currentGoal = &rewriteRule{left: left, right: right}
		// Induction inserts self-rewrites with no source identifier.
		// Observe the actual result here, before the nested tactic can
		// branch or fail. Never normalize again or spend proof fuel.
		if e.trace != nil && tactic.Law.GetPos().Line != 0 {
			step := RewriteStep{
				File: e.proofFile, Pos: tactic.Pos, Law: sourceName(e.p, law.Name), Lemma: tactic.Law.DisplayName(),
				LeftChanged: !alphaEqual(beforeLeft, left, nil), RightChanged: !alphaEqual(beforeRight, right, nil),
			}
			var pattern *term
			if !step.LeftChanged && !step.RightChanged {
				pattern = rule.left
			}
			d := e.displayTerms(left, right, pattern)
			step.LHS, step.RHS = d.display(left), d.display(right)
			if pattern != nil {
				step.Pattern = d.display(pattern)
			}
			e.trace(step)
		}
		err = e.prove(law, tactic.Body, env, vars)
		e.currentGoal = parent
		return err
	case *ast.TIf:
		condition, err := e.condition(tactic.Cond, vars)
		if err != nil {
			return err
		}
		if condition.kind == "bool" {
			return fmt.Errorf("condition already decided")
		}
		atSplit := e.fuel
		for i, arm := range []ast.Tactic{tactic.Then, tactic.Else} {
			e.nextBranch(atSplit)
			parent := e.assumptions
			e.addAssumption(condition, i == 0)
			err := e.prove(law, arm, env, vars)
			e.assumptions = parent
			if err != nil {
				return err
			}
		}
	case *ast.TMatch:
		scrutinee, v, variable, err := e.tacticScrutinee(tactic, vars)
		if err != nil {
			return err
		}
		arms := tactic.Arms
		if tactic.Bare {
			arms = e.inductionArms(tactic, v.typ)
		}
		atSplit := e.fuel
		for _, arm := range arms {
			patterns := arm.Alts
			if patterns == nil {
				patterns = ast.Alternatives(arm.Pat)
			}
			for _, pattern := range patterns {
				e.nextBranch(atSplit)
				if handle := e.handlePattern(pattern); handle != "" {
					return fmt.Errorf("cannot case-split opaque handle %s: a handle carries Go identity the checker cannot see", handle)
				}
				branch := copyProofVars(vars)
				if !variable {
					v.value = e.fresh("$match")
				}
				value := e.splitPattern(pattern, v, branch)
				parent := e.assumptions
				if variable {
					if value != v.value {
						e.solutions[v.value.id] = value
					}
				} else {
					e.refineMatch(scrutinee, value)
				}
				body := arm.Body
				if tactic.Bare {
					condition, _, contradictionErr := e.contradiction()
					err = contradictionErr
					if condition != nil {
						body = &ast.TAbsurd{Pos: tactic.Pos, End: tactic.End}
					}
				}
				_, closesImpossible := body.(*ast.TAbsurd)
				if err == nil && tactic.Induction && !(tactic.Bare && closesImpossible) {
					caseArm := arm
					caseArm.Pat, caseArm.Body = pattern, body
					body, err = e.induction(law, tactic, caseArm, value, v, env, branch)
				}
				if err == nil {
					err = e.prove(law, body, env, branch)
				}
				e.assumptions = parent
				if variable {
					delete(e.solutions, v.value.id)
				}
				if err != nil {
					return err
				}
			}
		}
	default:
		return fmt.Errorf("unsupported proof %T", proof)
	}
	return nil
}

// A normalized proof variable retains its structural ancestry. An arbitrary
// expression does not: matching f(xs) cannot manufacture a smaller xs.
func (e *evaluator) tacticScrutinee(tactic *ast.TMatch, vars map[string]proofVar) (*term, proofVar, bool, error) {
	var expr ast.Expr = tactic.Var
	if tactic.Scrut != nil {
		expr = tactic.Scrut
	}
	value, err := e.condition(expr, vars)
	if err != nil {
		return nil, proofVar{}, false, err
	}
	switch value.kind {
	case "ctor", "tuple", "bool":
		return nil, proofVar{}, false, fmt.Errorf("match scrutinee is already decided: %s", e.display(value))
	case "var":
		for _, v := range vars {
			if v.value.id == value.id {
				return value, v, true, nil
			}
		}
	}
	return value, proofVar{typ: types.AnnOf(expr).Type}, false, nil
}

// handlePattern names the opaque handle type a pattern would refine, if any.
// A handle's binding declaration has one nullary constructor, but its values
// are distinct Go identities: refining two handles to that constructor would
// prove them equal.
func (e *evaluator) handlePattern(pattern ast.Pattern) string {
	var name string
	var nested []ast.Pattern
	switch p := pattern.(type) {
	case *ast.PTuple:
		nested = p.Elems
	case *ast.PCtor:
		name, nested = p.Name, p.Args
	case *ast.PRecord:
		name, nested = p.Ctor, p.Pats
	}
	if ctor := e.ctors[name]; ctor != nil {
		if _, handle := e.p.ForeignHandleKeys[ctor.Data.Name]; handle {
			return ctor.Data.Name
		}
	}
	for _, sub := range nested {
		if handle := e.handlePattern(sub); handle != "" {
			return handle
		}
	}
	return ""
}

func copyProofVars(vars map[string]proofVar) map[string]proofVar {
	branch := make(map[string]proofVar, len(vars))
	for name, value := range vars {
		branch[name] = value
	}
	return branch
}

// splitPattern constructs precisely the pattern's refinement. A variable-only
// pattern aliases the scrutinee (not a strict subterm); each constructor/tuple
// descent extends ancestry, including omitted record fields and wildcards.
func (e *evaluator) splitPattern(pattern ast.Pattern, v proofVar, vars map[string]proofVar) *term {
	var ctor *types.Ctor
	var patterns []ast.Pattern
	var fields []types.Type
	switch p := pattern.(type) {
	case *ast.PWild:
		return v.value
	case *ast.PVar:
		vars[p.Name] = v
		return v.value
	case *ast.PLit:
		return literalTerm(p.X)
	case *ast.PTuple:
		_, fields = typeHead(v.typ)
		patterns = p.Elems
	case *ast.PCtor:
		ctor = e.ctors[p.Name]
		patterns = p.Args
	case *ast.PRecord:
		ctor = e.ctors[p.Ctor]
		patterns = make([]ast.Pattern, len(ctor.Fields))
		for i, name := range p.Names {
			for field, fieldName := range ctor.FieldNames {
				if fieldName == name {
					patterns[field] = p.Pats[i]
					break
				}
			}
		}
	}
	kind := "tuple"
	if ctor != nil {
		kind = "ctor"
		con, args := typeHead(v.typ)
		data := e.p.DataTypes[con.Name]
		sub := make(map[*types.TVar]types.Type, len(args))
		for i, arg := range args {
			sub[data.TParams[i]] = arg
		}
		fields = make([]types.Type, len(ctor.Fields))
		for i, field := range ctor.Fields {
			fields[i] = substituteType(field, sub)
		}
	}
	values := make([]*term, len(fields))
	for i, field := range fields {
		name := "_"
		if p, ok := patterns[i].(*ast.PVar); ok {
			name = p.Name
		}
		value := e.fresh(name)
		ancestors := append(append([]int(nil), v.ancestors...), v.value.id)
		nested := proofVar{value: value, typ: field, ancestors: ancestors}
		if patterns[i] != nil {
			values[i] = e.splitPattern(patterns[i], nested, vars)
		} else {
			values[i] = value
		}
	}
	return &term{kind: kind, ctor: ctor, args: values}
}

func typeHead(t types.Type) (*types.TCon, []types.Type) {
	t = types.Unalias(t)
	if app, ok := t.(*types.TApp); ok {
		con, _ := types.Unalias(app.Fun).(*types.TCon)
		return con, app.Args
	}
	con, _ := t.(*types.TCon)
	return con, nil
}

func substituteType(t types.Type, sub map[*types.TVar]types.Type) types.Type {
	switch t := types.Unalias(t).(type) {
	case *types.TVar:
		if value := sub[t]; value != nil {
			return value
		}
		return t
	case *types.TApp:
		args := make([]types.Type, len(t.Args))
		for i, arg := range t.Args {
			args[i] = substituteType(arg, sub)
		}
		return types.App(substituteType(t.Fun, sub), args...)
	case *types.TFunc:
		params := make([]types.Type, len(t.Params))
		for i, param := range t.Params {
			params[i] = substituteType(param, sub)
		}
		return &types.TFunc{Params: params, Ret: substituteType(t.Ret, sub)}
	default:
		return t
	}
}

func (e *evaluator) unsupportedType(t types.Type, firstOrder bool, seen map[string]bool) string {
	return e.unsupportedTypeAt(t, firstOrder, true, seen)
}

// Constructor fields may contain opaque Float values, but IO and higher-order
// quantified fields retain their existing recursive exclusions.
func (e *evaluator) unsupportedTypeAt(t types.Type, firstOrder, checkFloat bool, seen map[string]bool) string {
	switch t := types.Unalias(t).(type) {
	case *types.TCon:
		switch t.Name {
		case "Float":
			if checkFloat {
				return "Float is not supported in laws"
			}
		case "IO":
			return "law depends on IO"
		}
		if data := e.p.DataTypes[t.Name]; data != nil && !seen[t.Name] {
			seen[t.Name] = true
			for _, ctor := range data.Ctors {
				for _, field := range ctor.Fields {
					if reason := e.unsupportedTypeAt(field, firstOrder, false, seen); reason != "" {
						return reason
					}
				}
			}
		}
	case *types.TApp:
		if reason := e.unsupportedTypeAt(t.Fun, firstOrder, checkFloat, seen); reason != "" {
			return reason
		}
		for _, arg := range t.Args {
			if reason := e.unsupportedTypeAt(arg, firstOrder, checkFloat, seen); reason != "" {
				return reason
			}
		}
	case *types.TFunc:
		if firstOrder {
			return "higher-order quantified parameters are not supported"
		}
		for _, param := range t.Params {
			if reason := e.unsupportedTypeAt(param, false, checkFloat, seen); reason != "" {
				return reason
			}
		}
		return e.unsupportedTypeAt(t.Ret, false, checkFloat, seen)
	}
	return ""
}
