package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/gosource"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
)

type checkOptions struct {
	fullTypes     bool
	traceRewrites bool
	traceLaw      string
}

func (o *checkOptions) parseFlag(arg string) bool {
	if arg == "--full-types" {
		o.fullTypes = true
		return true
	}
	flag, name, filtered := strings.Cut(arg, "=")
	if flag != "--trace-rewrites" || o.traceRewrites || filtered && !validName(name) {
		return false
	}
	o.traceRewrites, o.traceLaw = true, name
	return true
}

// Only check opts into source imports. Ordinary go: paths still use the same
// Go bindings as before, including when mixed with a source import.
func (o checkOptions) checkDirect(inputs []string, session *extract.Session) error {
	base, err := inputDirectory(inputs)
	if err != nil {
		return err
	}
	binder := directGoBinder{newGoImportBinder(base), session}
	files, err := parseFiles(inputs, modules.Options{GoBinder: binder})
	if err != nil {
		return err
	}
	program, err := checkFiles(files, o.fullTypes)
	if err != nil {
		return err
	}
	return o.checkProgram(program)
}

type directGoBinder struct {
	*goImportBinder
	session *extract.Session
}

func (b directGoBinder) BindRelative(dir string) (*ast.Module, error) {
	names, err := b.session.Roots(dir, true)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no functions marked %s in %s", gosource.VerifyDirective, dir)
	}
	// Extract all roots together: shared records keep one identity, and
	// transitive helpers are private to this module.
	pkg, err := b.session.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("UNSUPPORTED: extract %s: %w", strings.Join(names, ", "), err)
	}
	src, err := pkg.Functions(names)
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
