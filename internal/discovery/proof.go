package discovery

import (
	"context"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
	v "github.com/reoring/go4t/verify/discovery"
)

// One attempt covers the entire file, including both obligations of a guard.
// Only the unqualified proof bodies are editable. Each emitted spelling goes
// back through the ordinary type checker and prover against the original model.
func plans(ctx context.Context, m *symbolic.Model, l v.Law, index int, w *v.Work) ([]plan, error) {
	if err := w.Proof(ctx); err != nil {
		return nil, err
	}
	source := draft(m, l, index)
	file, p, err := m.TypeProof(ctx, source)
	if err != nil {
		return nil, err
	}
	failures, err := proofCheck(ctx, p)
	if err != nil {
		return nil, err
	}
	var steps []*ast.ProofDecl
	for _, decl := range file.Decls {
		proof, ok := decl.(*ast.ProofDecl)
		if !ok {
			continue
		}
		if len(proof.Params) == 0 {
			// A closed base has no state or event on which to split.
			for _, failure := range failures {
				if failure.File == file.Name && failure.Pos == proof.Body.GetPos() {
					return nil, nil
				}
			}
			continue
		}
		steps = append(steps, proof)
	}

	var checked []plan
	if len(failures) == 0 {
		// Each bare match in the draft elaborates to one case per event.
		checked = append(checked, plan{source, cost{len(steps) * len(m.Events), len(source)}})
		if w.Proofs == w.Limits.Proofs {
			return checked, nil
		}
	}
	if err := w.Proof(ctx); err != nil {
		return nil, err
	}
	// The same search provides an explicit alternative to a successful
	// shorthand proof and refines stuck events using the actual normal forms.
	field := prefix(m) + "Field"
	branches := 0
	for _, proof := range steps {
		body, _, failure := laws.SuggestSymbolicProof(ctx, p, proof.Name, field)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if failure != nil {
			if laws.IsFuelFailure(failure) && len(checked) == 0 {
				return nil, v.ErrLimit
			}
			return checked, nil
		}
		proof.Body = body
		// Count emitted cases, not abandoned projection/record search paths.
		ast.Walk(body, func(n ast.Node) {
			if split, ok := n.(*ast.TMatch); ok {
				branches += len(split.Arms)
			}
		})
	}

	recheck := func() error {
		text := format.File(file)
		_, actual, err := m.TypeProof(ctx, text)
		if err != nil {
			return err
		}
		failures, err := proofCheck(ctx, actual)
		if err != nil {
			if err == v.ErrLimit && len(checked) != 0 {
				return nil
			}
			return err
		}
		if len(failures) == 0 {
			checked = append(checked, plan{text, cost{branches, len(text)}})
		}
		return nil
	}
	if err := recheck(); err != nil {
		return nil, err
	}
	if len(failures) != 0 && len(checked) != 0 && w.Proofs < w.Limits.Proofs {
		// The event-only draft got stuck. Keep the new split topology but
		// also try the native shorthand for its innermost exhaustive matches.
		if err := w.Proof(ctx); err != nil {
			return nil, err
		}
		for _, proof := range steps {
			ast.Walk(proof.Body, proofCompact)
		}
		if err := recheck(); err != nil {
			return nil, err
		}
	}
	return checked, nil
}

func proofCheck(ctx context.Context, p *types.Program) ([]*types.Error, error) {
	failures := laws.CheckProgram(p)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, failure := range failures {
		if laws.IsFuelFailure(failure) {
			return nil, v.ErrLimit
		}
	}
	return failures, nil
}

// SuggestSymbolicProof emits one arm per constructor. Bare match checks the
// same cases, selecting absurd for contradictions and refl everywhere else.
func proofCompact(n ast.Node) {
	split, ok := n.(*ast.TMatch)
	if !ok {
		return
	}
	for _, arm := range split.Arms {
		switch arm.Body.(type) {
		case *ast.TRefl, *ast.TAbsurd:
		default:
			return
		}
	}
	split.Bare, split.Arms = true, nil
}
