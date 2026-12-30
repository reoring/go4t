package symbolic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Discovery may choose the region and suggest tactics, but neither is a
// checker result. Only check can attach the exact source to a Proof.
func certify(ctx context.Context, m *Model, region string) Proof {
	if err := ctx.Err(); err != nil {
		return proofError(region, err)
	}
	body, err := parser.ParseExpr(region, ast.Pos{Line: 1, Col: 1})
	if err != nil {
		return proofError(region, fmt.Errorf("parsing region: %w", err))
	}
	c := newCertificate(m)
	r, file, p := c.check(ctx, region, c.source(body))
	if r.Complete() || r.Base != "PROVED" {
		return r
	}
	// Splitting before reduction can also close a draft that exhausted fuel
	// on a wide open term. Edit only tactics, never statements or budgets.
	for i, status := range []*string{&r.Preservation, &r.Consequence} {
		if *status == "PROVED" {
			continue
		}
		proof := file.Decls[4+2*i].(*ast.ProofDecl)
		var tactic ast.Tactic
		var branches int
		var failure *types.Error
		if !c.booleanModel() {
			tactic, branches, failure = laws.SuggestSymbolicProof(ctx, p, proof.Name, c.field)
		} else {
			tactic, branches, failure = laws.SuggestInductiveProof(p, proof.Name, c.field)
		}
		if err := ctx.Err(); err != nil {
			return proofError(region, err)
		}
		if failure != nil {
			r.Branches += branches
			if *status != "BOUNDED" {
				*status, r.Reason = proofFailure(failure)
			}
			return r
		}
		proof.Body = tactic
	}
	r, _, _ = c.check(ctx, region, format.File(file))
	return r
}

// Rechecking never invokes the planner, even for a valid but stuck draft.
func recheckProof(ctx context.Context, m *Model, region string, source []byte) Proof {
	if err := ctx.Err(); err != nil {
		return proofError(region, err)
	}
	r, _, _ := newCertificate(m).check(ctx, region, source)
	return r
}

type certificate struct {
	m                           *Model
	region, state, event, field string
	names                       [3]string // base, preservation, consequence
}

// Reserve all generated names, including arbitrarily many pattern binders.
func proofPrefix(m *Model) string {
	prefix := "_sym"
	for canonical, source := range m.Program.ModuleNames {
		for strings.HasPrefix(canonical, prefix) || strings.HasPrefix(source, prefix) {
			prefix += "_"
		}
	}
	return prefix
}

func newCertificate(m *Model) certificate {
	prefix := proofPrefix(m)
	return certificate{
		m: m, region: prefix + "Region", state: prefix + "State", event: prefix + "Event", field: prefix + "Field",
		names: [3]string{prefix + "Base", prefix + "Step", prefix + "Goal"},
	}
}

func (c certificate) booleanModel() bool {
	return !slices.ContainsFunc(c.m.Fields, func(f Field) bool { return f.Type != "Bool" })
}

func (c certificate) source(body ast.Expr) []byte {
	// Rebind only state operands, never the function in a call: even a
	// target named s must remain callable in the reported expression s(s).
	ast.Walk(body, func(node ast.Node) {
		var operand ast.Expr
		switch n := node.(type) {
		case *ast.Field:
			operand = n.X
		case *ast.Call:
			if len(n.Args) == 1 {
				operand = n.Args[0]
			}
		}
		if id, ok := operand.(*ast.Ident); ok && id.Name == "s" {
			id.Name = c.state
		}
	})
	fn := &ast.FuncDecl{Name: c.region, Params: []ast.Param{{Name: c.state, Type: &ast.TypeName{Name: "State"}}},
		Ret: &ast.TypeName{Name: "Bool"}, Body: &ast.Block{Result: body}}
	b := bytes.NewBuffer(format.File(&ast.File{Package: c.m.Package, Decls: []ast.Decl{fn}}))
	fmt.Fprintf(b, "\nlaw %s() { %s(initial()) } proof { refl }\n\n", c.names[0], c.region)
	fmt.Fprintf(b, "law %s(%s State, %s Event)", c.names[1], c.state, c.event)
	// Keep the Boolean premise in the goal. Projection splits then
	// simplify both sides without substituting a wide record into an
	// earlier assumption. The certificate checker binds either form.
	if c.booleanModel() && c.m.Allowed == "" {
		fmt.Fprintf(b, " {\n  !%s(%s) || ", c.region, c.state)
	} else {
		fmt.Fprintf(b, " requires %s(%s)", c.region, c.state)
		if c.m.Allowed != "" {
			fmt.Fprintf(b, " requires %s(%s, %s)", c.m.Allowed, c.state, c.event)
		}
		b.WriteString(" {\n  ")
	}
	fmt.Fprintf(b, "%s(step(%s, %s))\n} proof {\n  match %s {\n", c.region, c.state, c.event, c.event)
	for _, event := range c.m.Events {
		fmt.Fprintf(b, "    %s => refl\n", event)
	}
	fmt.Fprintf(b, "  }\n}\n\nlaw %s(%s State) requires %s(%s) { %s(%s) } proof { refl }\n",
		c.names[2], c.state, c.region, c.state, c.m.Target, c.state)
	return b.Bytes()
}

// TypeProof checks a separate declaration file against this model. Callers
// must bind its claims and verify all laws before accepting the result.
func (m *Model) TypeProof(ctx context.Context, source []byte) (*ast.File, *types.Program, error) {
	return checkProofFile(ctx, m, source)
}

// Keep the original module list and its file backing arrays private. The
// qualifier in types.Check copies syntax, leaving file unqualified for edits.
func checkProofFile(ctx context.Context, m *Model, source []byte) (*ast.File, *types.Program, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	file, err := parser.Parse(string(source))
	if err != nil {
		return nil, nil, fmt.Errorf("parsing certificate: %w", err)
	}
	if file.Package != m.Package || len(file.Imports) != 0 {
		return nil, nil, fmt.Errorf("expected package %s without imports", m.Package)
	}
	file.Name = m.ProofFile
	mods := slices.Clone(m.Modules)
	entry := *mods[len(mods)-1]
	entry.Files = append(slices.Clip(entry.Files), file)
	mods[len(mods)-1] = &entry
	p, err := types.Check(mods)
	if err != nil {
		return nil, nil, fmt.Errorf("checking certificate types: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return file, p, nil
}

func (c certificate) check(ctx context.Context, region string, source []byte) (Proof, *ast.File, *types.Program) {
	file, p, err := checkProofFile(ctx, c.m, source)
	if err != nil {
		return proofError(region, err), nil, nil
	}
	branches, err := c.validate(p, region)
	if err != nil {
		return proofError(region, fmt.Errorf("invalid certificate: %w", err)), nil, nil
	}
	if err := ctx.Err(); err != nil {
		return proofError(region, err), nil, nil
	}
	r := Proof{Region: region, Branches: branches, Base: "PROVED", Preservation: "PROVED", Consequence: "PROVED"}
	independent := map[string]bool{c.names[0]: true, c.names[1]: true, c.names[2]: true}
	failures := laws.CheckIndependent(p, independent)
	if len(failures) == 0 && ctx.Err() == nil {
		failures = laws.CheckProgram(p)
	}
	if err := ctx.Err(); err != nil {
		return proofError(region, err), nil, nil
	}
	if len(failures) == 0 {
		r.Source = source
		return r, file, p
	}
	// Locate failures by source spans, not by a printed law name. Generated
	// proofs have no rewrite dependencies, so no sibling can be skipped.
	statuses := [...]*string{&r.Base, &r.Preservation, &r.Consequence}
	before := func(a, b ast.Pos) bool { return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col }
	for _, failure := range failures {
		status, reason := proofFailure(failure)
		if r.Reason == "" || status == "BOUNDED" {
			r.Reason = reason
		}
		found := false
		for i, name := range c.names {
			law := p.Laws[name]
			if failure.File == c.m.ProofFile && !before(failure.Pos, law.Decl.Pos) && before(failure.Pos, law.Proof.Decl.End) {
				*statuses[i], found = status, true
				break
			}
		}
		if !found {
			r.Base, r.Preservation, r.Consequence = status, status, status
			break
		}
	}
	return r, file, p
}

func proofError(region string, err error) Proof {
	status := "NOT_RUN"
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		status = "BOUNDED"
	}
	return Proof{Region: region, Base: status, Preservation: status, Consequence: status, Reason: err.Error()}
}

func proofFailure(d *types.Error) (string, string) {
	// Never turn diagnostic guesses or assignments into execution evidence.
	reason, _, _ := strings.Cut(d.Msg, "\n")
	if laws.IsFuelFailure(d) {
		return "BOUNDED", reason
	}
	return "UNKNOWN", reason
}
