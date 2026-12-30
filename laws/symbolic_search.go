package laws

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// SuggestSymbolicProof plans an explicit source proof on a private, checked
// draft. The caller supplies a fresh field binder prefix and must reparse and
// check the result. Branches count attempted alternatives, even on failure.
func SuggestSymbolicProof(ctx context.Context, p *types.Program, name, prefix string) (ast.Tactic, int, *types.Error) {
	if ctx == nil {
		return nil, 0, &types.Error{Msg: "nil proof context"}
	}
	if p == nil {
		return nil, 0, &types.Error{Msg: "nil checked program"}
	}
	s := symbolicSearch{ctx: ctx, prefix: prefix}
	body, err := s.plan(p, name)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return nil, s.branches, &types.Error{Msg: "planning " + sourceName(p, name) + ": " + err.Error(), Cause: err}
	}
	return body, s.branches, nil
}

var errSymbolicStuck = errors.New("no unresolved split closes the goal")

type symbolicSearch struct {
	*evaluator
	ctx      context.Context
	prefix   string
	branches int
	law      lawGoal
	env      *environment
	state    proofVar
	ctor     *types.Ctor
	fields   []*term // set only inside the record pattern
}

func (s *symbolicSearch) plan(p *types.Program, name string) (ast.Tactic, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	s.evaluator = newEvaluator(p)
	law, err := s.extractLaw(name)
	if err != nil {
		return nil, err
	}
	info, proof := p.Laws[name], p.Proofs[name]
	if len(law.Params) < 1 || len(law.Params) > 2 || len(info.TParams) != 0 || proof == nil || proof.Decl == nil || len(proof.Decl.Params) != len(law.Params) {
		return nil, fmt.Errorf("expected a monomorphic transition law")
	}
	if err := s.checkDependencies(info, proof); err != nil {
		return nil, err
	}
	env, vars := s.proofEnvironment(law, proof)
	s.law, s.env, s.state = law, env, vars[proof.Decl.Params[0].Name]
	ctors := s.constructors(s.state.typ)
	if len(ctors) != 1 || len(ctors[0].FieldNames) == 0 {
		return nil, fmt.Errorf("expected a named record parameter")
	}
	s.ctor = ctors[0]
	for _, typ := range s.ctor.Fields {
		if t := types.Unalias(typ); t != types.Bool && t != types.Int && !s.enum(t) {
			return nil, fmt.Errorf("expected Bool, Int or nullary enum fields")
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
	if !s.enum(event.typ) {
		return nil, fmt.Errorf("expected a nullary event enum")
	}
	return s.split(symbolicVariable(event), s.refine)
}

func (s *symbolicSearch) constructors(typ types.Type) []*types.Ctor {
	con, args := typeHead(typ)
	if con == nil || len(args) != 0 || s.p.DataTypes[con.Name] == nil {
		return nil
	}
	if _, opaque := s.p.ForeignHandleKeys[con.Name]; opaque {
		return nil
	}
	return s.p.DataTypes[con.Name].Ctors
}

func (s *symbolicSearch) enum(typ types.Type) bool {
	ctors := s.constructors(typ)
	for _, ctor := range ctors {
		if len(ctor.Fields) != 0 {
			return false
		}
	}
	return len(ctors) != 0
}

// Prefer projections: they do not substitute a wide record at every use.
// A projection assumption cannot refine an earlier requires fact. If stuck,
// retry this event with constructor solutions, sharing the same fuel reserve.
func (s *symbolicSearch) refine() (ast.Tactic, error) {
	at := s.fuel
	body, err := s.visit()
	if err != errSymbolicStuck {
		return body, err
	}
	s.nextBranch(at)
	return s.split(symbolicVariable(s.state), s.visit)
}

func (s *symbolicSearch) visit() (ast.Tactic, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.step(); err != nil {
		return nil, err
	}
	at := s.fuel
	if s.assumptions != nil {
		condition, _, err := s.contradiction()
		if err != nil {
			return nil, err
		}
		if condition != nil {
			return &ast.TAbsurd{}, nil
		}
		s.nextBranch(at)
	}
	for _, side := range []ast.Expr{s.law.LHS, s.law.RHS} {
		d, err := s.blocker(side)
		if err != nil {
			return nil, err
		}
		s.nextBranch(at)
		if d != nil {
			return s.split(d, s.visit)
		}
	}
	left, right, err := s.goal(s.law, s.env)
	if err != nil {
		return nil, err
	}
	if alphaEqual(left, right, nil) {
		return &ast.TRefl{}, nil
	}
	d, err := s.discriminator(left)
	if err == nil && d == nil {
		d, err = s.discriminator(right)
	}
	if err != nil {
		return nil, err
	}
	if d == nil && s.fields != nil && s.law.Requires != nil {
		// A false leaf can still be impossible. Do not let the premise
		// rewrite itself to true or split arbitrary unused state fields.
		s.nextBranch(at)
		parent := s.assumptions
		s.assumptions = nil
		premise, err := s.precondition(s.law, s.env)
		s.assumptions = parent
		if err != nil {
			return nil, err
		}
		d, err = s.discriminator(premise)
		if err != nil {
			return nil, err
		}
	}
	if d == nil {
		return nil, errSymbolicStuck
	}
	s.nextBranch(at)
	return s.split(d, s.visit)
}

// Probe a conditional or a blocked record argument before reading it back
// once per projection. Even one such open goal can exceed a path. Only
// descend into positions whose free variables are still the law parameters.
func (s *symbolicSearch) blocker(expr ast.Expr) (*symbolicSplit, error) {
	switch x := expr.(type) {
	case *ast.If:
		cond, err := s.eval(x.Cond, s.env, nil)
		if err != nil {
			return nil, err
		}
		if cond.kind != "bool" {
			cond, err = s.normal(cond)
			if err != nil {
				return nil, err
			}
		}
		if cond.kind != "bool" {
			return s.discriminator(cond)
		}
		if cond.flag {
			return s.blocker(x.Then)
		}
		return s.blocker(x.Else)
	case *ast.BlockExpr:
		if len(x.Block.Stmts) == 0 {
			return s.blocker(x.Block.Result)
		}
		if let, ok := x.Block.Stmts[0].(*ast.LetStmt); ok {
			return s.recordBlocker(let.Value)
		}
	case *ast.Call:
		for _, arg := range x.Args {
			if d, err := s.recordBlocker(arg); err != nil || d != nil {
				return d, err
			}
		}
	}
	return nil, nil
}

func (s *symbolicSearch) recordBlocker(arg ast.Expr) (*symbolicSplit, error) {
	if _, ok := arg.(*ast.Ident); ok || !autoTypeMatches(s.state.typ, types.AnnOf(arg).Type, nil) {
		return nil, nil
	}
	parent := s.assumptions
	if s.fields != nil {
		// Solutions alone suffice to suggest a guard. It must still be
		// undecided under the actual assumptions when we choose the split.
		s.assumptions = nil
	}
	value, err := s.eval(arg, s.env, nil)
	s.assumptions = parent
	if err != nil || value.kind != "if" && value.kind != "match" {
		return nil, err
	}
	return s.discriminator(value)
}

type symbolicSplit struct {
	value *term
	typ   types.Type
	expr  ast.Expr
}

func symbolicVariable(v proofVar) *symbolicSplit {
	return &symbolicSplit{v.value, v.typ, &ast.Ident{Name: v.value.name}}
}

func (s *symbolicSearch) split(d *symbolicSplit, next func() (ast.Tactic, error)) (ast.Tactic, error) {
	if err := s.step(); err != nil {
		return nil, err
	}
	match := &ast.TMatch{}
	if id, ok := d.expr.(*ast.Ident); ok {
		match.Var = id
	} else {
		match.Scrut = d.expr
	}
	match.Arms = s.inductionArms(match, d.typ)
	at := s.fuel
	for i := range match.Arms {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		s.nextBranch(at)
		s.branches++
		arm := &match.Arms[i]
		var vars map[string]proofVar
		if d.value == s.state.value {
			pat := arm.Pat.(*ast.PCtor)
			vars = make(map[string]proofVar, len(pat.Args))
			for j := range pat.Args {
				pat.Args[j] = &ast.PVar{Name: s.prefix + strconv.Itoa(j)}
			}
		}
		value := s.splitPattern(arm.Pat, proofVar{value: d.value, typ: d.typ}, vars)
		if pat, ok := arm.Pat.(*ast.PCtor); ok {
			pat.Name = sourceName(s.p, pat.Name)
		}
		parent := s.assumptions
		if d.value.kind == "var" {
			s.solutions[d.value.id] = value
			if d.value == s.state.value {
				s.fields = value.args
			}
		} else {
			s.refineMatch(d.value, value)
		}
		body, err := next()
		s.assumptions = parent
		if d.value.kind == "var" {
			delete(s.solutions, d.value.id)
			if d.value == s.state.value {
				s.fields = nil
			}
		}
		if err != nil {
			return nil, err
		}
		arm.Body = body
	}
	return match, nil
}
