package laws

import (
	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/types"
)

// premiseFields recognizes the entire requires of a single monomorphic binder.
// A failed match, even after some pins, leaves the ordinary search unchanged.
// These are candidate hints only: searchCandidates still checks the real guard.
func (e *evaluator) premiseFields(law lawGoal) []*candidateGenerator {
	param := law.Params[0]
	con, args := typeHead(param.Type)
	if con == nil || len(args) != 0 {
		return nil
	}
	data := e.p.DataTypes[con.Name]
	if data == nil || len(data.Ctors) != 1 {
		return nil
	}
	ctor := data.Ctors[0]
	if len(ctor.FieldNames) == 0 {
		return nil
	}
	for _, typ := range ctor.Fields {
		if types.Unalias(typ) != types.Bool {
			return nil
		}
	}

	pins := make([]*candidateGenerator, len(ctor.Fields))
	yes := &candidateGenerator{edges: 1, atoms: []*term{boolean(true)}}
	no := &candidateGenerator{edges: 1, atoms: []*term{boolean(false)}}
	binder := func(expr ast.Expr, name string) bool {
		id, ok := expr.(*ast.Ident)
		return ok && id.Name == name && types.AnnOf(id).Ref == types.RefLocal
	}
	var collect func(ast.Expr, string, bool) bool
	collect = func(expr ast.Expr, name string, helpers bool) bool {
		switch x := expr.(type) {
		case *ast.Binary:
			return x.Op == "&&" && collect(x.L, name, helpers) && collect(x.R, name, helpers)
		case *ast.Call:
			if !helpers || len(x.Args) != 1 || !binder(x.Args[0], name) {
				return false
			}
			fn, ok := x.Fn.(*ast.Ident)
			if !ok || types.AnnOf(fn).Ref != types.RefFunc || e.p.Owners[fn.Name] != e.p.Owners[law.Name] {
				return false
			}
			d := e.p.Funcs[fn.Name].Decl
			return len(d.TParams) == 0 && len(d.Params) == 1 && d.Body != nil && len(d.Body.Stmts) == 0 &&
				collect(d.Body.Result, d.Params[0].Name, false)
		}
		pin := yes
		if neg, ok := expr.(*ast.Unary); ok && neg.Op == "!" {
			expr, pin = neg.X, no
		}
		field, ok := expr.(*ast.Field)
		if !ok || !binder(field.X, name) {
			return false
		}
		i := types.AnnOf(field).FieldIndex
		if pins[i] != nil && pins[i] != pin {
			return false
		}
		pins[i] = pin
		return true
	}
	if !collect(law.Requires, param.Name, true) {
		return nil
	}
	return pins
}

// The first binding sets every free flag to false. Count only free flags in
// the edge prefix so a failed proof can still expose other satisfying inputs.
// Replace field slots, not the cached Bool generator shared by all flags.
func (g *candidateGenerator) pinFields(pins []*candidateGenerator) {
	record := g.choices[0]
	for i, pin := range pins {
		if pin != nil {
			record.fields[i] = pin
		}
	}
	record.edges = candidateProduct(record.fields)
	g.edges = record.edges
}
