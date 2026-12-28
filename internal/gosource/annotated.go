package gosource

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// VerifyDirective must be a line in the function's attached documentation.
const VerifyDirective = "//go4t:verify"

// Syntax keeps discovery and type checking on the same nodes and positions.
type Syntax struct {
	Package
	Fset       *token.FileSet
	Files      []*ast.File
	FileHashes [][sha256.Size]byte // exact parser inputs, in GoFiles order
}

// Parse includes comments for generated-file and directive discovery.
func (p Package) Parse() (*Syntax, error) {
	s := &Syntax{
		Package: p, Fset: token.NewFileSet(), Files: make([]*ast.File, len(p.GoFiles)),
		FileHashes: make([][sha256.Size]byte, len(p.GoFiles)),
	}
	for i, name := range p.GoFiles {
		path := filepath.Join(p.Dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		s.FileHashes[i] = sha256.Sum256(data)
		file, err := parser.ParseFile(s.Fset, path, data, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		s.Files[i] = file
	}
	return s, nil
}

// Roots returns potential extraction roots, optionally restricted to marked functions.
func (s *Syntax) Roots(annotatedOnly bool) ([]string, error) {
	var names []string
	for _, file := range s.Files {
		if ast.IsGenerated(file) {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name == "init" || fn.Name.Name == "_" {
				if annotatedOnly && marked(decl) {
					return nil, fmt.Errorf("%s: %s requires a named package-level function", s.Fset.Position(decl.Pos()), VerifyDirective)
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
