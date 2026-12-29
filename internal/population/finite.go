package population

import (
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/population"
)

// planRoles changes only tactics in the unqualified template. An ordinary
// check can expose a new failure after the independent proofs close: auto now
// has more lemmas to consider. Refine each failing auto at most once.
func planRoles(s *System, selected []engine.Helper) (string, int, error) {
	source := statements(s, selected)
	for {
		file, p, err := compile(s, source)
		if err != nil {
			return "", 0, err
		}
		branches := 0
		for _, decl := range file.Decls {
			if proof, ok := decl.(*ast.ProofDecl); ok {
				branches += roleBranches(p.Proofs[proof.Name].Decl.Body, len(s.Events))
			}
		}
		failures := checkRoles(p)
		if len(failures) == 0 {
			return source, branches, nil
		}
		for _, d := range failures {
			proof := failedRole(file, d)
			if proof == nil {
				// A stuck goal must not hide another exhausted obligation.
				for _, failure := range failures {
					if laws.IsFuelFailure(failure) {
						return "", branches, fmt.Errorf("%w: %w", ErrBound, failure)
					}
				}
				return "", branches, d
			}
			proof.Body = roleTactic(s, selected, proof)
		}
		source = string(format.File(file))
	}
}

func checkRoles(p *types.Program) []*types.Error {
	independent := make(map[string]bool, len(p.Laws))
	for name := range p.Laws {
		independent[name] = true
	}
	if failures := laws.CheckIndependent(p, independent); len(failures) != 0 {
		return failures
	}
	return laws.CheckProgram(p)
}

// Initializers, premises and errors outside the generated proofs are not
// search goals. Attribute failures by span, not by the diagnostic text.
func failedRole(file *ast.File, d *types.Error) *ast.ProofDecl {
	if d.File == file.Name {
		for _, decl := range file.Decls {
			proof, ok := decl.(*ast.ProofDecl)
			if ok && proof.Pos.Line <= d.Pos.Line && d.Pos.Line <= proof.End.Line {
				if _, auto := proof.Body.(*ast.TAuto); auto {
					return proof
				}
			}
		}
	}
	return nil
}

func roleTactic(s *System, selected []engine.Helper, proof *ast.ProofDecl) ast.Tactic {
	// A Bool shared fact can be forced by a later worker case. Split it
	// first, before a match on an already-decided fact would be rejected.
	if s.Shared.Kind == "bool" && s.Worker.Kind == "enum" {
		body := &ast.TMatch{Var: &ast.Ident{Name: "e"}, Bare: true}
		workers := roleVariants(s.Worker.Variants)
		for i := len(proof.Params) - 2; i > 0; i-- {
			body = roleMatch(proof.Params[i].Name, workers, body)
		}
		return roleMatch("g", roleBits(), body)
	}
	var body ast.Tactic = &ast.TAuto{}
	switch s.Worker.Kind {
	case "enum":
		// Resolve the first endpoint of an ordered pair. For right and
		// third-party preservation that endpoint is not the actor.
		first := "a"
		if proof.Name == "_pop9Right" || proof.Name == "_pop9Third" {
			first = "b"
		}
		body = roleMatch(first, roleVariants(s.Worker.Variants), body)
	case "record":
		// Refine the antecedent of a local implication, not every field of
		// every participant. A constructor pattern also refines requires.
		fields := s.Worker.Fields[:min(2, len(s.Worker.Fields))]
		for _, h := range selected {
			if h.Arity == 1 && len(h.If) != 0 {
				fields = nil
				for _, atom := range h.If {
					if atom.Argument == 1 {
						fields = append(fields, atom.Name)
					}
				}
				break
			}
		}
		pat := &ast.PCtor{Name: s.Worker.Constructor, Args: make([]ast.Pattern, len(s.Worker.Fields))}
		for i, name := range s.Worker.Fields {
			pat.Args[i] = &ast.PWild{}
			if slices.Contains(fields, name) {
				pat.Args[i] = roleBits()
			}
		}
		body = roleMatch("a", pat, body)
	case "bool":
		if s.Shared.Kind == "record" {
			if guarded := guardedRole(s, selected, proof.Name); guarded != nil {
				return guarded
			}
		}
	}
	return roleMatch("e", roleVariants(s.Events), body)
}

func roleMatch(name string, pat ast.Pattern, body ast.Tactic) *ast.TMatch {
	return &ast.TMatch{Var: &ast.Ident{Name: name}, Arms: []ast.TacticArm{{Pat: pat, Body: body}}}
}

func roleVariants(names []string) ast.Pattern {
	choices := &ast.POr{Alts: make([]ast.Pattern, len(names))}
	for i, name := range names {
		choices.Alts[i] = &ast.PCtor{Name: name}
	}
	return choices
}

func roleBit(b bool) ast.Pattern { return &ast.PLit{X: &ast.BoolLit{Value: b}} }
func roleBits() ast.Pattern      { return &ast.POr{Alts: []ast.Pattern{roleBit(false), roleBit(true)}} }

// A two-worker schema concludes a shared fact. For named helpers, recognize
// the same implication shape as the generated disjunction.
func pairFlag(s *System, selected []engine.Helper) *ast.Field {
	for _, h := range selected {
		if h.Arity != 2 {
			continue
		}
		field := h.Then.Name
		if h.Function != "" {
			if or, ok := roleFunction(s, h.Function).Body.Result.(*ast.Binary); ok && or.Op == "||" {
				if f, ok := or.R.(*ast.Field); ok {
					field = f.Name
				}
			}
		}
		if slices.Contains(s.Shared.Fields, field) {
			return &ast.Field{X: &ast.Ident{Name: "g"}, Name: field, Index: -1}
		}
	}
	return nil
}

// For guarded updates, keep the stuttering arm symbolic. Substituting every
// Bool into every pair premise before evaluating the step costs substantially
// more checker fuel. A guard is just a hint; both arms must still prove the law.
func guardedRole(s *System, selected []engine.Helper, name string) ast.Tactic {
	step := roleFunction(s, s.Step)
	m, ok := step.Body.Result.(*ast.Match)
	if !ok || len(step.Body.Stmts) != 0 {
		return nil
	}
	if id, ok := m.Scrut.(*ast.Ident); !ok || id.Name != step.Params[2].Name {
		return nil
	}
	flag := pairFlag(s, selected)
	transition := &ast.TMatch{Var: &ast.Ident{Name: "e"}}
	for _, arm := range m.Arms {
		update, ok := arm.Body.(*ast.If)
		_, constructor := arm.Pat.(*ast.PCtor)
		if !ok || !constructor || arm.Guard != nil {
			return nil
		}
		guard := roleGuard(update.Cond, step.Params)
		if guard == nil {
			return nil
		}
		var yes ast.Tactic = &ast.TAuto{}
		if flag != nil {
			switch name {
			case "_pop9Left", "_pop9Right":
				// If the guard already tests the flag, matching it again can
				// be illegal. Otherwise expose the peer's local implication.
				peer := &ast.TMatch{Var: &ast.Ident{Name: "b"}}
				ast.Walk(guard, func(n ast.Node) {
					if f, ok := n.(*ast.Field); ok && f.Name == flag.Name {
						peer.Bare = true
					}
				})
				if !peer.Bare {
					peer.Arms = []ast.TacticArm{
						{Pat: roleBit(false), Body: &ast.TRefl{}},
						{Pat: roleBit(true), Body: &ast.TMatch{Scrut: flag, Bare: true}},
					}
				}
				yes = peer
			case "_pop9Third":
				yes = &ast.TRefl{}
			}
		}
		body := &ast.TIf{Cond: guard, Then: yes, Else: &ast.TRefl{}}
		transition.Arms = append(transition.Arms, ast.TacticArm{Pat: arm.Pat, Body: body})
	}
	if name != "_pop9Third" || flag == nil {
		return transition
	}
	// Split the pair helper (!b || !c || flag) before the action. Only the
	// contradictory branch needs concrete bystanders. In particular no
	// truth-table observation is used to discard the case b == c == true.
	absurd := &ast.TAbsurd{}
	impossible := &ast.TMatch{Var: &ast.Ident{Name: "b"}, Arms: []ast.TacticArm{
		{Pat: roleBit(false), Body: absurd}, {Pat: roleBit(true), Body: roleMatch("c", roleBits(), absurd)},
	}}
	missing := &ast.Binary{Op: "||", L: &ast.Unary{Op: "!", X: &ast.Ident{Name: "b"}}, R: &ast.Unary{Op: "!", X: &ast.Ident{Name: "c"}}}
	return &ast.TIf{Cond: missing, Then: transition, Else: &ast.TIf{Cond: flag, Then: transition, Else: impossible}}
}

func roleFunction(s *System, name string) *ast.FuncDecl {
	for _, file := range s.Modules[len(s.Modules)-1].Files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name == name {
				return fn
			}
		}
	}
	return nil
}

// Rebind just first-order Boolean tests on the two state parameters. Do not
// copy local binders or free names from the model into a proof.
func roleGuard(x ast.Expr, params []ast.Param) ast.Expr {
	switch x := x.(type) {
	case *ast.Ident:
		if x.Name == params[1].Name {
			return &ast.Ident{Name: "a"}
		}
	case *ast.Field:
		if id, ok := x.X.(*ast.Ident); ok && id.Name == params[0].Name {
			return &ast.Field{X: &ast.Ident{Name: "g"}, Name: x.Name, Index: -1}
		}
	case *ast.Unary:
		if arg := roleGuard(x.X, params); x.Op == "!" && arg != nil {
			return &ast.Unary{Op: "!", X: arg}
		}
	case *ast.Binary:
		l, r := roleGuard(x.L, params), roleGuard(x.R, params)
		if (x.Op == "&&" || x.Op == "||") && l != nil && r != nil {
			return &ast.Binary{Op: x.Op, L: l, R: r}
		}
	}
	return nil
}

// Count explicit alternatives, including those sharing a tactic in an or-pattern.
func roleBranches(t ast.Tactic, events int) int {
	switch t := t.(type) {
	case *ast.TIf:
		return 2 + roleBranches(t.Then, events) + roleBranches(t.Else, events)
	case *ast.TMatch:
		if t.Bare {
			if t.Var != nil && t.Var.Name == "e" {
				return events
			}
			return 2 // Bare state splits above are Bool.
		}
		var branches int
		for _, arm := range t.Arms {
			branches += len(arm.Alts) * (1 + roleBranches(arm.Body, events))
		}
		return branches
	}
	return 0
}
