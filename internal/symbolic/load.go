package symbolic

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// The proof subject includes the selected claim and transition restriction,
// not discovery choices. Keep the unqualified modules for independent checks;
// only the private, resolved copy in Program is suitable for lowering.
func load(ctx context.Context, req Request) (*Model, error) {
	if req.Target == "" {
		return nil, fmt.Errorf("%w: missing symbolic target", ErrUnsupported)
	}
	return loadModel(ctx, req)
}

// LoadTransitions checks the same isolated source profile without requiring
// an invariant. No placeholder safety predicate participates in discovery.
func LoadTransitions(ctx context.Context, files map[string][]byte, tool, allowed string) (*Model, error) {
	return loadModel(ctx, Request{Files: files, Tool: tool, Allowed: allowed})
}

func loadModel(ctx context.Context, req Request) (*Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(req.Files) == 0 {
		return nil, errors.New("no .gt files in symbolic model")
	}
	names := make([]string, 0, len(req.Files))
	for name := range req.Files {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || filepath.Ext(name) != ".gt" || strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("invalid model file name %q", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	files := make([]*ast.File, 0, len(names))
	parts := []string{"go4t-symbolic-v1", req.Tool, req.Target, req.Allowed}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		src := string(req.Files[name])
		f, err := parser.Parse(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		f.Name = name
		if len(files) != 0 && f.Package != files[0].Package {
			return nil, fmt.Errorf("%s: expected package %s, found %s", name, files[0].Package, f.Package)
		}
		if err := isolatedFile(f); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrUnsupported, name, err)
		}
		files = append(files, f)
		parts = append(parts, name, src)
	}
	mods, err := modules.LoadStandalone(files[0])
	if err != nil {
		return nil, err
	}
	mods[len(mods)-1].Files = files
	program, err := types.Check(mods)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		if laws.IsFuelFailure(failures[0]) {
			return nil, cut(failures[0].Error())
		}
		return nil, fmt.Errorf("original law failed: %w", failures[0])
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m := &Model{Modules: mods, Program: program, Package: files[0].Package,
		ProofFile: names[len(names)-1] + ".proof.gt", Target: req.Target, Allowed: req.Allowed,
		Enums: make(map[string][]string), Subject: contract.Fingerprint(parts...)}
	l := lowerer{Model: m, ctx: ctx, remaining: lowerBudget, tags: make(map[string]*Expr), sizes: make(map[*Expr]int)}
	functions, err := l.resolve(req.Predicates)
	if err != nil {
		var d *types.Error
		if errors.As(err, &d) && laws.IsFuelFailure(d) {
			return nil, cut(err.Error())
		}
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if err := l.lower(functions, req.Predicates); err != nil {
		return nil, err
	}
	return m, nil
}

// Even nested auto can invoke the scalar SMT fallback. Reject it before the
// first law check, including on recheck of a solver-assisted discovery.
func isolatedFile(f *ast.File) error {
	if len(f.Imports) != 0 {
		return fmt.Errorf("imports %q", f.Imports[0].Path)
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Extern != nil {
				return fmt.Errorf("extern %s", d.Name)
			}
		case *ast.ProofDecl:
			var err error
			ast.Walk(d.Body, func(n ast.Node) {
				switch n.(type) {
				case *ast.TAuto:
					err = fmt.Errorf("auto is not solver-free in proof of %s", d.Name)
				case *ast.TSample:
					err = fmt.Errorf("sample is not a proof of %s", d.Name)
				}
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Enter by source spelling (including names shadowing the prelude); compare
// types and check all transitive dependencies by their resolved identities.
func (l *lowerer) resolve(hints []string) (map[string]*types.FuncInfo, error) {
	p := l.Program
	owner := l.Modules[len(l.Modules)-1].Path
	data := make(map[string]*types.DataType)
	for id, d := range p.DataTypes {
		if p.Owners[id] == owner {
			data[p.ModuleNames[id]] = d
		}
	}
	state := data["State"]
	if state == nil || len(state.TParams) != 0 || len(state.Ctors) != 1 || len(state.Ctors[0].FieldNames) == 0 {
		return nil, errors.New("expected State to be a nonempty monomorphic record")
	}
	if !l.enum(data["Event"]) {
		return nil, errors.New("expected a nonempty monomorphic Event enum of nullary constructors")
	}
	l.Events = l.Enums["Event"]
	ctor := state.Ctors[0]
	l.Constructor = p.ModuleNames[ctor.Name]
	for i, field := range ctor.FieldNames {
		var typ string
		switch t := types.Unalias(ctor.Fields[i]); t {
		case types.Bool:
			typ = "Bool"
		case types.Int:
			typ = "Int"
		default:
			con, ok := t.(*types.TCon)
			if !ok || !l.enum(p.DataTypes[con.Name]) {
				return nil, fmt.Errorf("expected Bool, Int or a nullary enum for State.%s", field)
			}
			typ = p.ModuleNames[con.Name]
		}
		l.Fields = append(l.Fields, Field{Name: field, Type: typ})
	}
	functions := make(map[string]*types.FuncInfo)
	for id, f := range p.Funcs {
		if p.Owners[id] == owner {
			functions[p.ModuleNames[id]] = f
		}
	}
	matches := func(t types.Type, want string) bool {
		t = types.Unalias(t)
		if want == "Bool" {
			return t == types.Bool
		}
		con, ok := t.(*types.TCon)
		return ok && con.Name == data[want].Name
	}
	type role struct {
		name   string
		arity  int
		result string
	}
	roles := []role{{"initial", 0, "State"}, {"step", 2, "State"}}
	if l.Target != "" {
		roles = append(roles, role{l.Target, 1, "Bool"})
	}
	if l.Allowed != "" {
		roles = append(roles, role{l.Allowed, 2, "Bool"})
	}
	for _, hint := range hints {
		roles = append(roles, role{hint, 1, "Bool"})
	}
	params := []string{"State", "Event"}
	roots := make([]string, 0, len(roles))
	seen := make(map[string]bool)
	for _, r := range roles {
		if seen[r.name] {
			return nil, fmt.Errorf("duplicate symbolic function %q", r.name)
		}
		seen[r.name] = true
		f := functions[r.name]
		if f == nil || strings.HasPrefix(r.name, "_") || f.Constant != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return nil, fmt.Errorf("expected public monomorphic function %q in the model package", r.name)
		}
		sig, want := f.Scheme.Type, params[:r.arity]
		if !slices.EqualFunc(sig.Params, want, matches) || !matches(sig.Ret, r.result) {
			return nil, fmt.Errorf("wrong signature: expected %s(%s) %s", r.name, strings.Join(want, ", "), r.result)
		}
		roots = append(roots, f.Name)
	}
	return functions, laws.CheckModelDependencies(p, roots)
}

func (l *lowerer) enum(d *types.DataType) bool {
	if d == nil || len(d.TParams) != 0 || len(d.Ctors) == 0 || l.Program.Owners[d.Name] != l.Package {
		return false
	}
	name := l.Program.ModuleNames[d.Name]
	if l.Enums[name] != nil {
		return true
	}
	labels := make([]string, len(d.Ctors))
	for i, c := range d.Ctors {
		if len(c.Fields) != 0 || c.FieldNames != nil {
			return false
		}
		labels[i] = l.Program.ModuleNames[c.Name]
		l.tags[c.Name] = l.literal(name, int64(i))
	}
	l.Enums[name] = labels
	return true
}
