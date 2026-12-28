package synth

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/types"
)

// inspectClaim is diagnostic only. Even exhaustive agreement here must be
// followed by a checked proof. A failure needs a second, ordinary evaluation.
func (d *decisionReader) inspectClaim(t *Table, law *ast.LawDecl, report *ObligationReport) error {
	report.Premises, report.Examined = 0, 0
	report.Input, report.Expected, report.Actual = nil, "", ""
	claim, err := d.claim(law, t)
	if err != nil {
		return analysisError(law, "invariant %s: %v", law.Name, err)
	}
	report.Premises = claim.guard.count(len(t.Results))
	reduced := d.cofactor(d.root, claim.guard)
	first := -1
	var expected, actual string
	err = d.representatives(reduced, claim.guard, claim.field, func(row int, got string) error {
		report.Examined++
		if got != t.Results[row] {
			return analysisError(law, "invariant %s: frozen decision disagrees with solved row %d", law.Name, row)
		}
		want := claim.constant
		if claim.field != 0 {
			want = strconv.FormatBool(row&claim.field != 0)
		}
		if claim.accepted != nil {
			if claim.accepted[got] {
				return nil
			}
		} else if got == want {
			return nil
		}
		// A cut or a field used only by the property can visit a more
		// significant input after a less significant one.
		if first < 0 || row < first {
			first, expected, actual = row, want, got
		}
		return nil
	})
	if err != nil || first < 0 {
		return err
	}
	if claim.accepted != nil {
		var allowed []string
		for _, ctor := range t.Domains[d.result] {
			if claim.accepted[ctor] {
				allowed = append(allowed, ctor)
			}
		}
		expected = strings.Join(allowed, " | ")
		if expected == "" {
			expected = "match result true (no accepted constructor)"
		}
	}
	return reportCounterexample(t, d.root, law, report, first, expected, actual)
}

// Replay a simple or relational failure on the complete original input.
// A diagnostic projection alone never establishes a counterexample.
func reportCounterexample(t *Table, root ast.Expr, law *ast.LawDecl, report *ObligationReport, first int, expected, actual string) error {
	input := make(map[string]bool, len(t.Axes))
	bindings := make([]string, len(t.Axes))
	for i, axis := range t.Axes {
		input[axis.Field] = first&axis.Stride != 0
		bindings[i] = fmt.Sprintf("%s.%s = %t", law.Params[0].Name, axis.Field, input[axis.Field])
	}
	rhs := expected
	if law.Predicate {
		rhs = "true" // the equation checked for a predicate is predicate == true
	}
	if err := confirmClaim(t, root, law, input, actual, rhs); err != nil {
		return analysisError(law, "invariant %s: cannot confirm row %d: %v", law.Name, first, err)
	}
	report.Input, report.Expected, report.Actual = input, expected, actual
	return &Failure{Phase: "obligations", Outcome: "COUNTEREXAMPLE", Err: analysisError(law,
		"COUNTEREXAMPLE: invariant %s(%s): expected %s, got %s", law.Name, strings.Join(bindings, ", "), expected, actual)}
}

type groundClaim struct {
	guard    cube // includes fields absent from the decision
	constant string
	field    int
	accepted map[string]bool // exhaustive enum predicate, including false arms
}

func (d *decisionReader) claim(law *ast.LawDecl, t *Table) (groundClaim, error) {
	var c groundClaim
	target := t.Target.Name
	if len(law.Params) != 1 || len(law.TParams) != 0 {
		return c, fmt.Errorf("expected one record binder")
	}
	binder := law.Params[0].Name
	if typ, ok := law.Params[0].Type.(*ast.TypeName); !ok || typ.Name != d.record || len(typ.Args) != 0 || binder == target {
		return c, fmt.Errorf("invalid record binder %s", binder)
	}
	if err := guards(law.Requires, func(expr ast.Expr, want bool) error {
		if _, call := expr.(*ast.Call); call && want {
			// Only the original analyzed statement can borrow a resolved
			// helper guard. Its cube already includes all direct conjuncts.
			if plan, ok := t.claims[law]; ok && len(plan.updates) == 0 {
				c.guard = plan.guard
				return nil
			}
		}
		bit := d.field(expr, binder)
		if bit == 0 {
			return fmt.Errorf("expected a signed Boolean field guard")
		}
		if c.guard.fixed&bit != 0 && (c.guard.positive&bit != 0) != want {
			return fmt.Errorf("requires can never hold")
		}
		c.guard.fixed |= bit
		if want {
			c.guard.positive |= bit
		}
		return nil
	}); err != nil {
		return c, err
	}
	subject := law.LHS
	if law.Predicate {
		if rhs, ok := law.RHS.(*ast.BoolLit); !ok || !rhs.Value {
			return c, fmt.Errorf("expected predicate == true")
		}
		switch x := subject.(type) {
		case *ast.Match:
			if d.enum == nil || x.SourceArms != nil || len(x.Arms) != len(d.enum) {
				return c, fmt.Errorf("expected an exhaustive enum predicate")
			}
			c.accepted = make(map[string]bool, len(x.Arms))
			for _, arm := range x.Arms {
				p, patternOK := arm.Pat.(*ast.PCtor)
				b, bodyOK := arm.Body.(*ast.BoolLit)
				if !patternOK || !bodyOK || arm.Guard != nil || len(p.Args) != 0 || p.List || !d.enum[p.Name] {
					return c, fmt.Errorf("invalid enum predicate arm")
				}
				if _, duplicate := c.accepted[p.Name]; duplicate {
					return c, fmt.Errorf("duplicate enum predicate arm %s", p.Name)
				}
				c.accepted[p.Name] = b.Value
			}
			subject = x.Scrut
		case *ast.Unary:
			if d.result != "Bool" || x.Op != "!" {
				return c, fmt.Errorf("expected negated Bool call")
			}
			c.constant, subject = "false", x.X
		default:
			if d.result != "Bool" {
				return c, fmt.Errorf("expected a Bool predicate")
			}
			c.constant = "true"
		}
	} else if value, ok := d.literal(law.RHS, d.result); ok {
		c.constant = value
	} else if c.field = d.field(law.RHS, binder); c.field == 0 || d.result != "Bool" {
		return c, fmt.Errorf("invalid result of type %s", d.result)
	}
	call, ok := subject.(*ast.Call)
	if !ok || call.Pipe != nil || len(call.Args) != 1 {
		return c, fmt.Errorf("expected a direct call on the whole record")
	}
	fn, fnOK := call.Fn.(*ast.Ident)
	arg, argOK := call.Args[0].(*ast.Ident)
	if !fnOK || !argOK || fn.Name != target || arg.Name != binder || fn.Placeholder || arg.Placeholder {
		return c, fmt.Errorf("expected %s(%s)", target, binder)
	}
	return c, nil
}

// Only a potential counterexample needs a typed copy. Give the ordinary
// evaluator exactly the frozen body and this claim, without any proof context.
func confirmClaim(t *Table, root ast.Expr, law *ast.LawDecl, input map[string]bool, actual, rhs string) error {
	file, fn := *t.File, *t.Target
	fn.Body = &ast.Block{Result: root}
	file.Decls = nil
	for _, decl := range t.File.Decls {
		switch decl.(type) {
		case *ast.TypeDecl, *ast.FuncDecl:
			if decl == t.Target {
				decl = &fn
			}
			file.Decls = append(file.Decls, decl)
		}
	}
	file.Decls = append(file.Decls, law)
	mods, err := modules.LoadStandalone(&file)
	if err != nil {
		return err
	}
	program, err := types.Check(mods)
	if err != nil {
		return err
	}
	// Entry declarations shadowing a prelude name may have been qualified.
	for name := range program.Laws {
		if program.Owners[name] == file.Package && program.ModuleNames[name] == law.Name {
			return laws.ConfirmGroundCounterexample(program, name, input, actual, rhs)
		}
	}
	return fmt.Errorf("missing checked invariant %s", law.Name)
}
