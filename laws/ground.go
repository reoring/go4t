package laws

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// ConfirmGroundCounterexample replays one diagnostic for a checked, single
// Bool-record law. It never searches, assumes a premise, or proves a law.
// Use the decision result before an enclosing ! or match, the truth value
// of a permission predicate, or the complete tuple for a multi-call law.
func ConfirmGroundCounterexample(p *types.Program, name string, input map[string]bool, actual, rhs string) error {
	e := newEvaluator(p)
	goal, err := e.extractLaw(name)
	if err != nil {
		return err
	}
	if len(goal.Params) != 1 || len(p.Laws[name].TParams) != 0 {
		return fmt.Errorf("expected one monomorphic record parameter")
	}
	con, args := typeHead(goal.Params[0].Type)
	if con == nil || len(args) != 0 || p.DataTypes[con.Name] == nil || len(p.DataTypes[con.Name].Ctors) != 1 {
		return fmt.Errorf("expected a record parameter")
	}
	ctor := p.DataTypes[con.Name].Ctors[0]
	if len(input) == 0 || len(ctor.FieldNames) != len(input) {
		return fmt.Errorf("ground input does not cover the record")
	}
	fields := make([]*term, len(input))
	for i, field := range ctor.FieldNames {
		value, ok := input[field]
		if !ok || ctor.Fields[i] != types.Bool {
			return fmt.Errorf("expected Bool field %s", field)
		}
		fields[i] = boolean(value)
	}
	if err := e.checkDependencies(p.Laws[name], p.Proofs[name]); err != nil {
		return err
	}
	env := child(nil)
	env.values[goal.Params[0].Name] = &term{kind: "ctor", ctor: ctor, args: fields}
	ok, err := e.preconditionHolds(goal, env)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("ground input does not satisfy requires")
	}
	left, right, err := e.equation(goal, env)
	if err != nil {
		return err
	}
	if !closedCandidate(left) || !closedCandidate(right) || alphaEqual(left, right, nil) {
		return fmt.Errorf("ground equation did not reduce to unequal values")
	}
	// An unequal predicate alone would not confirm which constructor the
	// decision returned. Evaluate its subject on the very same binding.
	var subject ast.Expr
	switch x := goal.LHS.(type) {
	case *ast.Unary:
		subject = x.X
	case *ast.Match:
		subject = x.Scrut
	}
	if subject != nil {
		left, err = e.eval(subject, env, nil)
		if err != nil {
			return err
		}
		left, err = e.normal(left)
		if err != nil {
			return err
		}
	}
	if actual == "" || rhs == "" || groundValue(p, left) != actual || groundValue(p, right) != rhs {
		return fmt.Errorf("ground values disagree with the reported counterexample")
	}
	return nil
}

// Ground diagnostics use source constructor names, not qualified internal
// names or a pretty-printer that may abbreviate large terms.
func groundValue(p *types.Program, value *term) string {
	switch value.kind {
	case "bool":
		return strconv.FormatBool(value.flag)
	case "ctor":
		if len(value.args) == 0 {
			return sourceName(p, value.ctor.Name)
		}
	case "tuple":
		parts := make([]string, len(value.args))
		for i, arg := range value.args {
			parts[i] = groundValue(p, arg)
			if parts[i] == "" {
				return ""
			}
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	return ""
}
