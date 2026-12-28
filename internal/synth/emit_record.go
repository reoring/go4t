package synth

import (
	"strconv"

	"github.com/reoring/go4t/ast"
)

type proofField struct {
	name string
	typ  string
}

// All generated proofs can share this pattern in memory. Its variables are
// fresh even when the author has named a parameter after a field or target.
func (e *emitter) recordPattern() {
	p := e.Target.Params[0]
	used := map[string]bool{e.Target.Name: true, p.Name: true}
	for _, decl := range e.File.Decls {
		switch d := decl.(type) {
		case *ast.TypeDecl:
			if d.Name == p.Type.(*ast.TypeName).Name {
				e.record = &ast.PCtor{Name: d.Ctors[0].Name, Args: make([]ast.Pattern, len(e.Axes))}
			}
		case *ast.LawDecl:
			used[d.Name], used[d.Params[0].Name] = true, true
		}
	}
	e.fields = make(map[string]proofField, len(e.Axes))
	next := 0
	for i, axis := range e.Axes {
		var name string
		for name == "" || used[name] {
			name = "field" + strconv.Itoa(next)
			next++
		}
		e.fields[axis.Field] = proofField{name: name, typ: axis.Type}
		e.record.Args[i] = &ast.PVar{Name: name}
	}
}

func (e *emitter) recordProof(law *ast.LawDecl, decision ast.Expr, pinned map[string]bool) (ast.Tactic, error) {
	// The outer match, scrutinee, arm, constructor and one binder per field.
	if len(e.Axes)+4 > e.remaining {
		return nil, nodeLimit(law)
	}
	e.remaining -= len(e.Axes) + 4
	if e.record == nil {
		e.recordPattern()
	}
	var rhs string
	if f, ok := law.RHS.(*ast.Field); ok {
		if _, fixed := pinned[f.Name]; !fixed {
			rhs = f.Name
		}
	}
	body, err := e.refine(law, decision, pinned, rhs)
	if err != nil {
		return nil, err
	}
	return &ast.TMatch{
		Var:  &ast.Ident{Name: law.Params[0].Name},
		Arms: []ast.TacticArm{{Pat: e.record, Body: body}},
	}, nil
}

// Follow the actual decision separately in each branch. A guard is an
// assumption on the projection, which the checker re-normalizes after the
// constructor split. It rules out the opposite arm without another tactic.
func (e *emitter) refine(law *ast.LawDecl, decision ast.Expr, pinned map[string]bool, rhs string) (ast.Tactic, error) {
	match, ok := decision.(*ast.Match)
	var field string
	if ok {
		field = match.Scrut.(*ast.Field).Name
		if want, fixed := pinned[field]; fixed {
			i := 0 // Bool is ordered false, true
			if want {
				i = 1
			}
			return e.refine(law, match.Arms[i].Body, pinned, rhs)
		}
	} else if rhs != "" {
		// A copied singleton field has no decision split, but is still a
		// variable on the right until refined to its sole constructor.
		field = rhs
	} else {
		if e.remaining == 0 {
			return nil, nodeLimit(law)
		}
		e.remaining--
		return &ast.TRefl{}, nil
	}
	if field == rhs {
		rhs = ""
	}
	v := e.fields[field]
	values, nodes := e.split(v.typ)
	if nodes > e.remaining {
		return nil, nodeLimit(law)
	}
	e.remaining -= nodes
	arms := make([]ast.TacticArm, len(values))
	for i, value := range values {
		var child ast.Expr
		if match != nil {
			child = match.Arms[i].Body
		}
		body, err := e.refine(law, child, pinned, rhs)
		if err != nil {
			return nil, err
		}
		arms[i] = ast.TacticArm{Pat: pattern(value), Body: body}
	}
	return &ast.TMatch{Var: &ast.Ident{Name: v.name}, Arms: arms}, nil
}
