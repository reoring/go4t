package laws

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// SuggestInductiveProof builds an untrusted source tactic for a Bool-record
// law, optionally quantified over a second, nullary-enum argument. The caller
// supplies a fresh field binder prefix. Branches counts attempted alternatives,
// including discarded splits. A suggestion is not a checker result: the caller
// must parse, type-check and independently prove the emitted declarations.
func SuggestInductiveProof(p *types.Program, name, prefix string) (ast.Tactic, int, *types.Error) {
	s := inductiveSearch{evaluator: newEvaluator(p), prefix: prefix}
	tactic, err := s.plan(name)
	if err != nil {
		return nil, s.branches, &types.Error{Msg: "planning " + sourceName(p, name) + ": " + err.Error(), Cause: err}
	}
	return tactic, s.branches, nil
}

type inductiveSearch struct {
	*evaluator
	law      lawGoal
	env      *environment
	state    proofVar
	ctor     *types.Ctor
	prefix   string
	fields   []*term // nil until the record constructor is split
	blocked  bool    // some projection leaves need constructor refinement
	branches int
}

func (s *inductiveSearch) plan(name string) (ast.Tactic, error) {
	law, err := s.extractLaw(name)
	if err != nil {
		return nil, err
	}
	info, proof := s.p.Laws[name], s.p.Proofs[name]
	if len(law.Params) < 1 || len(law.Params) > 2 || len(info.TParams) != 0 {
		return nil, fmt.Errorf("expected a monomorphic transition law")
	}
	if err := s.checkDependencies(info, proof); err != nil {
		return nil, err
	}
	env, vars := s.proofEnvironment(law, proof)
	s.law, s.env, s.state = law, env, vars[proof.Decl.Params[0].Name]
	con, args := typeHead(s.state.typ)
	if con == nil || len(args) != 0 || s.p.DataTypes[con.Name] == nil || len(s.p.DataTypes[con.Name].Ctors) != 1 {
		return nil, fmt.Errorf("expected a record parameter")
	}
	s.ctor = s.p.DataTypes[con.Name].Ctors[0]
	if len(s.ctor.FieldNames) == 0 {
		return nil, fmt.Errorf("expected named fields")
	}
	for _, field := range s.ctor.Fields {
		if types.Unalias(field) != types.Bool {
			return nil, fmt.Errorf("expected Bool fields")
		}
	}
	if err := s.assumePrecondition(law, env); err != nil {
		return nil, err
	}
	s.branchFuel = proofLimit - StepLimit
	if len(law.Params) == 1 {
		return s.refine()
	}
	event := vars[proof.Decl.Params[1].Name]
	con, args = typeHead(event.typ)
	if con == nil || len(args) != 0 || s.p.DataTypes[con.Name] == nil {
		return nil, fmt.Errorf("expected an event enum")
	}
	match := &ast.TMatch{Var: &ast.Ident{Name: event.value.name}}
	atSplit := s.fuel
	for _, ctor := range s.p.DataTypes[con.Name].Ctors {
		if len(ctor.Fields) != 0 {
			return nil, fmt.Errorf("expected nullary events")
		}
		s.nextBranch(atSplit)
		s.branches++
		s.solutions[event.value.id] = &term{kind: "ctor", ctor: ctor}
		body, err := s.refine()
		delete(s.solutions, event.value.id)
		if err != nil {
			return nil, err
		}
		pat := &ast.PCtor{Name: sourceName(s.p, ctor.Name)}
		match.Arms = append(match.Arms, ast.TacticArm{Pat: pat, Body: body})
	}
	return match, nil
}

// Projection splits keep wide, unrelated fields symbolic. If they get stuck,
// destructure the record instead: solutions for its fields also refine earlier
// requires facts, unlike later assumptions about projections. Neither strategy
// resets fuel. Replay the projection tree on the new binders: re-evaluating
// a still-open conditional after substituting a wide record at every use can
// cost more than checking all its closed leaves.
func (s *inductiveSearch) refine() (ast.Tactic, error) {
	atSplit := s.fuel
	s.blocked = false
	hints, err := s.visit(nil)
	if err != nil || !s.blocked {
		return hints, err
	}
	s.nextBranch(atSplit)
	pat := &ast.PCtor{Name: s.ctor.Name, Args: make([]ast.Pattern, len(s.ctor.Fields))}
	for i := range pat.Args {
		pat.Args[i] = &ast.PVar{Name: s.prefix + strconv.Itoa(i)}
	}
	s.branches++
	record := s.splitPattern(pat, s.state, make(map[string]proofVar, len(pat.Args)))
	s.solutions[s.state.value.id] = record
	s.fields = record.args
	body, err := s.visit(hints)
	delete(s.solutions, s.state.value.id)
	s.fields = nil
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, fmt.Errorf("no unresolved split closes the goal")
	}
	pat.Name = sourceName(s.p, s.ctor.Name)
	return &ast.TMatch{Var: &ast.Ident{Name: s.state.value.name}, Arms: []ast.TacticArm{{Pat: pat, Body: body}}}, nil
}

func (s *inductiveSearch) visit(hint ast.Tactic) (ast.Tactic, error) {
	atSplit := s.fuel
	if s.fields != nil {
		if m, ok := hint.(*ast.TMatch); ok {
			projection := m.Scrut.(*ast.Field)
			field := s.fields[slices.Index(s.ctor.FieldNames, projection.Name)]
			// A consequence of requires may already decide this bit. The
			// checker rejects a redundant match even with an absurd arm.
			if value := s.assume(field); value.kind == "bool" {
				if value.flag {
					return s.visit(m.Arms[0].Body)
				}
				return s.visit(m.Arms[1].Body)
			}
			return s.split(field, m)
		}
		condition, _, err := s.contradiction()
		if err != nil {
			return nil, err
		}
		if condition != nil {
			return &ast.TAbsurd{}, nil
		}
	}
	left, right, err := s.goal(s.law, s.env)
	if err != nil {
		return nil, err
	}
	if alphaEqual(left, right, nil) {
		return &ast.TRefl{}, nil
	}
	field := s.discriminator(left)
	if field == nil && s.fields != nil {
		// A closed false result can still be impossible. Look only in the
		// remaining premise, never enumerate every unrelated state field.
		parent := s.assumptions
		s.assumptions = nil
		premise, err := s.precondition(s.law, s.env)
		s.assumptions = parent
		if err != nil {
			return nil, err
		}
		field = s.discriminator(premise)
	}
	if field == nil {
		s.blocked = true
		return nil, nil
	}
	// The failed refl probe is not an ancestor in the emitted proof. Charge
	// its work to the same finite sibling reserve as both alternatives.
	s.nextBranch(atSplit)
	return s.split(field, nil)
}

// Follow the first free discriminator in the residual goal, not declaration
// order. Never lift a binder out of a residual match or lambda.
func (s *inductiveSearch) discriminator(t *term) *term {
	if s.fields == nil {
		if t.kind == "field" && t.ctor == s.ctor && t.args[0] == s.state.value && s.assume(t) == t {
			return t
		}
	} else if t.kind == "var" && s.solutions[t.id] == nil {
		for _, field := range s.fields {
			if t.id == field.id && s.assume(field) == field {
				return field
			}
		}
	}
	for _, arg := range t.args {
		if field := s.discriminator(arg); field != nil {
			return field
		}
	}
	return nil
}

func (s *inductiveSearch) split(field *term, hint *ast.TMatch) (ast.Tactic, error) {
	match := &ast.TMatch{}
	if s.fields == nil {
		match.Scrut = &ast.Field{X: &ast.Ident{Name: s.state.value.name}, Name: s.ctor.FieldNames[field.index], Index: -1}
	} else {
		match.Var = &ast.Ident{Name: field.name}
	}
	atSplit := s.fuel
	for i, truth := range []bool{true, false} {
		s.nextBranch(atSplit)
		s.branches++
		parent := s.assumptions
		if s.fields == nil {
			s.refineMatch(field, boolean(truth))
		} else {
			s.solutions[field.id] = boolean(truth)
		}
		var next ast.Tactic
		if hint != nil {
			next = hint.Arms[i].Body
		}
		body, err := s.visit(next)
		if s.fields == nil {
			s.assumptions = parent
		} else {
			delete(s.solutions, field.id)
		}
		if err != nil || s.fields != nil && body == nil {
			return nil, err
		}
		pat := &ast.PLit{X: &ast.BoolLit{Value: truth}}
		match.Arms = append(match.Arms, ast.TacticArm{Pat: pat, Body: body})
	}
	return match, nil
}
