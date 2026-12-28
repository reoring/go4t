package synth

import (
	"strings"

	"github.com/reoring/go4t/ast"
)

// A law and its assignment number reconstruct all bindings, including those
// absent from the call. No binding tuple needs to be copied per requirement.
type witness struct {
	law        *ast.LawDecl
	assignment int
}

func (a *analysis) solve() error {
	first := make([]witness, a.rows)
	a.Results = make([]string, a.rows)
	conflict := a.rows
	var other witness
	var disagreement string
	for i := range a.equations {
		eq := &a.equations[i]
	assignments:
		for n := range eq.count {
			for _, guard := range eq.guards {
				if (guard.param.value(n) == 1) != guard.want {
					continue assignments
				}
			}
			row := 0
			for _, arg := range eq.args {
				row = row*arg.width + arg.value(n)
			}
			result := a.result[eq.result.value(n)]
			if first[row].law == nil {
				first[row] = witness{eq.law, n}
				a.Results[row] = result
			} else if row < conflict && a.Results[row] != result {
				// Keep the first disagreement in input order, regardless of
				// where in the file that row becomes inconsistent.
				conflict, other, disagreement = row, witness{eq.law, n}, result
			}
		}
	}
	if conflict != a.rows {
		w := first[conflict]
		call := a.Target.Name + a.tuple(a.Target.Params, conflict, false)
		return analysisError(w.law, "CONFLICT: law %s%s requires %s == %s; %s: law %s%s requires %s == %s; input %s",
			w.law.Name, a.tuple(w.law.Params, w.assignment, true), call, a.Results[conflict],
			other.law.Pos, other.law.Name, a.tuple(other.law.Params, other.assignment, true), call, disagreement,
			a.tuple(a.Target.Params, conflict, true))
	}
	for row, w := range first {
		if w.law == nil {
			if len(a.result) > 1 {
				return analysisError(a.Target, "UNDERSPECIFIED: %s%s admits both %s and %s; input %s",
					a.Target.Name, a.tuple(a.Target.Params, row, false), a.result[0], a.result[1],
					a.tuple(a.Target.Params, row, true))
			}
			a.Results[row] = a.result[0]
		}
	}
	return nil
}

func (a *analysis) tuple(params []ast.Param, n int, named bool) string {
	values := make([]string, len(params))
	for i := len(params) - 1; i >= 0; i-- {
		domain := a.Domains[params[i].Type.(*ast.TypeName).Name]
		values[i] = domain[n%len(domain)]
		n /= len(domain)
		if named {
			values[i] = params[i].Name + " = " + values[i]
		}
	}
	return "(" + strings.Join(values, ", ") + ")"
}
