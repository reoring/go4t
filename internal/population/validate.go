package population

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/population"
)

// Check the exact bytes offered for publication, not a planner's annotated
// tree. Neither the canonical comparison below nor the finite roles prove
// the theorem: both checker passes must succeed on the full, frozen view.
func validate(s *System, selected []engine.Helper, source string) (Certificate, error) {
	var cert Certificate
	file, p, err := compile(s, source)
	if err != nil {
		return cert, fmt.Errorf("compiling population certificate: %w", err)
	}
	names, err := bindCertificate(s, selected, file, p)
	if err != nil {
		return cert, err
	}
	cert.Laws = names
	independent := make(map[string]bool, len(p.Laws))
	for name, law := range p.Laws {
		if _, sampled := law.Proof.Decl.Body.(*ast.TSample); sampled {
			return cert, fmt.Errorf("sample is not a population proof of %s", name)
		}
		independent[name] = true
	}
	// The checker orders explicit dependencies and rejects cycles, including
	// self-rewrites that do not structurally decrease. Disable all implicit
	// lemmas first, then also require the ordinary standalone check to pass.
	cert.Checks++
	failures := laws.CheckIndependent(p, independent)
	if len(failures) == 0 {
		cert.Checks++
		failures = laws.CheckProgram(p)
	}
	for _, d := range failures {
		if laws.IsFuelFailure(d) {
			return cert, fmt.Errorf("%w: %w", ErrBound, d)
		}
	}
	if len(failures) != 0 {
		return cert, failures[0]
	}
	cert.Source = []byte(source)
	return cert, nil
}

// Compare unqualified declarations, ignoring comments and the tactics chosen
// by the finite planner. Keep a slot for every inline proof; dropping entire
// declarations could move the boundary between the basis and the lifting.
func statementShape(file *ast.File, n int) []byte {
	decls := slices.Clone(file.Decls[:n])
	stub := &ast.ProofDecl{Inline: true, Body: &ast.TRefl{}}
	for i, d := range decls {
		if proof, ok := d.(*ast.ProofDecl); ok && proof.Inline {
			decls[i] = stub
		}
	}
	return format.File(&ast.File{Package: file.Package, Decls: decls})
}

func bindCertificate(s *System, selected []engine.Helper, file *ast.File, p *types.Program) ([]string, error) {
	want, err := parser.Parse(statements(s, selected))
	if err != nil {
		return nil, fmt.Errorf("parsing population statements: %w", err)
	}
	n := len(want.Decls)
	entry := p.Modules[len(p.Modules)-1]
	checked := entry.Files[len(entry.Files)-1]
	if checked.Name != s.ProofFile || len(file.Imports) != 0 || len(checked.Decls) != len(file.Decls) ||
		len(file.Decls) < n+2 || !bytes.Equal(statementShape(file, n), statementShape(want, n)) {
		return nil, fmt.Errorf("population certificate differs from the requested model, scheduler or role statements")
	}

	// The fixed prefix ends in finite laws. From the first law onward only
	// explicit inline law/proof pairs may contribute to the certificate.
	decls := checked.Decls
	i := 0
	for ; i < n; i++ {
		if _, ok := decls[i].(*ast.LawDecl); ok {
			break
		}
		if fn, ok := decls[i].(*ast.FuncDecl); ok && !modelCalls(s, p, entry.Path, fn) {
			return nil, fmt.Errorf("population function %s does not resolve to the frozen model", fn.Name)
		}
	}
	if (len(decls)-i)%2 != 0 {
		return nil, fmt.Errorf("expected population law/proof pairs")
	}
	names := make([]string, 0, (len(decls)-i)/2)
	generated := make(map[string]bool, cap(names))
	for ; i < len(decls); i += 2 {
		law, ok := decls[i].(*ast.LawDecl)
		proof, explicit := decls[i+1].(*ast.ProofDecl)
		if !ok || !explicit || !proof.Inline || proof.Implicit || law.Name != proof.Name || !strings.HasPrefix(law.Name, "_pop9") {
			return nil, fmt.Errorf("expected an explicit inline _pop9 law/proof pair at %s", decls[i].GetPos())
		}
		name := law.Name
		info := p.Laws[name]
		if p.Owners[name] != entry.Path || p.ModuleNames[name] != name || info == nil || info.Decl != law ||
			info.Proof != p.Proofs[name] || info.Proof.Decl != proof || info.Proof.Law != info {
			return nil, fmt.Errorf("unexpected population proof identity for %s", name)
		}
		generated[name] = true
		names = append(names, name)
	}
	if !safetyTheorem(p, entry.Path, p.Laws[names[len(names)-1]]) {
		return nil, fmt.Errorf("expected unconditional _pop9Safety over every shape and action history")
	}
	for _, name := range names {
		if err := closedProof(p, p.Laws[name], generated); err != nil {
			return nil, err
		}
	}
	return names, nil
}

// A source spelling such as head may legitimately hide a prelude function.
// Check the resolved identities, not just the spelling printed in the basis.
func modelCalls(s *System, p *types.Program, owner string, fn *ast.FuncDecl) bool {
	valid := p.Owners[fn.Name] == owner && p.ModuleNames[fn.Name] == fn.Name && p.Funcs[fn.Name].Decl == fn
	ast.Walk(fn, func(node ast.Node) {
		call, ok := node.(*ast.Call)
		if !ok || !valid {
			return
		}
		id, ok := call.Fn.(*ast.Ident)
		if !ok || id.Placeholder {
			valid = false
			return
		}
		ref := types.AnnOf(id).Ref
		if ref == types.RefCtor {
			return
		}
		valid = ref == types.RefFunc && p.Owners[id.Name] == owner && p.ModuleNames[id.Name] == id.DisplayName()
		if !strings.HasPrefix(id.Name, "_pop9") {
			valid = valid && s.Program.Funcs[id.Name] != nil && s.Program.Owners[id.Name] == owner && s.Program.ModuleNames[id.Name] == id.DisplayName()
		}
	})
	return valid
}

func closedProof(p *types.Program, info *types.LawInfo, generated map[string]bool) error {
	var err error
	checkBinder := func(name string) {
		if name == "List" || name == "Nil" || name == "Cons" ||
			(strings.HasPrefix(name, "Pop9") || strings.HasPrefix(name, "_pop9")) && p.ModuleNames[name] != "" {
			err = fmt.Errorf("population law %s shadows %s", info.Decl.Name, name)
		}
	}
	for _, param := range info.Decl.TParams {
		checkBinder(param.Name)
	}
	for _, param := range info.Decl.Params {
		checkBinder(param.Name)
	}
	visit := func(node ast.Node) {
		var binder string
		switch n := node.(type) {
		case *ast.Param:
			binder = n.Name
		case *ast.PVar:
			binder = n.Name
		case *ast.PAs:
			binder = n.Name
		case *ast.LetStmt:
			binder = n.Name
		case *ast.FuncDecl:
			binder = n.Name
		case *ast.TRewrite:
			if !generated[n.Law.Name] || types.AnnOf(n.Law).Ref != types.RefLaw {
				err = fmt.Errorf("population law %s rewrites non-certificate law %s", info.Decl.Name, n.Law.DisplayName())
			}
			return
		default:
			return
		}
		checkBinder(binder)
		for _, param := range info.Decl.Params {
			if param.Name == binder {
				err = fmt.Errorf("population law %s shadows parameter %s", info.Decl.Name, binder)
			}
		}
	}
	ast.Walk(info.Decl.Requires, visit)
	ast.Walk(info.Decl.LHS, visit)
	ast.Walk(info.Decl.RHS, visit)
	ast.Walk(info.Proof.Decl.Body, visit)
	return err
}

func safetyTheorem(p *types.Program, owner string, info *types.LawInfo) bool {
	law := info.Decl
	truth, ok := law.RHS.(*ast.BoolLit)
	if law.Name != "_pop9Safety" || !law.Predicate || !ok || !truth.Value || law.Requires != nil || len(law.TParams) != 0 ||
		len(law.Params) != 2 || law.Params[0].Name != "shape" || law.Params[1].Name != "todo" {
		return false
	}
	element := func(t types.Type) types.Type {
		app, ok := t.(*types.TApp)
		if !ok || len(app.Args) != 1 {
			return nil
		}
		list, ok := app.Fun.(*types.TCon)
		if !ok || list.Name != "List" || p.Owners[list.Name] != "std/list" {
			return nil
		}
		return app.Args[0]
	}
	worker, w := element(info.ParamTypes[0]).(*types.TAlias)
	action, a := element(info.ParamTypes[1]).(*types.TCon)
	if !w || worker.Name != "Pop9W" || p.Owners[worker.Name] != owner || !a || action.Name != "Pop9Action" || p.Owners[action.Name] != owner {
		return false
	}
	call := func(e ast.Expr, name string, arity int) ([]ast.Expr, bool) {
		c, ok := e.(*ast.Call)
		if !ok || c.Pipe != nil || len(c.Args) != arity {
			return nil, false
		}
		fn, ok := c.Fn.(*ast.Ident)
		return c.Args, ok && !fn.Placeholder && fn.Name == name && types.AnnOf(fn).Ref == types.RefFunc && p.Owners[name] == owner
	}
	local := func(e ast.Expr, name string) bool {
		id, ok := e.(*ast.Ident)
		return ok && !id.Placeholder && id.Name == name && types.AnnOf(id).Ref == types.RefLocal
	}
	history, ok := call(law.LHS, "_pop9History", 3)
	if !ok || !local(history[0], "todo") {
		return false
	}
	idle, ok := call(history[1], "_pop9Idle", 1)
	_, initial := call(history[2], "_pop9G0", 0)
	return ok && local(idle[0], "shape") && initial
}
