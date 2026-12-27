// Package gosem translates total scalar Go functions to SMT-LIB. It inspects
// the supplied Go sources, not the model or the compiler's representation.
package gosem

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/verify"
)

const (
	boolean = "Bool"
	integer = "(_ BitVec 64)"
)

// Difference compares exact package-level function names. Each map must contain
// the active files of one build-checked package. Only the reachable, pure scalar
// functions are modeled, not imports, package initialization or other code.
func Difference(original, generated map[string][]byte, left, right string) (verify.Formula, error) {
	a, err := translate(original, left)
	if err != nil {
		return verify.Formula{}, fmt.Errorf("original %s: %w", left, err)
	}
	b, err := translate(generated, right)
	if err != nil {
		return verify.Formula{}, fmt.Errorf("generated %s: %w", right, err)
	}
	if !slices.Equal(a.inputs, b.inputs) || a.output != b.output {
		return verify.Formula{}, fmt.Errorf("signature mismatch: %s and %s", left, right)
	}
	return verify.Formula{Sorts: a.inputs, Difference: "(distinct " + a.term + " " + b.term + ")"}, nil
}

type meaning struct {
	inputs []string
	output string
	term   string
}

type program struct {
	info   types.Info
	funcs  map[string]*ast.FuncDecl
	active map[*ast.BlockStmt]bool
	terms  strings.Builder
	next   int
}

func translate(src map[string][]byte, name string) (meaning, error) {
	p := program{funcs: make(map[string]*ast.FuncDecl), active: make(map[*ast.BlockStmt]bool)}
	if err := p.load(src, name); err != nil {
		return meaning{}, err
	}
	fn := p.funcs[name]
	sig := p.info.Defs[fn.Name].Type().(*types.Signature)
	n := sig.Params().Len()
	args := make([]string, n)
	inputs := make([]string, n)
	for i := range args {
		args[i] = "x" + strconv.Itoa(i)
		inputs[i] = sortOf(sig.Params().At(i).Type())
	}
	result, err := p.invoke(sig, fn.Body, nil, args)
	if err != nil {
		return meaning{}, err
	}
	p.terms.WriteString(result)
	p.terms.WriteString(strings.Repeat(")", p.next))
	return meaning{inputs, sortOf(sig.Results().At(0).Type()), p.terms.String()}, nil
}

// Project before type checking so unrelated generated runtime imports and
// functions need no importer. Omitted globals and external references must
// fail resolution, never silently resolve to a predeclared scalar or literal.
func (p *program) load(src map[string][]byte, name string) error {
	fset := token.NewFileSet()
	paths := make([]string, 0, len(src))
	for path := range src {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var files []*ast.File
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, src[path], parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files = append(files, file)
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil || d.Name.Name == "init" || d.Name.Name == "_" {
					continue
				}
				if p.funcs[d.Name.Name] != nil {
					return fmt.Errorf("duplicate function %s", d.Name)
				}
				p.funcs[d.Name.Name] = d
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if reserved(s.Name.Name) {
							return fmt.Errorf("shadowed predeclared name %s", s.Name)
						}
					case *ast.ValueSpec:
						for _, id := range s.Names {
							if reserved(id.Name) {
								return fmt.Errorf("shadowed predeclared name %s", id)
							}
						}
					}
				}
			}
		}
	}
	if p.funcs[name] == nil {
		return fmt.Errorf("function %s not found", name)
	}
	// This syntactic walk is only an over-approximation. Calls are resolved
	// by Go object identity below, including in nested lexical scopes.
	needed := map[*ast.FuncDecl]bool{}
	var visit func(*ast.FuncDecl)
	visit = func(fn *ast.FuncDecl) {
		if fn == nil || needed[fn] {
			return
		}
		needed[fn] = true
		ast.Inspect(fn, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					visit(p.funcs[id.Name])
				}
			}
			return true
		})
	}
	visit(p.funcs[name])
	for _, file := range files {
		file.Imports = nil
		file.Decls = slices.DeleteFunc(file.Decls, func(d ast.Decl) bool {
			fn, _ := d.(*ast.FuncDecl)
			return !needed[fn]
		})
	}
	p.info = types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	if _, err := new(types.Config).Check("scalar", fset, files, &p.info); err != nil {
		return fmt.Errorf("unsupported scalar dependency or type: %w", err)
	}
	return nil
}

func reserved(name string) bool {
	return name == "int64" || name == "bool" || name == "false" || name == "true"
}

func sortOf(t types.Type) string {
	switch t {
	case types.Typ[types.Bool]:
		return boolean
	case types.Typ[types.Int64]:
		return integer
	}
	return ""
}
