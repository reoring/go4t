package extract

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"

	"github.com/reoring/go4t/extern"
	"github.com/reoring/go4t/internal/gosource"
)

type source struct {
	fset  *token.FileSet
	pkg   *types.Package
	info  types.Info
	decls map[*types.Func]*ast.FuncDecl
}

func load(path string) (*source, error) {
	listed, err := gosource.Select(path)
	if err != nil {
		return nil, err
	}
	s := &source{fset: token.NewFileSet(), decls: make(map[*types.Func]*ast.FuncDecl)}
	files := make([]*ast.File, len(listed.GoFiles))
	for i, name := range listed.GoFiles {
		files[i], err = parser.ParseFile(s.fset, filepath.Join(listed.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
	}
	cfg := types.Config{Sizes: types.SizesFor("gc", build.Default.GOARCH)}
	if listed.Module != nil && listed.Module.GoVersion != "" {
		cfg.GoVersion = "go" + listed.Module.GoVersion
	}
	if len(listed.Imports) != 0 {
		// Only dependencies need export data. The target itself must be
		// checked from syntax so Uses, Defs and Selections refer to its bodies.
		loader := extern.Loader{Dir: listed.Dir}
		if err := loader.Preload(listed.Imports); err != nil {
			return nil, err
		}
		cfg.Importer = importer.ForCompiler(s.fset, "gc", func(path string) (io.ReadCloser, error) {
			return os.Open(loader.ExportFile(path))
		})
	}
	s.info = types.Info{
		Types:      make(map[ast.Expr]types.TypeAndValue),
		Defs:       make(map[*ast.Ident]types.Object),
		Uses:       make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	s.pkg, err = cfg.Check(listed.ImportPath, s.fset, files, &s.info)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				if obj, ok := s.info.Defs[fn.Name].(*types.Func); ok {
					s.decls[obj] = fn
				}
			}
		}
	}
	return s, nil
}
