package synth

import (
	"fmt"

	"github.com/reoring/go4t/ast"
)

// Keep the original diagnostic and span, including any expanded row context
// for a name collision. Invalid claims are not counterexamples.
func (a *analysis) statementError(name string, err error) error {
	if !a.obligations[name] {
		return err
	}
	return &Failure{Phase: "obligations", Outcome: "UNSUPPORTED", Err: fmt.Errorf("invariant %s: %w", name, err)}
}

// Resolve an independent claim without constructing an equation or evaluating
// the target. Only the frozen, checked implementation can refute a claim.
func (a *analysis) invariant(law *ast.LawDecl, resultType string, plan *claimPlan) error {
	if a.input.record == nil || len(a.Axes) == 0 {
		return analysisError(law, "UNSUPPORTED: invariants require one nonempty flat Bool record")
	}
	for _, axis := range a.Axes {
		if axis.Type != "Bool" {
			return analysisError(law, "UNSUPPORTED: invariants require a flat Bool record; field %s has type %s", axis.Field, axis.Type)
		}
	}
	scope, _, err := a.lawParameters(law)
	if err != nil {
		return err
	}
	plan.guard, err = a.claimGuard(law.Requires, scope, true)
	if err != nil {
		return err
	}
	if tuple, ok := law.LHS.(*ast.TupleLit); ok && !law.Predicate {
		return a.tupleInvariant(law, scope, tuple, resultType, plan)
	}

	// Peel only the permitted predicate forms. A simple equation always
	// requires a direct call, even when its right side is literal true.
	subject := law.LHS
	if law.Predicate {
		if call, h := a.helperCall(subject); h != nil {
			if err := a.useHelper(call, h, scope, resultType); err != nil {
				return err
			}
			plan.predicate = h.decl
			plan.updates = []cube{{}}
			subject = call.Args[1]
		} else if m, ok := subject.(*ast.Match); ok {
			if resultType == "Bool" {
				return analysisError(m, "UNSUPPORTED: invariant match requires an enum result")
			}
			if err := a.invariantArms(m, resultType, nil); err != nil {
				return err
			}
			subject = m.Scrut
		} else {
			if resultType != "Bool" {
				return analysisError(subject, "UNSUPPORTED: expected an equation or exhaustive Bool-valued match on %s", resultType)
			}
			if not, ok := subject.(*ast.Unary); ok && not.Op == "!" {
				subject = not.X
			}
		}
	}
	call, ok := subject.(*ast.Call)
	if !ok || call.Pipe != nil {
		return analysisError(subject, "UNSUPPORTED: expected a direct call to %s on the whole record", a.Target.Name)
	}
	if err := a.resolveTargetCall(law, scope, call); err != nil {
		return err
	}
	if !law.Predicate {
		_, err = a.operand(law.RHS, scope, resultType)
	}
	return err
}

// Only a permission helper can read fields in the arms of the match.
func (a *analysis) invariantArms(m *ast.Match, resultType string, fields *layout) error {
	seen := make([]bool, len(a.result))
	for i := range m.Arms {
		arm := &m.Arms[i]
		pat, ok := arm.Pat.(*ast.PCtor)
		if !ok || pat.List || len(pat.Args) != 0 {
			return analysisError(arm.Pat, "UNSUPPORTED: expected one explicit nullary constructor per invariant match arm")
		}
		ctor, ok := a.constructors[pat.Name]
		if !ok {
			return analysisError(pat, "unknown constructor %s", pat.Name)
		}
		if ctor.typ != resultType {
			return analysisError(pat, "type mismatch: expected %s, got %s", resultType, ctor.typ)
		}
		if seen[ctor.literal] {
			return analysisError(pat, "duplicate invariant match arm for %s", pat.Name)
		}
		seen[ctor.literal] = true
		if arm.Guard != nil {
			return analysisError(arm.Guard, "UNSUPPORTED: invariant match arms cannot have guards")
		}
		if fields != nil {
			if err := a.permissionExpr(arm.Body, *fields); err != nil {
				return err
			}
		} else if _, ok := arm.Body.(*ast.BoolLit); !ok {
			return analysisError(arm.Body, "UNSUPPORTED: expected a Bool literal in invariant match arm for %s", pat.Name)
		}
	}
	for i, name := range a.result {
		if !seen[i] {
			return analysisError(m, "non-exhaustive invariant match; missing: %s", name)
		}
	}
	return nil
}
