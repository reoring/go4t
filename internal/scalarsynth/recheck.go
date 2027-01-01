package scalarsynth

import (
	"bytes"
	"context"
	"unicode"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/verify/smt"
)

// Recheck verifies one saved implementation against a checked request. It
// neither selects a body nor attempts to repair a failed check. A nil spec
// denotes absence; an empty file is not an omitted specification.
func Recheck(ctx context.Context, input *synth.Input, depth int, source, ir, spec []byte) ([]Obligation, error) {
	r, err := scalarRequest(ctx, input, depth)
	if err != nil {
		return nil, err
	}
	c := r.definitions
	e, err := c.savedBody(source, depth)
	if err != nil {
		return nil, err
	}
	var checks []Obligation
	value := term(e)
	switch q := c.checkDefinition(value, &checks); q.Status {
	case smt.UNSAT:
	case smt.SAT:
		return nil, failure("definition", "INVALID", "saved body of %s violates its definition", c.name)
	default:
		return nil, failure("definition", "UNKNOWN", "checking %s: %s", c.name, q.Reason)
	}
	if !r.chooseAny {
		switch q := c.checkUniqueness(value, &checks); q.Status {
		case smt.UNSAT:
		case smt.SAT:
			return nil, failure("uniqueness", "INVALID", "definition of %s permits another result", c.name)
		default:
			return nil, failure("uniqueness", "UNKNOWN", "checking %s: %s", c.name, q.Reason)
		}
	}
	derived, err := deriveSpec(c, r.chooseAny, &checks)
	if err != nil {
		return nil, err
	}
	if (spec == nil) != (derived == nil) || !bytes.Equal(spec, derived) {
		return nil, failure("spec", "INVALID", "missing, unexpected or changed derived spec for %s", c.name)
	}
	// Certification checks the ordinary program, including authored scripts,
	// with the original independent requirements isolated. Require those exact
	// bytes, rather than loading any declarations supplied alongside the body.
	certified, err := certify(r, e, &checks)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(source, certified) {
		return nil, failure("source", "INVALID", "statement preservation: saved source for %s differs from the certified program or proofs", c.name)
	}
	if err := verifyIR(c, source, ir, &checks); err != nil {
		return nil, err
	}
	return checks, nil
}

func (c contract) savedBody(source []byte, depth int) (*expr, error) {
	// In the canonical program the target is first and only its closing
	// brace is at column one. Do not parse an untrusted proof suffix. Bound
	// syntax before recursive descent, independently of identifier lengths:
	// fewer than 2^(MaxDepth+1) tree nodes, each well under 64 separators
	// and punctuation marks including indentation.
	end := bytes.Index(source, []byte("\n}"))
	if end < 0 {
		return nil, failure("source", "INVALID", "missing canonical function body for %s", c.name)
	}
	decl := string(source[:end+2])
	budget := 64 << (MaxDepth + 1)
	for _, r := range decl {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			budget--
			if budget < 0 {
				return nil, failure("source", "BOUNDED", "oversized scalar declaration for %s", c.name)
			}
		}
	}
	file, err := parser.Parse(decl)
	if err != nil {
		return nil, failure("source", "INVALID", "parsing %s: %w", c.name, err)
	}
	if file.Package != c.pkg || len(file.Imports) != 0 || len(file.Decls) != 1 || !synth.SameStatement(c.target, file.Decls[0]) {
		return nil, failure("source", "INVALID", "expected the original signature and a single expression for %s", c.name)
	}
	fn := file.Decls[0].(*ast.FuncDecl)
	return language(c).readTree(fn.Body.Result, c.args, depth)
}

// Recognize the grammar's existing leaves and tests by syntax. The saved ifs
// determine the entire tree; neither branch order nor ties are normalized.
func (g grammar) readTree(x ast.Expr, args []string, left int) (*expr, error) {
	branch, ok := x.(*ast.If)
	if !ok {
		if leaf := readAtom(g.leaves, x, args); leaf != nil {
			return leaf, nil
		}
		return nil, failure("source", "UNSUPPORTED", "%s: expected a scalar leaf", x.GetPos())
	}
	if left == 0 {
		return nil, failure("source", "BOUNDED", "%s: saved body exceeds declared depth", branch.Pos)
	}
	guard := readAtom(g.guards, branch.Cond, args)
	yes, thenBlock := branch.Then.(*ast.BlockExpr)
	no, elseBlock := branch.Else.(*ast.BlockExpr)
	if guard == nil || !thenBlock || !elseBlock || len(yes.Block.Stmts) != 0 || len(no.Block.Stmts) != 0 {
		return nil, failure("source", "UNSUPPORTED", "%s: expected a scalar comparison and two single-expression arms", branch.Pos)
	}
	a, err := g.readTree(yes.Block.Result, args, left-1)
	if err != nil {
		return nil, err
	}
	b, err := g.readTree(no.Block.Result, args, left-1)
	if err != nil {
		return nil, err
	}
	return &expr{Op: "ite", Type: a.Type, A: guard, B: a, C: b}, nil
}

func readAtom(atoms []*expr, x ast.Expr, args []string) *expr {
	for _, e := range atoms {
		if matchesAtom(e, x, args) {
			return e
		}
	}
	return nil
}

func matchesAtom(e *expr, x ast.Expr, args []string) bool {
	switch v := x.(type) {
	case *ast.Ident:
		return e.Op == "field" && v.Name == args[e.N]
	case *ast.IntLit:
		return e.Op == "const" && e.Type == "Int" && v.Value == e.N
	case *ast.BoolLit:
		return e.Op == "const" && e.Type == "Bool" && v.Value == (e.N != 0)
	case *ast.Binary:
		return v.Op == e.Op && matchesAtom(e.A, v.L, args) && matchesAtom(e.B, v.R, args)
	}
	return false
}
