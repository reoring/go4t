package synth

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
)

// Keep the source paths separate from the ordinary statements: the latter
// are the contract for Emit, but not the oracle for the expansion itself.
type ruleExpansion struct {
	source *parser.RulesDecl
	nodes  int
}

func expandRules(file *ast.File) (*ruleExpansion, error) {
	for i, decl := range file.Decls {
		group, ok := decl.(*parser.RulesDecl)
		if !ok {
			continue
		}
		r := &ruleExpansion{source: group}
		// Preflight the entire expansion before allocating any paths. As in
		// Emit, charge every printed occurrence, not just shared pointers.
		charge := func(ast.Node) { r.nodes++ }
		for j := range group.Rows {
			row := &group.Rows[j]
			r.nodes += 4 // declaration, call, callee and argument
			ast.Walk(&group.Params[0], charge)
			ast.Walk(row.Guard, charge)
			ast.Walk(row.Result, charge)
			for w := row.When; w != nil; w = w.Parent {
				r.nodes++ // && joining the next clause
				ast.Walk(w.Guard, charge)
			}
			if r.nodes > maxNodes {
				return nil, analysisError(&ast.LawDecl{Pos: row.Pos, End: row.End}, "UNKNOWN: expanded rule node limit exceeded (%d) at %s", maxNodes, row.Name)
			}
		}
		decls := make([]ast.Decl, 0, len(file.Decls)-1+len(group.Rows))
		decls = append(decls, file.Decls[:i]...)
		for j := range group.Rows {
			decls = append(decls, expandRow(group, &group.Rows[j]))
		}
		file.Decls = append(decls, file.Decls[i+1:]...)
		return r, nil
	}
	return nil, nil
}

func expandRow(group *parser.RulesDecl, row *parser.RuleRow) *ast.LawDecl {
	param := group.Params[0]
	if t, ok := param.Type.(*ast.TypeName); ok {
		copy := *t
		param.Type = &copy
	}
	law := &ast.LawDecl{
		Pos: row.Pos, End: row.End, Name: row.Name, Params: []ast.Param{param},
		LHS: &ast.Call{
			ExprBase: ast.ExprBase{Pos: row.Pos, End: row.End},
			Fn:       &ast.Ident{ExprBase: ast.ExprBase{Pos: group.NamePos, End: group.NameEnd}, Name: group.Name},
			Args:     []ast.Expr{&ast.Ident{ExprBase: ast.ExprBase{Pos: param.Pos, End: param.End}, Name: param.Name}},
		},
		Requires: ruleTerm(row.Guard), RHS: ruleTerm(row.Result),
	}
	if row.When == nil {
		return law
	}
	// Build outermost first, retaining each clause exactly as written. The
	// composite precondition has the same shape as repeated requires clauses.
	depth := 0
	for w := row.When; w != nil; w = w.Parent {
		depth++
	}
	clauses := make([]ast.Expr, depth+1)
	clauses[depth] = law.Requires
	for w := row.When; w != nil; w = w.Parent {
		depth--
		clauses[depth] = ruleTerm(w.Guard)
	}
	law.RequiresClauses = clauses
	law.Requires = clauses[0]
	for _, next := range clauses[1:] {
		law.Requires = &ast.Binary{ExprBase: ast.ExprBase{Pos: law.Requires.GetPos(), End: next.GetEnd()}, Op: "&&", L: law.Requires, R: next}
	}
	return law
}

// Do not alias source guards or results into the expanded contract. In
// particular, changing a field on an expanded clause must not also change
// the independent applicability check. Other syntax is rejected by equation.
func ruleTerm(e ast.Expr) ast.Expr {
	switch x := e.(type) {
	case *ast.Ident:
		y := *x
		return &y
	case *ast.BoolLit:
		y := *x
		return &y
	case *ast.Field:
		y := *x
		y.X = ruleTerm(x.X)
		return &y
	case *ast.Unary:
		y := *x
		y.X = ruleTerm(x.X)
		return &y
	case *ast.Binary:
		y := *x
		y.L, y.R = ruleTerm(x.L), ruleTerm(x.R)
		return &y
	}
	return e
}
