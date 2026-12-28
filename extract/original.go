package extract

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
)

// Original returns the reachable Go declarations of a pure decision. Unlike
// Functions it never translates expressions. This lets a verification driver
// compile the original without importing an application's unrelated clients.
// Resolve dependencies in the original type-checked package before pruning.
func (s *Package) Original(name string) (map[string][]byte, error) {
	decision, err := s.analyze([]string{name})
	if err != nil {
		return nil, err
	}
	// Source preservation also needs syntactic dependencies (types, constants,
	// and names in unreachable statements) that are not executable call edges.
	decls := make(map[types.Object]ast.Decl)
	owners := map[ast.Decl]*ast.File{}
	for _, file := range s.files {
		for _, decl := range file.Decls {
			owners[decl] = file
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					decls[s.info.Defs[d.Name]] = d
				}
			case *ast.GenDecl:
				for _, raw := range d.Specs {
					switch spec := raw.(type) {
					case *ast.TypeSpec:
						decls[s.info.Defs[spec.Name]] = d
					case *ast.ValueSpec:
						for _, id := range spec.Names {
							decls[s.info.Defs[id]] = d
						}
					}
				}
			}
		}
	}
	keep := map[ast.Decl]bool{}
	imports := map[*ast.File]map[string]bool{}
	var visit func(ast.Decl)
	visit = func(d ast.Decl) {
		if d == nil || keep[d] {
			return
		}
		keep[d] = true
		file := owners[d]
		ast.Inspect(d, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			obj := s.info.Uses[id]
			if obj == nil {
				return true
			}
			if pkg, ok := obj.(*types.PkgName); ok {
				if imports[file] == nil {
					imports[file] = map[string]bool{}
				}
				imports[file][pkg.Imported().Path()] = true
			} else {
				visit(decls[obj])
			}
			return true
		})
	}
	visit(decision.bodies[decision.roots[0]])
	result := map[string][]byte{}
	for _, file := range s.files {
		var body []ast.Decl
		for _, decl := range file.Decls {
			if keep[decl] {
				body = append(body, decl)
			}
		}
		if len(body) == 0 {
			continue
		}
		// Do not carry source directives or attached docs into the driver.
		projected := &ast.File{Name: file.Name, Comments: []*ast.CommentGroup{}}
		for _, spec := range file.Imports {
			if spec.Name != nil && spec.Name.Name == "." {
				return nil, fmt.Errorf("cannot isolate dot import %s", spec.Path.Value)
			}
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, err
			}
			if imports[file][path] {
				projected.Decls = append(projected.Decls, &ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{spec}})
			}
		}
		projected.Decls = append(projected.Decls, body...)
		var buf bytes.Buffer
		if err := format.Node(&buf, s.fset, projected); err != nil {
			return nil, err
		}
		result[filepath.Base(s.fset.PositionFor(file.Pos(), false).Filename)] = buf.Bytes()
	}
	return result, nil
}
