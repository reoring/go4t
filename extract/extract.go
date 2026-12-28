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
func Function(dir, name string) ([]byte, error) {
	s, err := Load(dir)
	if err != nil {
		return nil, fmt.Errorf("extract %s: %w", name, err)
	}
	return s.Function(name)
}

// Function extracts an independent candidate without reloading the package.
func (s *Package) Function(name string) ([]byte, error) {
	return s.extract([]string{name}, false)
}

// Functions extracts the requested roots together, sharing declarations and
// keeping all other reachable helpers private to the resulting module.
func Functions(dir string, names []string) ([]byte, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("extract: at least one function is required")
	}
	s, err := Load(dir)
	if err != nil {
		return nil, fmt.Errorf("extract %s: %w", strings.Join(names, ", "), err)
	}
	return s.extract(names, true)
}

func (s *Package) extract(requested []string, privateHelpers bool) (out []byte, err error) {
	d, err := s.analyze(requested)
	if err != nil {
		return nil, err
	}
	var name string
	defer extractError(&name, &err)
	e := &extractor{
		Package:  s,
		decision: d,
		file:     gt.File{Package: valueName(s.pkg.Name())},
		used:     make(names),
		funcs:    make(map[*types.Func]*gt.FuncDecl),
		records:  make(map[*types.Named]*record),
	}
	// Reserve function spellings before introducing any locals. Go's F and f
	// can coexist, and a parameter f can be in scope at a call to F.
	for _, fn := range d.roots {
		e.reserve(fn, false)
	}
	for _, key := range s.pkg.Scope().Names() {
		if fn, ok := s.pkg.Scope().Lookup(key).(*types.Func); ok {
			e.reserve(fn, privateHelpers)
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
	for _, root := range d.roots {
		name = root.Name()
		e.function(root)
	}
	return format.File(&e.file), nil
}

type extractor struct {
	*Package
	decision *decision
	file     gt.File
	used     names
	funcs    map[*types.Func]*gt.FuncDecl
	records  map[*types.Named]*record
}

type record struct {
	name       string
	fields     []string // indexed by Go field; empty for an omitted input
	projected  bool     // includes projections inside nested records
	comparable bool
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

func (e *extractor) reserve(fn *types.Func, private bool) {
	if e.funcs[fn] != nil {
		return
	}
	name := valueName(fn.Name())
	if private {
		name = "_" + name
	}
	e.funcs[fn] = &gt.FuncDecl{Name: e.used.fresh(name)}
}

// std introduces a qualified import once, avoiding collisions with Go names.
func (e *extractor) std(module string) string {
	path := "std/" + module
	for _, imp := range e.file.Imports {
		if imp.Path == path {
			if imp.Alias != "" {
				return imp.Alias
			}
			return module
		}
	}
	name := e.used.fresh(module)
	imp := gt.Import{Path: path}
	if name != module {
		imp.Alias = name
	}
	e.file.Imports = append(e.file.Imports, imp)
	return name
}

func (e *extractor) function(fn *types.Func) string {
	d := e.funcs[fn]
	if d.Body != nil {
		return d.Name
	}
	sig := fn.Type().(*types.Signature)
	decl := e.decision.bodies[fn]
	result := sig.Results().At(0)
	d.Ret = e.typ(result.Type(), fn.Pos())
	if r := e.recordOf(result.Type()); r != nil && r.projected {
		e.fail(fn.Pos(), "unsupported result of projected Go type %s", result.Type())
	}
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
	f.block(entry, decl.Body.List)
	d.Body = entry.block
	e.file.Decls = append(e.file.Decls, d)
	return d.Name
}

func (e *extractor) typ(t types.Type, pos token.Pos) *gt.TypeName {
	typ := e.typeName(t, pos)
	if typ == nil {
		e.fail(pos, "unsupported Go type %s", t)
	}
	return typ
}

func (e *extractor) recordOf(t types.Type) *record {
	n, _ := types.Unalias(t).(*types.Named)
	return e.records[n]
}

func (e *extractor) comparable(t types.Type) bool {
	if _, ok := t.Underlying().(*types.Basic); ok {
		return true
	}
	r := e.recordOf(t)
	return r != nil && r.comparable
}

func (e *extractor) requireEquality(t types.Type, pos token.Pos) {
	if !e.comparable(t) {
		e.fail(pos, "unsupported equality on Go type %s", t)
	}
}

// Only a record field may lack a representation. A projected record can
// flow into local helpers, but not be returned, constructed or compared.
func (e *extractor) typeName(t types.Type, pos token.Pos) *gt.TypeName {
	t = types.Unalias(t)
	if basic, ok := t.Underlying().(*types.Basic); ok {
		switch basic.Kind() {
		case types.Bool, types.UntypedBool:
			return &gt.TypeName{Name: "Bool"}
		case types.Int:
			if e.intBits != 64 {
				e.fail(pos, "unsupported Go type %s: target int is %d bits, require 64", t, e.intBits)
			}
			fallthrough
		case types.Int64, types.UntypedInt, types.UntypedRune:
			return &gt.TypeName{Name: "Int"}
		case types.String, types.UntypedString:
			return &gt.TypeName{Name: "String"}
		}
	}
	if e.isTime(t) {
		return &gt.TypeName{Name: e.std("timepoint") + ".Instant"}
	}
	named, ok := t.(*types.Named)
	st, isStruct := t.Underlying().(*types.Struct)
	if !ok || !isStruct || named.Obj().Pkg() != e.pkg || named.TypeArgs().Len() != 0 || st.NumFields() == 0 {
		return nil
	}
	if c, seen := e.records[named]; seen {
		if c == nil {
			return nil
		}
		return &gt.TypeName{Name: c.name}
	}
	name := named.Obj().Name()
	r, size := utf8.DecodeRuneInString(name)
	name = string(unicode.ToUpper(r)) + name[size:]
	if !token.IsExported(name) || strings.HasPrefix(name, "Tuple") {
		name = "Go" + name
	}
	rec := &record{name: e.used.fresh(name), fields: make([]string, st.NumFields()), comparable: true}
	c := gt.Ctor{Name: rec.name}
	fields := make(names)
	for i := range st.NumFields() {
		field := st.Field(i)
		if field.Name() == "_" {
			e.fail(field.Pos(), "unsupported blank field in %s", t)
		}
		ft := e.typeName(field.Type(), field.Pos())
		if ft == nil {
			rec.projected, rec.comparable = true, false
			continue
		}
		if nested := e.recordOf(field.Type()); nested != nil && nested.projected {
			rec.projected = true
		}
		rec.comparable = rec.comparable && e.comparable(field.Type())
		rec.fields[i] = fields.fresh(valueName(field.Name()))
		c.Fields = append(c.Fields, ft)
	}
	if len(c.Fields) == 0 {
		// A wholly unsupported record may recur along many input paths.
		e.records[named] = nil
		return nil
	}
	c.FieldNames = rec.fields
	if len(c.Fields) != st.NumFields() {
		c.FieldNames = make([]string, 0, len(c.Fields))
		for i, field := range rec.fields {
			if field == "" {
				text := fmt.Sprintf("// %s projection: omitted Go field %s.%s", c.Name, named.Obj().Name(), st.Field(i).Name())
				e.file.Comments = append(e.file.Comments, gt.Comment{Text: text})
				continue
			}
			c.FieldNames = append(c.FieldNames, field)
		}
	}
	e.records[named] = rec
	d := &gt.TypeDecl{Name: c.Name, Ctors: []gt.Ctor{c}}
	if rec.comparable {
		d.Deriving = []string{"Eq"}
	}
	e.file.Decls = append(e.file.Decls, d)
	return &gt.TypeName{Name: c.Name}
}
