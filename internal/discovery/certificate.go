package discovery

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/symbolic"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	v "github.com/reoring/go4t/verify/discovery"
)

// Validate the sparse representation before using any of its indices in a
// draft, measurement or guard. A zero increment is legal, a zero flow is not.
func validateLaw(schema v.Schema, l v.Law) error {
	if len(l.Terms) == 0 {
		return errors.New("empty discovery observation")
	}
	last := -1
	for _, term := range l.Terms {
		if term.Field <= last || term.Field >= len(schema.Fields) || schema.Fields[term.Field].Type != "Int" || term.Coefficient == 0 {
			return errors.New("expected nonzero terms in strictly increasing Int field order")
		}
		last = term.Field
	}
	if (l.Kind == v.Guarded) != (len(l.Guard) != 0) {
		return errors.New("only guarded laws require a nonempty guard")
	}
	last = -1
	for _, g := range l.Guard {
		if g.Field <= last || g.Field >= len(schema.Fields) {
			return errors.New("expected guard literals in strictly increasing field order")
		}
		typ := schema.Fields[g.Field].Type
		n := len(schema.Enums[typ])
		if typ == "Bool" {
			n = 2
		}
		if typ == "Int" || g.Value < 0 || g.Value >= int64(n) {
			return errors.New("expected a Bool or enum guard ordinal")
		}
		last = g.Field
	}
	if l.Kind != v.Balance && len(l.Flow) != 0 {
		return errors.New("unexpected event flow on a non-balance law")
	}
	switch l.Kind {
	case v.Conservation, v.Affine, v.Guarded:
	case v.Modular:
		// The bit for 2^63 is represented by the smallest signed Int.
		c := uint64(l.Terms[0].Coefficient)
		if len(l.Terms) != 1 || c <= 1 || c&(c-1) != 0 {
			return errors.New("expected one non-unit power of two for a modular law")
		}
	case v.Balance:
		if len(l.Flow) != len(schema.Events) || !slices.ContainsFunc(l.Flow, func(x int64) bool { return x != 0 }) {
			return errors.New("expected a nonzero flow over the entire event alphabet")
		}
	default:
		return errors.New("unknown discovery law kind")
	}
	return nil
}

// Recheck the supplied file, not a repaired or regenerated proof. TypeProof
// rejects imports and checks an isolated copy of the original modules. Only
// the declarations of that resolved copy are passed to the law checker.
func checkCertificate(ctx context.Context, m *symbolic.Model, claims []v.Law, source []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(claims) == 0 {
		return errors.New("empty discovery certificate")
	}
	s := v.Schema{Fields: make([]v.Field, len(m.Fields)), Enums: m.Enums, Events: m.Events}
	for i, f := range m.Fields {
		s.Fields[i] = v.Field(f)
	}
	for i, claim := range claims {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validateLaw(s, claim); err != nil {
			return fmt.Errorf("discovery claim %d: %w", i, err)
		}
	}
	_, p, err := m.TypeProof(ctx, source)
	if err != nil {
		return err
	}
	entry := p.Modules[len(p.Modules)-1]
	file := entry.Files[len(entry.Files)-1]
	if file.Name != m.ProofFile || file.Package != m.Package || len(file.Imports) != 0 {
		return errors.New("unexpected discovery certificate file")
	}
	binding := certificateBinding{m, p, entry.Path}
	rest := file.Decls
	for i, claim := range claims {
		if err := ctx.Err(); err != nil {
			return err
		}
		want, err := parser.Parse(string(draft(m, claim, i)))
		if err != nil {
			return fmt.Errorf("parsing discovery claim %d: %w", i, err)
		}
		for j := 0; j < len(want.Decls); j += 2 {
			law, ok := want.Decls[j].(*ast.LawDecl)
			if !ok || len(rest) < 2 || !binding.obligation(law, rest[0], rest[1]) {
				return fmt.Errorf("discovery claim %d: unexpected statement or proof at obligation %d", i, j/2)
			}
			rest = rest[2:]
		}
	}
	if len(rest) != 0 {
		return errors.New("extra discovery certificate declarations")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// No auto or rewrite is admitted below, so no generated obligation can
	// use a sibling or a model law. A stuck proof is not a counterexample.
	failures := laws.CheckProgram(p)
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, failure := range failures {
		if laws.IsFuelFailure(failure) {
			return v.ErrLimit
		}
	}
	if len(failures) != 0 {
		return errUnproved
	}
	return nil
}

type certificateBinding struct {
	model   *symbolic.Model
	program *types.Program
	owner   string
}

// Use the canonical identity in both compilations. Names such as head and
// Some can legitimately denote user declarations rather than the prelude.
func (c certificateBinding) modelName(id, source string) bool {
	return c.program.Owners[id] == c.owner && c.program.ModuleNames[id] == source &&
		c.model.Program.Owners[id] == c.owner && c.model.Program.ModuleNames[id] == source
}

func (c certificateBinding) obligation(want *ast.LawDecl, statement, evidence ast.Decl) bool {
	law, ok := statement.(*ast.LawDecl)
	proof, explicit := evidence.(*ast.ProofDecl)
	if !ok || !explicit || !proof.Inline || proof.Implicit || law.Name != want.Name || proof.Name != law.Name ||
		law.Predicate != want.Predicate || len(law.TParams) != 0 || len(law.Params) != len(want.Params) || len(law.RequiresClauses) != 0 {
		return false
	}
	info := c.program.Laws[law.Name]
	if c.program.Owners[law.Name] != c.owner || info == nil || info.Decl != law || info.Proof == nil ||
		info.Proof != c.program.Proofs[law.Name] || info.Proof.Decl != proof || info.Proof.Law != info {
		return false
	}
	for i, param := range law.Params {
		t, ok := param.Type.(*ast.TypeName)
		expected, named := want.Params[i].Type.(*ast.TypeName)
		if !ok || !named || len(t.Args) != 0 || !c.modelName(t.Name, expected.Name) || param.Name != want.Params[i].Name {
			return false
		}
	}
	return c.expr(law.Requires, want.Requires) && c.expr(law.LHS, want.LHS) && c.expr(law.RHS, want.RHS) && c.tactic(proof.Body)
}

// Compare the checked expression with the independently parsed draft. Ignore
// positions and grouping parentheses, not operators, binders or match arms.
func (c certificateBinding) expr(got, want ast.Expr) bool {
	switch y := want.(type) {
	case nil:
		return got == nil
	case *ast.IntLit:
		x, ok := got.(*ast.IntLit)
		return ok && x.Value == y.Value
	case *ast.BoolLit:
		x, ok := got.(*ast.BoolLit)
		return ok && x.Value == y.Value
	case *ast.Ident:
		x, ok := got.(*ast.Ident)
		if !ok || x.Placeholder {
			return false
		}
		a := types.AnnOf(x)
		return a.Ref == types.RefLocal && x.Name == y.Name ||
			a.Ref == types.RefCtor && a.Ctor != nil && len(a.Ctor.Fields) == 0 && c.modelName(x.Name, y.Name)
	case *ast.Call:
		x, ok := got.(*ast.Call)
		if !ok || x.Pipe != nil {
			return false
		}
		fn, named := x.Fn.(*ast.Ident)
		expected, known := y.Fn.(*ast.Ident)
		return named && known && !fn.Placeholder && types.AnnOf(fn).Ref == types.RefFunc &&
			c.model.Program.Funcs[fn.Name] != nil && c.modelName(fn.Name, expected.Name) && slices.EqualFunc(x.Args, y.Args, c.expr)
	case *ast.Field:
		x, ok := got.(*ast.Field)
		if !ok || x.Name != y.Name || x.Index != y.Index {
			return false
		}
		a := types.AnnOf(x)
		return a.Ctor != nil && c.modelName(a.Ctor.Name, c.model.Constructor) && a.FieldIndex >= 0 &&
			a.FieldIndex < len(c.model.Fields) && c.model.Fields[a.FieldIndex].Name == y.Name && c.expr(x.X, y.X)
	case *ast.Unary:
		x, ok := got.(*ast.Unary)
		return ok && x.Op == y.Op && c.expr(x.X, y.X)
	case *ast.Binary:
		x, ok := got.(*ast.Binary)
		return ok && x.Op == y.Op && c.expr(x.L, y.L) && c.expr(x.R, y.R)
	case *ast.If:
		x, ok := got.(*ast.If)
		return ok && c.expr(x.Cond, y.Cond) && c.expr(x.Then, y.Then) && c.expr(x.Else, y.Else)
	case *ast.BlockExpr:
		x, ok := got.(*ast.BlockExpr)
		return ok && x.Block != nil && y.Block != nil && len(x.Block.Stmts) == 0 && c.expr(x.Block.Result, y.Block.Result)
	case *ast.Match:
		x, ok := got.(*ast.Match)
		if !ok || x.SourceArms != nil || len(x.Arms) != len(y.Arms) || !c.expr(x.Scrut, y.Scrut) {
			return false
		}
		for i, arm := range x.Arms {
			if arm.Guard != nil || !c.expr(arm.Body, y.Arms[i].Body) {
				return false
			}
			switch expected := y.Arms[i].Pat.(type) {
			case *ast.PWild:
				if _, ok := arm.Pat.(*ast.PWild); !ok {
					return false
				}
			case *ast.PCtor:
				pat, ok := arm.Pat.(*ast.PCtor)
				if !ok || len(pat.Args) != 0 || !c.modelName(pat.Name, expected.Name) {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	return false
}

// Bare match enumerates constructors in the kernel. Explicit splits may use
// local variables, projections and scalar tests, but never helper calls,
// induction, rewrites, sample or search, even inside a nested branch.
func (c certificateBinding) tactic(body ast.Tactic) bool {
	valid := body != nil
	ast.Walk(body, func(node ast.Node) {
		if !valid {
			return
		}
		switch n := node.(type) {
		case *ast.TRefl, *ast.TAbsurd, *ast.TIf, *ast.TacticArm,
			*ast.IntLit, *ast.BoolLit, *ast.Unary, *ast.Binary, *ast.Field,
			*ast.PCtor, *ast.PRecord, *ast.PLit, *ast.PVar, *ast.PWild, *ast.POr:
		case *ast.TMatch:
			valid = !n.Induction && n.Bare == (len(n.Arms) == 0)
		case *ast.Ident:
			ref := types.AnnOf(n).Ref
			valid = !n.Placeholder && (ref == types.RefLocal || ref == types.RefCtor && c.modelName(n.Name, n.DisplayName()))
		default:
			valid = false
		}
	})
	return valid
}
