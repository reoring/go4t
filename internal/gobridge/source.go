// Package gobridge adapts a Go function to the value ABI used by finite checks.
package gobridge

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrUnsupported identifies shapes outside the value bridge. An existing
// reflection adapter may still handle them (for example, sealed sums).
var ErrUnsupported = errors.New("unsupported Go reference signature")

// Source returns an extra file for the active, non-test files of one package.
// Only the selected function's signature and reachable local types are needed;
// no dependencies are loaded and the original function is called unchanged.
func Source(files map[string][]byte, name string) ([]byte, error) {
	g, err := inspect(files, name)
	if err != nil {
		return nil, err
	}
	fn := g.fn
	if fn.Type.TypeParams != nil || fn.Type.Results.NumFields() != 1 {
		return nil, fmt.Errorf("%w: expected a non-generic function with one result", ErrUnsupported)
	}
	fmt.Fprintf(&g.code, "package %s\n\n", g.pkg)
	return g.reference(fn)
}

// Direct exposes a function with an existing mirror ABI. A sealed sum can
// use the original package's constructors only if all its structs exist.
func Direct(files map[string][]byte, name string) ([]byte, map[string]bool, error) {
	g, err := inspect(files, name)
	if err != nil {
		return nil, nil, err
	}
	structs := make(map[string]bool)
	for name, spec := range g.decls {
		if _, ok := spec.Type.(*ast.StructType); ok {
			structs[name] = true
		}
	}
	return []byte(fmt.Sprintf("package %s\nvar Go4tReference = %s\n", g.pkg, name)), structs, nil
}

func inspect(files map[string][]byte, name string) (*generator, error) {
	g := &generator{
		used:     make(map[string]bool),
		decls:    make(map[string]*ast.TypeSpec),
		resolved: make(map[string]*shape),
	}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	set := token.NewFileSet()
	var pkg string
	var fn *ast.FuncDecl
	for _, path := range paths {
		file, err := parser.ParseFile(set, path, files[path], parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if pkg != "" && pkg != file.Name.Name {
			return nil, fmt.Errorf("mixed Go packages %s and %s", pkg, file.Name)
		}
		pkg = file.Name.Name
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil || d.Name.Name == "init" || d.Name.Name == "_" {
					continue
				}
				g.used[d.Name.Name] = true
				if d.Name.Name == name {
					if fn != nil {
						return nil, fmt.Errorf("duplicate Go function %s", name)
					}
					fn = d
				}
			case *ast.GenDecl:
				g.reserve(d)
			}
		}
	}
	if fn == nil {
		return nil, fmt.Errorf("no package-level Go function %s", name)
	}
	if g.used["Go4tReference"] {
		return nil, fmt.Errorf("Go4tReference already declared in package %s", pkg)
	}
	g.pkg, g.fn = pkg, fn
	return g, nil
}

type generator struct {
	pkg      string
	fn       *ast.FuncDecl
	used     map[string]bool
	decls    map[string]*ast.TypeSpec
	resolved map[string]*shape
	next     int
	code     strings.Builder
}

func (g *generator) reserve(decl *ast.GenDecl) {
	for _, spec := range decl.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			g.used[s.Name.Name] = true
			g.decls[s.Name.Name] = s
		case *ast.ValueSpec:
			for _, v := range s.Names {
				g.used[v.Name] = true
			}
		case *ast.ImportSpec:
			if s.Name != nil {
				g.used[s.Name.Name] = true
			}
		}
	}
}

func (g *generator) fresh(kind string) string {
	for {
		g.next++
		name := "go4t" + kind + strconv.Itoa(g.next)
		if !g.used[name] {
			return name
		}
	}
}

type shape struct {
	local, mirror string
	fields        []field // nil for scalars
	in, out       string  // record converters, emitted only when needed
}

type field struct {
	local, mirror string
	typ           *shape
}

func (g *generator) resolve(expr ast.Expr) (*shape, error) {
	expr = ast.Unparen(expr)
	if st, ok := expr.(*ast.StructType); ok {
		var local strings.Builder
		if err := format.Node(&local, token.NewFileSet(), st); err != nil {
			return nil, err
		}
		return g.record(local.String(), st)
	}
	id, ok := expr.(*ast.Ident)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, types.ExprString(expr))
	}
	name := id.Name
	if s, seen := g.resolved[name]; seen {
		if s == nil {
			return nil, fmt.Errorf("%w: recursive type %s", ErrUnsupported, name)
		}
		return s, nil
	}
	g.resolved[name] = nil
	var s *shape
	if d := g.decls[name]; d != nil {
		if d.TypeParams != nil {
			return nil, fmt.Errorf("%w: generic type %s", ErrUnsupported, name)
		}
		if st, ok := ast.Unparen(d.Type).(*ast.StructType); ok {
			var err error
			s, err = g.record(name, st)
			if err != nil {
				return nil, err
			}
		} else {
			base, err := g.resolve(d.Type)
			if err != nil {
				return nil, err
			}
			s = &shape{local: name, mirror: base.mirror, fields: base.fields}
		}
	} else {
		mirror := name
		switch name {
		case "bool", "int64", "string":
		case "int":
			sizes := types.SizesFor("gc", build.Default.GOARCH)
			if sizes == nil || sizes.Sizeof(types.Typ[types.Int]) != 8 {
				return nil, fmt.Errorf("%w: int requires a 64-bit target", ErrUnsupported)
			}
			// Refuse narrowing even if the driver is later built for a
			// different architecture from the one selected here.
			g.code.WriteString("const _ int = 1 << 62\n")
			mirror = "int64"
		default:
			return nil, fmt.Errorf("%w: %s", ErrUnsupported, name)
		}
		if g.used[mirror] {
			return nil, fmt.Errorf("%w: shadowed predeclared %s", ErrUnsupported, mirror)
		}
		s = &shape{local: name, mirror: mirror}
	}
	g.resolved[name] = s
	return s, nil
}

func (g *generator) record(local string, st *ast.StructType) (*shape, error) {
	s := &shape{local: local, mirror: g.fresh("Record"), fields: make([]field, 0, st.Fields.NumFields())}
	seen := make(map[string]bool)
	for _, f := range st.Fields.List {
		t, err := g.resolve(f.Type)
		if err != nil {
			return nil, err
		}
		names := f.Names
		if len(names) == 0 { // embedded local value, not its promoted fields
			names = []*ast.Ident{f.Type.(*ast.Ident)}
		}
		for _, id := range names {
			r, size := utf8.DecodeRuneInString(id.Name)
			name := string(unicode.ToUpper(r)) + id.Name[size:]
			if !token.IsExported(name) || seen[name] {
				return nil, fmt.Errorf("%w: no unique exported field for %s.%s", ErrUnsupported, local, id)
			}
			seen[name] = true
			s.fields = append(s.fields, field{id.Name, name, t})
		}
	}
	fmt.Fprintf(&g.code, "type %s struct {\n", s.mirror)
	for _, f := range s.fields {
		fmt.Fprintf(&g.code, "%s %s\n", f.mirror, f.typ.mirror)
	}
	g.code.WriteString("}\n")
	return s, nil
}

// One helper per reachable record and direction keeps source size linear even
// when several fields share the same nested type. The call is evaluated once,
// including when the result is an empty record.
func (g *generator) convert(s *shape, x string, input bool) string {
	if s.local == s.mirror {
		return x
	}
	from, to, helper := s.local, s.mirror, &s.out
	if input {
		from, to, helper = to, from, &s.in
	}
	if s.fields == nil {
		return to + "(" + x + ")"
	}
	if *helper == "" {
		*helper = g.fresh("Convert")
		v := g.fresh("Value")
		var fields strings.Builder
		for _, f := range s.fields {
			src, dst := f.local, f.mirror
			if input {
				src, dst = dst, src
			}
			fmt.Fprintf(&fields, "%s: %s,\n", dst, g.convert(f.typ, v+"."+src, input))
		}
		fmt.Fprintf(&g.code, "func %s(%s %s) %s { return %s{\n%s} }\n", *helper, v, from, to, to, fields.String())
	}
	return *helper + "(" + x + ")"
}

func (g *generator) reference(fn *ast.FuncDecl) ([]byte, error) {
	result, err := g.resolve(fn.Type.Results.List[0].Type)
	if err != nil {
		return nil, err
	}
	direct := result.local == result.mirror
	inputs := make([]*shape, 0, fn.Type.Params.NumFields())
	for _, p := range fn.Type.Params.List {
		t, err := g.resolve(p.Type)
		if err != nil {
			return nil, err
		}
		direct = direct && t.local == t.mirror
		for range max(1, len(p.Names)) {
			inputs = append(inputs, t)
		}
	}
	if direct {
		fmt.Fprintf(&g.code, "var Go4tReference = %s\n", fn.Name)
		return []byte(g.code.String()), nil
	}
	params, args := make([]string, len(inputs)), make([]string, len(inputs))
	for i, t := range inputs {
		v := g.fresh("Arg")
		params[i] = v + " " + t.mirror
		args[i] = g.convert(t, v, true)
	}
	call := fn.Name.Name + "(" + strings.Join(args, ", ") + ")"
	out := g.convert(result, call, false)
	fmt.Fprintf(&g.code, "func Go4tReference(%s) %s { return %s }\n", strings.Join(params, ", "), result.mirror, out)
	return format.Source([]byte(g.code.String()))
}
