package main

import (
	"fmt"
	"path/filepath"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/gosource"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
)

// Only check opts into source imports. Ordinary go: paths still use the same
// Go bindings as before, including when mixed with a source import.
func checkDirect(inputs []string, fullTypes bool) error {
	base, err := inputDirectory(inputs)
	if err != nil {
		return err
	}
	binder := directGoBinder{newGoImportBinder(base)}
	files, err := parseFiles(inputs, modules.Options{GoBinder: binder})
	if err != nil {
		return err
	}
	program, err := checkFiles(files, fullTypes)
	if err != nil {
		return err
	}
	return checkProgram(program)
}

type directGoBinder struct{ *goImportBinder }

func (directGoBinder) BindRelative(dir string) (*ast.Module, error) {
	names, err := gosource.Annotated(dir)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no functions marked %s in %s", gosource.VerifyDirective, dir)
	}
	// Extract all roots together: shared records keep one identity, and
	// transitive helpers are private to this module.
	src, err := extract.Functions(dir, names)
	if err != nil {
		return nil, fmt.Errorf("UNSUPPORTED: %w", err)
	}
	file, err := parser.Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse extracted Go package %s: %w", dir, err)
	}
	file.Name = "go:" + filepath.ToSlash(dir) + "/extracted.gt"
	return &ast.Module{Files: []*ast.File{file}}, nil
}
