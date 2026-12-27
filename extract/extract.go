// Package extract translates a closed, pure fragment of Go to a go4t library.
package extract

import (
	"fmt"
	"go/token"
	"go/types"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	gt "github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/lexer"
	gttypes "github.com/reoring/go4t/types"
)

// Function extracts the named package-level function and its transitive local
// callees from a Go directory or selected source file. No source is returned on
// failure. The result is a candidate for checking, not evidence of equivalence.
func Function(dir, name string) (out []byte, err error) {
	s, err := load(dir)
	if err != nil {
		return nil, fmt.Errorf("extract %s: %w", name, err)
	}
	root, ok := s.pkg.Scope().Lookup(name).(*types.Func)
	if !ok {
		return nil, fmt.Errorf("extract %s: no package-level function in %s", name, dir)
	}
	defer func() {
		if r := recover(); r != nil {
			if failure, ok := r.(unsupported); ok {
				out, err = nil, fmt.Errorf("extract %s: %w", name, failure.error)
			} else {
				panic(r)
			}
		}
	}()
	e := &extractor{
		source:  s,
		file:    gt.File{Package: valueName(s.pkg.Name())},
		used:    make(names),
		funcs:   make(map[*types.Func]*gt.FuncDecl),
		records: make(map[*types.Named]*gt.Ctor),
	}
	// Reserve function spellings before introducing any locals. Go's F and f
	// can coexist, and a parameter f can be in scope at a call to F.
	e.reserve(root)
	for _, key := range s.pkg.Scope().Names() {
		if fn, ok := s.pkg.Scope().Lookup(key).(*types.Func); ok && fn != root {
			e.reserve(fn)
		}
	}
	for _, n := range gttypes.PreludeExports {
		if token.IsExported(n) {
			e.used[n] = 1
		}
	}
	for _, n := range strings.Fields("Int Float Bool String GoError IO Map Set Array Fiber Ref MutMap Chan RecvChan SendChan") {
		e.used[n] = 1
	}
	e.function(root, root.Pos())
	return format.File(&e.file), nil
}

type extractor struct {
	*source
	file    gt.File
	used    names
	funcs   map[*types.Func]*gt.FuncDecl
	records map[*types.Named]*gt.Ctor
}

// Only a deliberate subset rejection unwinds translation. Internal errors
// must not be turned into a misleading unsupported-input diagnostic.
type unsupported struct{ error }

func (e *extractor) fail(pos token.Pos, format string, args ...any) {
	panic(unsupported{fmt.Errorf("%s: %s", e.fset.Position(pos), fmt.Sprintf(format, args...))})
}

type names map[string]int

func (n names) fresh(base string) string {
	if n[base] == 0 {
		n[base] = 1
		return base
	}
	for {
		n[base]++
		candidate := base + strconv.Itoa(n[base])
		if n[candidate] == 0 {
			n[candidate] = 1
			return candidate
		}
	}
}

var keywords = func() map[string]bool {
	m := map[string]bool{"main": true}
	lexer.VisitFixedTokens(func(kind lexer.Kind, text string) {
		if kind == lexer.Keyword {
			m[text] = true
		}
	})
	return m
}()

func valueName(name string) string {
	if name == "" || name == "_" {
		return "_arg"
	}
	r, size := utf8.DecodeRuneInString(name)
	name = string(unicode.ToLower(r)) + name[size:]
	if keywords[name] {
		return name + "_"
	}
	if !unicode.IsLower(unicode.ToLower(r)) || strings.HasPrefix(name, "ext_") || strings.HasPrefix(name, "dict_") {
		return "go_" + name
	}
	return name
}

func (e *extractor) reserve(fn *types.Func) {
	e.funcs[fn] = &gt.FuncDecl{Name: e.used.fresh(valueName(fn.Name()))}
}

func (e *extractor) function(fn *types.Func, pos token.Pos) string {
	d := e.funcs[fn]
	if d == nil {
		e.fail(pos, "unsupported external or method call to %s", fn.FullName())
	}
	if d.Body != nil {
		return d.Name
	}
	if d.Ret != nil {
		e.fail(pos, "unsupported recursive call to %s", fn.Name())
	}
	sig := fn.Type().(*types.Signature)
	decl := e.decls[fn]
	if decl == nil || decl.Body == nil || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() != 1 {
		e.fail(fn.Pos(), "unsupported function %s: require a non-generic, non-variadic Go body with one result", fn.Name())
	}
	result := sig.Results().At(0)
	d.Ret = e.typ(result.Type(), fn.Pos())
	f := function{extractor: e, result: result, ret: d.Ret}
	entry := &path{block: &gt.Block{}, env: make(bindings)}
	for i := range sig.Params().Len() {
		v := sig.Params().At(i)
		name := e.used.fresh(valueName(v.Name()))
		d.Params = append(d.Params, gt.Param{Name: name, Type: e.typ(v.Type(), fn.Pos())})
		entry.env[v] = name
	}
	if result.Name() != "" {
		f.bind(entry, result, f.zero(result.Type(), fn.Pos()))
	}
	if f.block(entry, decl.Body.List) != nil {
		e.fail(decl.End(), "unsupported fallthrough in %s", fn.Name())
	}
	d.Body = entry.block
	e.file.Decls = append(e.file.Decls, d)
	return d.Name
}

func (e *extractor) typ(t types.Type, pos token.Pos) *gt.TypeName {
	t = types.Unalias(t)
	if basic, ok := t.Underlying().(*types.Basic); ok {
		switch basic.Kind() {
		case types.Bool, types.UntypedBool:
			return &gt.TypeName{Name: "Bool"}
		case types.Int64, types.UntypedInt, types.UntypedRune:
			return &gt.TypeName{Name: "Int"}
		case types.String, types.UntypedString:
			return &gt.TypeName{Name: "String"}
		}
	}
	named, ok := t.(*types.Named)
	st, record := t.Underlying().(*types.Struct)
	if !ok || !record || named.Obj().Pkg() != e.pkg || named.TypeArgs().Len() != 0 || st.NumFields() == 0 {
		e.fail(pos, "unsupported Go type %s", t)
	}
	if c := e.records[named]; c != nil {
		return &gt.TypeName{Name: c.Name}
	}
	name := named.Obj().Name()
	r, size := utf8.DecodeRuneInString(name)
	name = string(unicode.ToUpper(r)) + name[size:]
	if !token.IsExported(name) || strings.HasPrefix(name, "Tuple") {
		name = "Go" + name
	}
	c := gt.Ctor{Name: e.used.fresh(name)}
	fields := make(names)
	for i := range st.NumFields() {
		field := st.Field(i)
		if field.Name() == "_" {
			e.fail(field.Pos(), "unsupported blank field in %s", t)
		}
		c.FieldNames = append(c.FieldNames, fields.fresh(valueName(field.Name())))
		c.Fields = append(c.Fields, e.typ(field.Type(), field.Pos()))
	}
	e.records[named] = &c
	e.file.Decls = append(e.file.Decls, &gt.TypeDecl{Name: c.Name, Ctors: []gt.Ctor{c}, Deriving: []string{"Eq"}})
	return &gt.TypeName{Name: c.Name}
}
