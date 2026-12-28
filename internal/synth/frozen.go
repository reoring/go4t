package synth

import (
	"fmt"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
)

// The defining program has already passed checkCandidate. Compare against its
// actual bytes, not the unresolved input or a freshly generated decision.
func checkFrozen(frozen, final []byte, obligations map[string]bool) error {
	base, err := parser.Parse(string(frozen))
	if err != nil {
		return fmt.Errorf("UNKNOWN: parsing frozen program: %w", err)
	}
	file, err := parser.Parse(string(final))
	if err != nil {
		return fmt.Errorf("UNKNOWN: parsing emitted source: %w", err)
	}
	if file.Package != base.Package || len(base.Imports) != 0 || len(file.Imports) != 0 {
		return fmt.Errorf("UNKNOWN: frozen package or imports changed")
	}
	i := 0
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.LawDecl:
			if obligations[d.Name] {
				continue
			}
		case *ast.ProofDecl:
			// Check all proofs, including nested branches and self-rewrites.
			// No defining or independent proof may assume an obligation.
			if err := checkProofDependencies(d, obligations); err != nil {
				return err
			}
			if obligations[d.Name] {
				continue
			}
		}
		if i == len(base.Decls) || !sameStatement(base.Decls[i], decl) {
			return fmt.Errorf("%s: UNKNOWN: changed or unexpected frozen declaration", decl.GetPos())
		}
		i++
	}
	if i != len(base.Decls) {
		return fmt.Errorf("UNKNOWN: missing frozen declaration at %s", base.Decls[i].GetPos())
	}
	if len(obligations) == 0 {
		return nil
	}

	// A single compilation suffices: CheckIndependent omits every claim from
	// auto's lemma pool. The checker keys laws by canonical name, which can
	// differ from source spelling even without imports (e.g. prelude names).
	program, err := typeCheckCandidate(file)
	if err != nil {
		return err
	}
	independent := make(map[string]bool, len(obligations))
	for name, info := range program.Laws {
		if program.Owners[name] != file.Package || !obligations[program.ModuleNames[name]] {
			continue
		}
		if info.Proof.Decl.Implicit {
			return fmt.Errorf("%s: UNKNOWN: missing proof for obligation %s", info.Decl.Pos, program.ModuleNames[name])
		}
		independent[name] = true
	}
	if len(independent) != len(obligations) {
		return fmt.Errorf("UNKNOWN: missing obligation declaration")
	}
	if failures := laws.CheckIndependent(program, independent); len(failures) != 0 {
		return fmt.Errorf("UNKNOWN: checking independent proofs: %w", failures[0])
	}
	return nil
}

func checkProofDependencies(proof *ast.ProofDecl, obligations map[string]bool) error {
	var err error
	ast.Walk(proof.Body, func(n ast.Node) {
		if err != nil {
			return
		}
		switch t := n.(type) {
		case *ast.TRewrite:
			if obligations[t.Law.Name] {
				err = fmt.Errorf("%s: UNKNOWN: proof %s cannot rewrite obligation %s", t.Pos, proof.Name, t.Law.Name)
			}
		case *ast.TSample:
			err = fmt.Errorf("%s: UNKNOWN: sample is not a proof of %s", t.Pos, proof.Name)
		}
	})
	return err
}
