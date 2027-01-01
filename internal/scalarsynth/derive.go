package scalarsynth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/verify/smt"
)

// A pointwise law gives one clause directly. With symmetry it also gives
// the same clause at the other input order, with the same result.
type specProjection struct {
	source *fact
	swap   *fact // nil for the direct clause
}

func (p specProjection) clause(params []ast.Param) parser.SpecClause {
	bind := func(x ast.Expr) ast.Expr {
		switch v := x.(type) {
		case *ast.Call:
			return &ast.Ident{Name: "result"}
		case *ast.Ident:
			i := slices.Index(p.source.order, v.Name)
			if p.swap != nil {
				i = 1 - i
			}
			return &ast.Ident{Name: params[i].Name}
		}
		return x
	}
	law := p.source.law
	predicate := mapScalar(law.LHS, bind)
	if !law.Predicate {
		predicate = &ast.Binary{Op: "==", L: predicate, R: mapScalar(law.RHS, bind)}
	}
	return parser.SpecClause{Guard: mapScalar(law.Requires, bind), Predicate: predicate}
}

func specProjections(c contract) ([]specProjection, error) {
	var swap *fact
	if c.swap {
		for i := range c.facts {
			if c.facts[i].order == nil {
				swap = &c.facts[i]
				break
			}
		}
	}
	var kept strings.Builder
	projections := make([]specProjection, 0, len(c.facts))
	for i := range c.facts {
		f := &c.facts[i]
		if f.order == nil {
			continue
		}
		if swap == nil {
			projections = append(projections, specProjection{source: f})
			continue
		}
		// Try at most two projections per law. In particular, don't emit
		// selectivity a second time with its disjuncts reversed. Test only
		// the clauses already kept, never the symmetry we want to eliminate.
		for _, permute := range []*fact{nil, swap} {
			relation := f.relation
			if permute != nil {
				relation = "(let ((x0 x1) (x1 x0)) " + relation + ")"
			}
			if kept.Len() != 0 {
				condition := "(let ((y x2)) (and " + kept.String() + "(not " + relation + ")))"
				switch q := query(c, 1, condition); q.Status {
				case smt.UNSAT:
					continue
				case smt.SAT:
				default:
					return nil, failure("spec", "UNKNOWN", "projecting %s: %s", f.law.Name, q.Reason)
				}
			}
			projections = append(projections, specProjection{source: f, swap: permute})
			kept.WriteString(relation)
			kept.WriteByte(' ')
		}
	}
	return projections, nil
}

func formatSpec(c contract, chooseAny bool, projections []specProjection) []byte {
	spec := &parser.SpecDecl{FuncDecl: *c.target, Clauses: make([]parser.SpecClause, len(projections))}
	if i := slices.Index(c.args, "result"); i >= 0 {
		name := "arg"
		for name == c.name || slices.Contains(c.args, name) {
			name += "X"
		}
		spec.Params = slices.Clone(spec.Params)
		spec.Params[i].Name = name
	}
	for i, p := range projections {
		spec.Clauses[i] = p.clause(spec.Params)
	}
	// A zero package position tells format.File to omit a spec's header.
	file := &ast.File{Package: c.pkg, PackagePos: ast.Pos{Line: 1, Col: 1}}
	if chooseAny {
		file.Decls = append(file.Decls, &parser.AnyDecl{FuncDecl: &spec.FuncDecl})
	}
	file.Decls = append(file.Decls, spec)
	return format.File(file)
}

// Compare arbitrary functions, not just the chosen body. On a two-input
// orbit even a pointwise spec must agree on the diagonal; only a relational
// premise is allowed to assert equality away from it.
func (c contract) specConstraint(relation string, requireSwap bool) string {
	if !c.swap {
		return fmt.Sprintf("(let ((y x%d)) %s)", len(c.args), relation)
	}
	if requireSwap {
		return "(and " + diagonal + " " + symmetric + " " + bothOrders(relation) + ")"
	}
	return "(and " + diagonal + " " + bothOrders(relation) + ")"
}

func specProofError(subject string, q smt.Result) error {
	if q.Status == smt.SAT {
		return failure("spec", "INVALID", "cannot establish %s", subject)
	}
	return failure("spec", "UNKNOWN", "%s: %s", subject, q.Reason)
}

func deriveSpec(c contract, chooseAny bool, checks *[]Obligation) ([]byte, error) {
	if c.name == "result" {
		return nil, nil // the target itself cannot be renamed to escape the local binder
	}
	projections, err := specProjections(c)
	if err != nil || len(projections) == 0 {
		return nil, err
	}
	src := formatSpec(c, chooseAny, projections)
	file, err := parser.ParseSynth(string(src))
	if err != nil {
		return nil, failure("spec", "INVALID", "parsing derived spec: %w", err)
	}
	in, err := synth.CheckInput(file)
	if err != nil {
		return nil, failure("spec", "INVALID", "checking derived spec: %w", err)
	}
	r, err := lowerInput(c.ctx, in)
	if err != nil {
		return nil, err
	}
	d := r.definitions
	if d.pkg != c.pkg || d.name != c.name || len(d.args) != len(c.args) || d.result != c.result || r.chooseAny != chooseAny {
		return nil, failure("spec", "INVALID", "derived spec changed the signature or selection policy")
	}
	if d.swap || len(d.facts) != len(projections) || len(r.invariants) != 0 || len(r.proofs) != 0 {
		return nil, failure("spec", "INVALID", "expected only the projected clauses")
	}

	outputs := 1
	if c.swap {
		outputs = 2
	}
	pending := *checks
	prove := func(kind, subject, from, to string, names ...string) smt.Result {
		return c.refute(&pending, kind, subject, outputs, "(and "+from+" (not "+to+"))", names...)
	}
	laws, spec := c.specConstraint(c.law, c.swap), c.specConstraint(d.law, false)
	if q := prove("spec-to-laws", c.name, spec, laws); q.Status != smt.UNSAT {
		if c.swap && q.Status == smt.SAT {
			return nil, nil // independent pointwise choices can still violate symmetry
		}
		return nil, specProofError("spec-to-laws", q)
	}
	if q := prove("laws-to-spec", c.name, laws, spec); q.Status != smt.UNSAT {
		return nil, specProofError("laws-to-spec", q)
	}

	// The formatter starts each clause on its own line. Use the reparsed
	// span as its label and the reparsed relation as its actual conclusion.
	lines := strings.Split(file.Source, "\n")
	for i, p := range projections {
		clause := in.Conditions[i].Clause
		subject := strings.TrimSpace(strings.Join(lines[clause.Pos.Line-1:clause.End.Line], "\n"))
		names := []string{p.source.law.Name}
		if p.swap != nil {
			names = []string{p.swap.law.Name, p.source.law.Name}
		}
		from := c.specConstraint(p.source.relation, p.swap != nil)
		to := c.specConstraint(d.facts[i].relation, false)
		if q := prove("clause", subject, from, to, names...); q.Status != smt.UNSAT {
			return nil, specProofError(subject, q)
		}
	}
	*checks = pending
	return src, nil
}
