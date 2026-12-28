package nativebind

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/reoring/go4t/internal/native"
)

// Bind resolves the raw projections and final result in the selected Go
// package. The reference and its scopes are shared, read-only snapshots.
func Bind(p *native.Plan) error {
	if p == nil || p.Ref == nil || p.Ref.Package == nil || p.Ref.Input == nil || p.Ref.Output == nil || len(p.Stages) == 0 {
		return fmt.Errorf("native binding requires a typed reference and a stage")
	}
	b, err := newBinder(p)
	if err != nil {
		return err
	}
	p.Comparisons, p.Unused, p.ProbeImports = nil, nil, nil
	for i := range p.Stages {
		s := &p.Stages[i]
		if len(s.Facts) == 0 {
			s.Facts = make([]native.Expr, len(s.Axes))
		}
		if len(s.Facts) != len(s.Axes) {
			return fmt.Errorf("stage %s: expected one binding per axis", s.Alias)
		}
		for j, axis := range s.Axes {
			fact := &s.Facts[j]
			if fact.From {
				if i == 0 || p.Stages[i-1].Result != "Bool" || fact.Text != "" {
					return fmt.Errorf("fact %s.%s: expected only an upstream Bool result", s.Alias, axis)
				}
				continue
			}
			if err := b.fact(axis, fact); err != nil {
				return fmt.Errorf("fact %s.%s at %s: %w", s.Alias, axis, fact.Pos, err)
			}
		}
	}
	if err := b.yields(&p.Stages[len(p.Stages)-1]); err != nil {
		return err
	}
	if st, ok := p.Ref.Input.Underlying().(*types.Struct); ok {
		for i := range st.NumFields() {
			path := "x." + st.Field(i).Name()
			if !b.used[path] {
				p.Unused = append(p.Unused, path)
			}
		}
	} else if !b.used["x"] {
		p.Unused = []string{"x"}
	}
	// Observations affect domain coverage, never the candidate's dependencies.
	return b.projections()
}

type binder struct {
	plan    *native.Plan
	used    map[string]bool
	aliases map[*types.Package]string
	imports map[string]string
	files   *token.FileSet
	info    types.Info
	checker *types.Checker
}

func newBinder(p *native.Plan) (*binder, error) {
	ref := p.Ref
	// A separate scope with the original package path gives go/types access
	// to private fields, but not to the reference function's local bindings.
	pkg := types.NewPackage(ref.Package.Path(), ref.Package.Name())
	scope := pkg.Scope()
	for _, name := range []string{"x", "bool", "string", "true", "false"} {
		if ref.Package.Scope().Lookup(name) != nil || ref.Imports[name] != nil {
			return nil, fmt.Errorf("native binding: shadowed name %q", name)
		}
	}
	scope.Insert(types.NewVar(token.NoPos, pkg, "x", ref.Input))
	for _, name := range ref.Package.Scope().Names() {
		obj := ref.Package.Scope().Lookup(name)
		switch obj.(type) {
		case *types.TypeName, *types.Const:
			scope.Insert(obj)
		}
	}
	b := &binder{
		plan: p, used: make(map[string]bool), aliases: make(map[*types.Package]string),
		files: token.NewFileSet(),
		info: types.Info{
			Types:      make(map[ast.Expr]types.TypeAndValue),
			Uses:       make(map[*ast.Ident]types.Object),
			Selections: make(map[*ast.SelectorExpr]*types.Selection),
		},
	}
	for name, dep := range ref.Imports {
		if name == "_" {
			continue
		}
		if !token.IsIdentifier(name) || ref.Package.Scope().Lookup(name) != nil {
			return nil, fmt.Errorf("native binding: invalid or conflicting import name %q", name)
		}
		scope.Insert(types.NewPkgName(token.NoPos, pkg, name, dep))
		if a := b.aliases[dep]; a == "" || name < a {
			b.aliases[dep] = name
		}
	}
	p.Imports = make(map[string]string)
	b.imports = p.Imports
	var input, output ast.Expr
	if ref.Decl != nil && ref.Info != nil {
		input = ref.Decl.Type.Params.List[0].Type
		output = ref.Decl.Type.Results.List[0].Type
	}
	var err error
	if p.InputType, err = b.signatureType(ref.Input, input); err != nil {
		return nil, err
	}
	if p.OutputType, err = b.signatureType(ref.Output, output); err != nil {
		return nil, err
	}
	cfg := types.Config{IgnoreFuncBodies: true}
	if ref.IntBits != 0 {
		cfg.Sizes = &types.StdSizes{WordSize: int64(ref.IntBits / 8), MaxAlign: 8}
	}
	b.checker = types.NewChecker(&cfg, b.files, pkg, &b.info)
	return b, nil
}

// Go 1.22 can erase aliases from types.Type. In particular a local alias may
// be the only spelling for an external type imported in a different file.
func (b *binder) signatureType(t types.Type, syntax ast.Expr) (string, error) {
	ref := b.plan.Ref
	if syntax != nil && types.Identical(t, ref.Info.TypeOf(syntax)) {
		switch v := ast.Unparen(syntax).(type) {
		case *ast.Ident:
			return v.Name, nil
		case *ast.SelectorExpr:
			if id, ok := v.X.(*ast.Ident); ok {
				if pkg, ok := ref.Info.Uses[id].(*types.PkgName); ok && ref.Imports[id.Name] == pkg.Imported() {
					return b.useImport(pkg.Imported()) + "." + v.Sel.Name, nil
				}
			}
		}
	}
	var err error
	name := types.TypeString(t, func(dep *types.Package) string {
		if dep == ref.Package {
			return ""
		}
		if b.aliases[dep] == "" {
			err = fmt.Errorf("native binding: no import for signature package %q in the reference file", dep.Path())
			return ""
		}
		return b.useImport(dep)
	})
	return name, err
}

func (b *binder) useImport(dep *types.Package) string {
	alias := b.aliases[dep]
	b.imports[alias] = dep.Path()
	return alias
}
