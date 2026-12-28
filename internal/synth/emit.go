package synth

import (
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
)

// Emit returns an ordinary library only after checking the exact bytes the
// caller will publish. Keep the source tree intact as the independent contract.
func Emit(t *Table) ([]byte, error) {
	e := emitter{Table: t, remaining: maxNodes - 1} // the new function block
	if t.rules != nil {
		e.remaining -= t.rules.nodes
		if e.remaining < 1 {
			return nil, nodeLimit(t.Target)
		}
	}
	body, err := e.decision(t.Axes, t.Results)
	if err != nil {
		return nil, err
	}
	fn := *t.Target
	fn.Body = &ast.Block{Result: body}

	// Retain File.Source and the original spans for the formatter's comment
	// anchors. In particular the signature span includes the contextual synth.
	file := *t.File
	t.rules.anchorComments(&file)
	missing := missingProofs(t.File)
	file.Decls = make([]ast.Decl, 0, len(t.File.Decls)+len(missing))
	for _, decl := range t.File.Decls {
		if decl == t.Target {
			decl = &fn
		}
		file.Decls = append(file.Decls, decl)
		if law, ok := decl.(*ast.LawDecl); ok && missing[law.Name] {
			proof, err := e.proof(law, body)
			if err != nil {
				return nil, t.rules.explain(t.File, err, law)
			}
			file.Decls = append(file.Decls, proof)
		}
	}
	out := format.File(&file)
	if err := checkCandidate(t.File, out, t.rules); err != nil {
		return nil, err
	}
	return out, nil
}

// A separate proof may precede or follow its law.
func missingProofs(file *ast.File) map[string]bool {
	missing := make(map[string]bool)
	for _, decl := range file.Decls {
		if law, ok := decl.(*ast.LawDecl); ok {
			missing[law.Name] = true
		}
	}
	for _, decl := range file.Decls {
		if proof, ok := decl.(*ast.ProofDecl); ok {
			delete(missing, proof.Name)
		}
	}
	return missing
}

type emitter struct {
	*Table
	remaining int
	record    *ast.PCtor
	fields    map[string]proofField
}

func nodeLimit(n ast.Node) error {
	return fmt.Errorf("%s: UNKNOWN: generated node limit exceeded (%d)", n.GetPos(), maxNodes)
}

// Count the same nodes as ast.Walk, before allocating the arms. Expression
// and tactic matches each have a scrutinee, an arm and pattern per value,
// and (for Bool) a literal inside each pattern. Bodies are charged separately.
func (e *emitter) split(typ string) ([]string, int) {
	values := e.Domains[typ]
	nodes := 2 + 2*len(values) // domain width is bounded by Analyze
	if typ == "Bool" {
		nodes += len(values)
	}
	return values, nodes
}

func literal(value string) ast.Expr {
	if value == "false" || value == "true" {
		return &ast.BoolLit{Value: value == "true"}
	}
	return &ast.Ident{Name: value}
}

func pattern(value string) ast.Pattern {
	if value == "false" || value == "true" {
		return &ast.PLit{X: literal(value)}
	}
	return &ast.PCtor{Name: value}
}

// Each value of the next axis selects a contiguous suffix table. Equal
// slices give identical subtrees; discard that axis before constructing any
// children. This also keeps singleton axes off the recursion stack.
func (e *emitter) decision(axes []Axis, rows []string) (ast.Expr, error) {
	for i, axis := range axes {
		width := axis.Stride
		if slices.Equal(rows[width:], rows[:len(rows)-width]) {
			rows = rows[:width]
			continue
		}
		values, nodes := e.split(axis.Type)
		if axis.Field != "" {
			nodes++ // the projection in addition to its receiver
		}
		if nodes > e.remaining {
			return nil, nodeLimit(e.Target)
		}
		e.remaining -= nodes
		arms := make([]ast.Arm, len(values))
		for j, value := range values {
			body, err := e.decision(axes[i+1:], rows[j*width:(j+1)*width])
			if err != nil {
				return nil, err
			}
			arms[j] = ast.Arm{Pat: pattern(value), Body: body}
		}
		var scrut ast.Expr = &ast.Ident{Name: axis.Parameter}
		if axis.Field != "" {
			scrut = &ast.Field{X: scrut, Name: axis.Field, Index: -1}
		}
		return &ast.Match{Scrut: scrut, Arms: arms}, nil
	}
	if e.remaining == 0 {
		return nil, nodeLimit(e.Target)
	}
	e.remaining--
	return literal(rows[0]), nil
}

func (e *emitter) proof(law *ast.LawDecl, decision ast.Expr) (*ast.ProofDecl, error) {
	// requires already eliminates the contradictory case. Preserve the sign:
	// the proof must follow the corresponding arm, not split a decided Bool.
	pinned := make(map[string]bool)
	if err := guards(law.Requires, func(atom ast.Expr, want bool) error {
		switch x := atom.(type) {
		case *ast.Ident:
			pinned[x.Name] = want
		case *ast.Field:
			pinned[x.Name] = want
		default:
			return fmt.Errorf("%s: UNKNOWN: unsupported proof guard", atom.GetPos())
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// Inline proofs acquire the law's binders when reparsed. Charge these,
	// the proof declaration and the final refl even for a parameterless law.
	if len(law.Params)+2 > e.remaining {
		return nil, nodeLimit(law)
	}
	e.remaining -= 1 + len(law.Params)
	if len(e.Axes) != 0 && e.Axes[0].Field != "" {
		body, err := e.recordProof(law, decision, pinned)
		if err != nil {
			return nil, err
		}
		return &ast.ProofDecl{Name: law.Name, Inline: true, Body: body}, nil
	}
	var body ast.Tactic = &ast.TRefl{}
	size := 1
	rhs, _ := law.RHS.(*ast.Ident)
	for i := len(law.Params) - 1; i >= 0; i-- {
		p := law.Params[i]
		if _, fixed := pinned[p.Name]; fixed {
			continue
		}
		values, nodes := e.split(p.Type.(*ast.TypeName).Name)
		// The decision never inspects singleton axes. Only a singleton
		// variable on the right has to be refined to its sole constructor.
		if len(values) == 1 && (rhs == nil || rhs.Name != p.Name) {
			continue
		}
		// Share the suffix in memory, but budget every printed occurrence
		// before multiplying or allocating the next layer.
		if size > (e.remaining-nodes)/len(values) {
			return nil, nodeLimit(law)
		}
		size = nodes + size*len(values)
		arms := make([]ast.TacticArm, len(values))
		for j, value := range values {
			arms[j] = ast.TacticArm{Pat: pattern(value), Body: body}
		}
		body = &ast.TMatch{Var: &ast.Ident{Name: p.Name}, Arms: arms}
	}
	e.remaining -= size
	return &ast.ProofDecl{Name: law.Name, Inline: true, Body: body}, nil
}
