package synth

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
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
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return fmt.Errorf("UNKNOWN: loading emitted source: %w", err)
	}
	program, err := types.Check(mods)
	if err != nil {
		return rules.checkedError(original, file, fmt.Errorf("UNKNOWN: type checking emitted source: %w", err))
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return rules.checkedError(original, file, fmt.Errorf("UNKNOWN: checking emitted proofs: %w", failures[0]))
	}
	return nil
}

// Compare in declaration order, consuming exactly one new checked proof for
// every formerly implicit one. Check imports before any module resolution.
func checkStatements(original, file *ast.File) error {
	if file.Package != original.Package || len(file.Imports) != 0 {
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
		if i == len(original.Decls) || !sameStatement(original.Decls[i], decl) {
			return fmt.Errorf("%s: changed or unexpected declaration", decl.GetPos())
		}
		i++
	}
	if i != len(original.Decls) || len(missing) != 0 {
		return fmt.Errorf("missing declaration or proof")
	}
	return nil
}

// Compare the fragment's syntax directly, not through the same formatter that
// produced the candidate. Only the function body and source spans can differ.
func sameStatement(want, got ast.Decl) bool {
	switch w := want.(type) {
	case *ast.TypeDecl:
		g, ok := got.(*ast.TypeDecl)
		return ok && w.Name == g.Name && len(g.TParams) == 0 && w.Shorthand == g.Shorthand &&
			slices.Equal(w.Deriving, g.Deriving) && slices.EqualFunc(w.Ctors, g.Ctors, func(a, b ast.Ctor) bool {
			return a.Name == b.Name && slices.Equal(a.FieldNames, b.FieldNames) &&
				slices.EqualFunc(a.Fields, b.Fields, sameType)
		})
	case *ast.FuncDecl:
		g, ok := got.(*ast.FuncDecl)
		return ok && w.Name == g.Name && len(g.TParams) == 0 && g.Body != nil && g.Extern == nil &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameType(w.Ret, g.Ret)
	case *ast.LawDecl:
		g, ok := got.(*ast.LawDecl)
		return ok && w.Name == g.Name && len(g.TParams) == 0 && !g.Predicate &&
			slices.EqualFunc(w.Params, g.Params, sameParameter) && sameTerm(w.Requires, g.Requires) &&
			slices.EqualFunc(w.RequiresClauses, g.RequiresClauses, sameTerm) &&
			sameTerm(w.LHS, g.LHS) && sameTerm(w.RHS, g.RHS)
	case *ast.ProofDecl:
		// Authored tactics can use the full language. Compare their canonical
		// spelling as standalone proofs, then check them in the actual file.
		g, ok := got.(*ast.ProofDecl)
		return ok && w.Inline == g.Inline && bytes.Equal(proofSource(w), proofSource(g))
	}
	return false
}

func proofSource(proof *ast.ProofDecl) []byte {
	decl := *proof
	decl.Inline = false
	return format.File(&ast.File{Package: "proofs", Decls: []ast.Decl{&decl}})
}

func sameParameter(want, got ast.Param) bool {
	return want.Name == got.Name && sameType(want.Type, got.Type)
}

func sameType(want, got ast.Type) bool {
	g, ok := got.(*ast.TypeName)
	return ok && len(g.Args) == 0 && want.(*ast.TypeName).Name == g.Name
}

func sameTerm(want, got ast.Expr) bool {
	switch w := want.(type) {
	case nil:
		return got == nil
	case *ast.Ident:
		g, ok := got.(*ast.Ident)
		return ok && w.Name == g.Name
	case *ast.Field:
		g, ok := got.(*ast.Field)
		return ok && w.Index == g.Index && w.Name == g.Name && sameTerm(w.X, g.X)
	case *ast.BoolLit:
		g, ok := got.(*ast.BoolLit)
		return ok && w.Value == g.Value
	case *ast.Unary:
		g, ok := got.(*ast.Unary)
		return ok && w.Op == g.Op && sameTerm(w.X, g.X)
	case *ast.Binary:
		g, ok := got.(*ast.Binary)
		return ok && w.Op == g.Op && sameTerm(w.L, g.L) && sameTerm(w.R, g.R)
	case *ast.Call:
		g, ok := got.(*ast.Call)
		return ok && g.Pipe == nil && sameTerm(w.Fn, g.Fn) && slices.EqualFunc(w.Args, g.Args, sameTerm)
	}
	return false
}
