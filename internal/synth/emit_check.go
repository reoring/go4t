package synth

import (
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// checkCandidate deliberately has no access to the finite domains or rows.
// A bad decision must fail a proof, and a bad statement must not change what
// the checker is asked to prove. Never check a tree different from the output.
func checkCandidate(original *ast.File, source []byte, rules *ruleExpansion) error {
	file, err := parser.Parse(string(source))
	if err != nil {
		return fmt.Errorf("UNKNOWN: parsing emitted source: %w", err)
	}
	if err := checkStatements(original, file); err != nil {
		return fmt.Errorf("UNKNOWN: statement preservation: %w", err)
	}
	program, err := typeCheckCandidate(file)
	if err != nil {
		return rules.checkedError(original, file, err)
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return rules.checkedError(original, file, fmt.Errorf("UNKNOWN: checking emitted proofs: %w", failures[0]))
	}
	return nil
}

func typeCheckCandidate(file *ast.File) (*types.Program, error) {
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return nil, fmt.Errorf("UNKNOWN: loading emitted source: %w", err)
	}
	program, err := types.Check(mods)
	if err != nil {
		return nil, fmt.Errorf("UNKNOWN: type checking emitted source: %w", err)
	}
	return program, nil
}

// Called only for the first, defining-only candidate. The checker positions
// failures on the emitted syntax, not on the (possibly grouped) input rows.
func generatedFuelFailure(err error, source []byte, original *ast.File) bool {
	var diagnostic *types.Error
	if !errors.As(err, &diagnostic) || !laws.IsFuelFailure(diagnostic) {
		return false
	}
	file, parseErr := parser.Parse(string(source))
	if parseErr != nil || diagnostic.File != file.Name {
		return false
	}
	for _, decl := range file.Decls {
		proof, ok := decl.(*ast.ProofDecl)
		if ok && proof.Inline && !before(diagnostic.Pos, proof.Pos) && before(diagnostic.Pos, proof.End) {
			return missingProofs(original)[proof.Name]
		}
	}
	return false
}

// Compare in declaration order, consuming exactly one new checked proof for
// every formerly implicit one. Check imports before any module resolution.
func checkStatements(original, file *ast.File) error {
	if file.Package != original.Package || len(original.Imports) != 0 || len(file.Imports) != 0 {
		return fmt.Errorf("package or imports changed")
	}
	missing := missingProofs(original)
	i := 0
	for _, decl := range file.Decls {
		if proof, ok := decl.(*ast.ProofDecl); ok {
			if _, sampled := proof.Body.(*ast.TSample); sampled {
				return fmt.Errorf("%s: sample is not a proof of %s", proof.Pos, proof.Name)
			}
			if missing[proof.Name] {
				delete(missing, proof.Name)
				continue
			}
		}
		if i == len(original.Decls) || !SameStatement(original.Decls[i], decl) {
			return fmt.Errorf("%s: changed or unexpected declaration", decl.GetPos())
		}
		i++
	}
	if i != len(original.Decls) || len(missing) != 0 {
		return fmt.Errorf("missing declaration or proof")
	}
	return nil
}

// SameStatement compares syntax directly, not through the same formatter that
// produced the candidate. Only the unresolved target acquires a body; once
// frozen, its entire block must survive reassembly.
func SameStatement(want, got ast.Decl) bool {
	switch w := want.(type) {
	case *ast.TypeDecl:
		g, ok := got.(*ast.TypeDecl)
		return ok && w.Name == g.Name && len(w.TParams) == 0 && len(g.TParams) == 0 && w.Shorthand == g.Shorthand &&
			slices.Equal(w.Deriving, g.Deriving) && slices.EqualFunc(w.Ctors, g.Ctors, func(a, b ast.Ctor) bool {
			return a.Name == b.Name && slices.Equal(a.FieldNames, b.FieldNames) &&
				slices.EqualFunc(a.Fields, b.Fields, sameType)
		})
	case *ast.FuncDecl:
		g, ok := got.(*ast.FuncDecl)
		return ok && w.Name == g.Name && len(w.TParams) == 0 && len(g.TParams) == 0 &&
			w.Extern == nil && g.Extern == nil && g.Body != nil &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameType(w.Ret, g.Ret) &&
			(w.Body == nil && len(g.Body.Stmts) == 0 || w.Body != nil && sameBlock(w.Body, g.Body))
	case *ast.LawDecl:
		g, ok := got.(*ast.LawDecl)
		return ok && w.Name == g.Name && len(w.TParams) == 0 && len(g.TParams) == 0 && w.Predicate == g.Predicate &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameTerm(w.Requires, g.Requires) &&
			slices.EqualFunc(w.RequiresClauses, g.RequiresClauses, sameTerm) &&
			sameTerm(w.LHS, g.LHS) && sameTerm(w.RHS, g.RHS)
	case *ast.ProofDecl:
		g, ok := got.(*ast.ProofDecl)
		return ok && w.Name == g.Name && w.Inline == g.Inline && !w.Implicit && !g.Implicit &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameTactic(w.Body, g.Body)
	}
	return false
}
