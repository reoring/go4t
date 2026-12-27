package gosource

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
)

// VerifyDirective must be a line in the function's attached documentation.
const VerifyDirective = "//go4t:verify"

// Annotated returns the marked package-level functions in the active build,
// including private functions. Generated declarations are never entry points.
func Annotated(dir string) ([]string, error) { return functions(dir, true) }

// Functions lists all potential extraction roots, not just marked functions.
func Functions(dir string) ([]string, error) { return functions(dir, false) }

func functions(dir string, annotatedOnly bool) ([]string, error) {
	pkg, err := Select(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	fset := token.NewFileSet()
	for _, name := range pkg.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if ast.IsGenerated(file) {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name == "init" || fn.Name.Name == "_" {
				if annotatedOnly && marked(decl) {
					return nil, fmt.Errorf("%s: %s requires a named package-level function", fset.Position(decl.Pos()), VerifyDirective)
				}
				continue
			}
			if !annotatedOnly || marked(fn) {
				names = append(names, fn.Name.Name)
			}
		}
	}
	slices.Sort(names)
	return names, nil
}

func marked(decl ast.Decl) bool {
	var doc *ast.CommentGroup
	switch d := decl.(type) {
	case *ast.FuncDecl:
		doc = d.Doc
	case *ast.GenDecl:
		doc = d.Doc
	}
	// CommentGroup.Text drops directives; inspect individual comments instead.
	if doc != nil {
		for _, c := range doc.List {
			if strings.TrimSpace(c.Text) == VerifyDirective {
				return true
			}
		}
	}
	return false
}
