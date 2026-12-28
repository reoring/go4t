package synth

import (
	"strconv"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

// Names are unique and each record law has exactly one assignment per
// input. Compare the two sets one named row at a time, including absence,
// without storing a matrix or collapsing agreeing rows to a single result.
func (a *analysis) checkRules() error {
	g := a.rules.source
	expanded := make(map[string]*equation, len(g.Rows))
	for i := range a.equations {
		eq := &a.equations[i]
		if before(eq.law.Pos, g.Pos) || !before(eq.law.Pos, g.End) {
			continue // ordinary law
		}
		if expanded[eq.law.Name] != nil || eq.count != a.rows {
			return analysisError(eq.law, "UNKNOWN: invalid expansion of rule %s", eq.law.Name)
		}
		expanded[eq.law.Name] = eq
	}
	for i := range g.Rows {
		row := &g.Rows[i]
		eq := expanded[row.Name]
		if eq == nil || eq.law.Pos != row.Pos || eq.law.End != row.End || eq.law.Params[0].Name != g.Params[0].Name {
			law := expandRow(g, row)
			return a.rules.explain(a.File, analysisError(law, "UNKNOWN: missing or changed expansion of rule %s", row.Name), law)
		}
		for n := range a.rows {
			want := a.sourceResult(row, n)
			got := ""
			if eq.applies(n) {
				got = a.result[eq.result.value(n)]
			}
			if got != want {
				if want == "" {
					want = "not applicable"
				}
				if got == "" {
					got = "not applicable"
				}
				err := analysisError(eq.law, "UNKNOWN: rule applicability mismatch for %s; input %s: source %s, expanded %s", row.Name, a.tuple(a.Target.Params, n, true), want, got)
				return a.rules.explain(a.File, err, eq.law)
			}
		}
	}
	if len(expanded) != len(g.Rows) {
		return analysisError(g, "UNKNOWN: unexpected law in rules expansion")
	}
	return nil
}

// Interpret the parsed paths directly. Do not use the expansion, guards,
// requirement strides or operand resolution to decide what the author wrote.
// Empty is absence, not an outcome in any finite domain.
func (a *analysis) sourceResult(row *parser.RuleRow, n int) string {
	if !a.sourceGuard(row.Guard, n) {
		return ""
	}
	for w := row.When; w != nil; w = w.Parent {
		if !a.sourceGuard(w.Guard, n) {
			return ""
		}
	}
	switch result := row.Result.(type) {
	case *ast.BoolLit:
		return strconv.FormatBool(result.Value)
	case *ast.Ident:
		return result.Name
	case *ast.Field:
		return a.sourceField(result, n)
	}
	return "" // no supported literal or projection
}

func (a *analysis) sourceGuard(e ast.Expr, n int) bool {
	switch x := e.(type) {
	case *ast.Binary:
		return x.Op == "&&" && a.sourceGuard(x.L, n) && a.sourceGuard(x.R, n)
	case *ast.Unary:
		field, ok := x.X.(*ast.Field)
		return ok && x.Op == "!" && a.sourceField(field, n) == "false"
	case *ast.Field:
		return a.sourceField(x, n) == "true"
	}
	return false
}

func (a *analysis) sourceField(field *ast.Field, n int) string {
	id, direct := field.X.(*ast.Ident)
	i, found := a.input.index[field.Name]
	if !direct || id.Name != a.rules.source.Params[0].Name || !found || field.Index >= 0 {
		return ""
	}
	axis := a.Axes[i]
	values := a.Domains[axis.Type]
	return values[n/axis.Stride%len(values)]
}
