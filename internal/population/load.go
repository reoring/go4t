package population

import (
	"errors"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Load binds both diagnostics and proofs to the same standalone package. Keep
// the original syntax for rechecking; types.Check qualifies a separate tree.
func Load(req Request) (*System, error) {
	if len(req.Files) == 0 {
		return nil, errors.New("no .gt files in population model")
	}
	names := make([]string, 0, len(req.Files))
	for name := range req.Files {
		if filepath.Base(name) != name || !filepath.IsLocal(name) || filepath.Ext(name) != ".gt" || strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("invalid model file name %q", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	files := make([]*ast.File, 0, len(names))
	parts := make([]string, 0, 3+2*len(names))
	parts = append(parts, "go4t-population-v1", req.Tool, req.Name)
	for _, name := range names {
		file, err := parser.Parse(string(req.Files[name]))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		file.Name = name
		if len(files) != 0 && files[0].Package != file.Package {
			return nil, fmt.Errorf("%s: expected package %s, found %s", name, files[0].Package, file.Package)
		}
		if err := checkPopulationFile(file); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrUnsupported, name, err)
		}
		files = append(files, file)
		parts = append(parts, name, file.Source)
	}
	s := &System{Package: files[0].Package, ProofFile: names[len(names)-1] + ".proof.gt"}
	if err := s.readPlan(files, req.Name); err != nil {
		return nil, err
	}
	mods, err := modules.LoadStandalone(files[0])
	if err != nil {
		return nil, err
	}
	mods[len(mods)-1].Files = files
	program, err := types.Check(mods)
	if err != nil {
		return nil, err
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return nil, fmt.Errorf("original law failed: %w", failures[0])
	}
	s.Modules, s.Program = mods, program
	if err := s.resolve(req.Candidates); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	s.Subject = contract.Fingerprint(parts...)
	return s, nil
}

// Check source spellings before module qualification can hide a collision.
func checkPopulationFile(file *ast.File) error {
	if len(file.Imports) != 0 {
		return fmt.Errorf("imports %q", file.Imports[0].Path)
	}
	reserved := func(name string) bool {
		return name == "List" || name == "Nil" || name == "Cons" || strings.HasPrefix(name, "Pop9") || strings.HasPrefix(name, "_pop9")
	}
	for _, decl := range file.Decls {
		var name string
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Extern != nil {
				return fmt.Errorf("extern %s", d.Name)
			}
			name = d.Name
		case *ast.ConstDecl:
			name = d.Name
		case *ast.LawDecl:
			name = d.Name
		case *ast.ProofDecl:
			if _, sampled := d.Body.(*ast.TSample); sampled {
				return fmt.Errorf("sample is not a proof of %s", d.Name)
			}
			name = d.Name
		case *ast.AliasDecl:
			name = d.Name
		case *ast.TypeDecl:
			name = d.Name
			for _, ctor := range d.Ctors {
				if reserved(ctor.Name) {
					return fmt.Errorf("reserved population constructor %q", ctor.Name)
				}
			}
		case *ast.ClassDecl:
			name = d.Name
			for _, method := range d.Methods {
				if reserved(method.Name) {
					return fmt.Errorf("reserved population method %q", method.Name)
				}
			}
		}
		if reserved(name) {
			return fmt.Errorf("reserved population name %q", name)
		}
	}
	return nil
}

func (m *Model) readPlan(files []*ast.File, requested string) error {
	clauses := map[string]*string{
		"population": &m.Name, "shared": &m.Shared.Name, "participant": &m.Worker.Name, "transition": &m.Step,
		"global": &m.Global, "local": &m.Local, "pair": &m.Pair, "effect": &m.Effect,
	}
	var source string
	for _, file := range files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			line, ok := strings.CutPrefix(text, "go4t:")
			if !ok {
				continue
			}
			if comment.Trailing {
				return fmt.Errorf("%s:%s: population directives must be standalone comments", file.Name, comment.Pos)
			}
			if source != "" && file.Name != source {
				return fmt.Errorf("%s:%s: all population directives must be in %s", file.Name, comment.Pos, source)
			}
			source = file.Name
			args := strings.Fields(line)
			// Only the plan name is free-standing. The other selectors must
			// resolve to source declarations, which may be Go keywords (map).
			if len(args) != 2 || line != strings.TrimSpace(line) || args[1] == "_" || args[0] == "population" && !token.IsIdentifier(args[1]) {
				return fmt.Errorf("%s:%s: invalid population directive //go4t:%s", source, comment.Pos, line)
			}
			kind, value := args[0], args[1]
			dst := clauses[kind]
			switch {
			case dst == nil:
				return fmt.Errorf("%s:%s: unknown population directive //go4t:%s", source, comment.Pos, kind)
			case *dst != "":
				return fmt.Errorf("%s:%s: duplicate //go4t:%s", source, comment.Pos, kind)
			case kind != "population" && m.Name == "":
				return fmt.Errorf("%s:%s: expected //go4t:population before //go4t:%s", source, comment.Pos, kind)
			}
			*dst = value
		}
	}
	for _, kind := range []string{"population", "shared", "participant", "transition"} {
		if *clauses[kind] == "" {
			return fmt.Errorf("missing //go4t:%s in population plan", kind)
		}
	}
	if m.Name != requested {
		return fmt.Errorf("%s: requested population %q, found %q", source, requested, m.Name)
	}
	if m.Global == "" && m.Local == "" && m.Pair == "" && m.Effect == "" {
		return fmt.Errorf("%s: population requires at least one global, local, pair or effect predicate", source)
	}
	return nil
}

func (d *Domain) resolve(p *types.Program, data *types.DataType) error {
	if d.Name == "Bool" {
		d.Kind = "bool"
		return nil
	}
	if data == nil || !token.IsExported(d.Name) || len(data.TParams) != 0 || len(data.Ctors) == 0 {
		return fmt.Errorf("expected a public monomorphic data type %q in the model package", d.Name)
	}
	ctor := data.Ctors[0]
	if d.Name != "Event" && len(data.Ctors) == 1 && len(ctor.FieldNames) != 0 {
		if len(ctor.Fields) > 20 {
			return fmt.Errorf("expected 1..20 Bool fields in %s", d.Name)
		}
		for i, field := range ctor.Fields {
			if types.Unalias(field) != types.Bool || strings.HasPrefix(ctor.FieldNames[i], "_") {
				return fmt.Errorf("expected public Bool field %s.%s", d.Name, ctor.FieldNames[i])
			}
		}
		d.Kind, d.Constructor, d.Fields = "record", p.ModuleNames[ctor.Name], ctor.FieldNames
		return nil
	}
	d.Kind = "enum"
	d.Variants = make([]string, len(data.Ctors))
	for i, c := range data.Ctors {
		if len(c.Fields) != 0 {
			return fmt.Errorf("expected nullary %s constructor %s", d.Name, p.ModuleNames[c.Name])
		}
		d.Variants[i] = p.ModuleNames[c.Name]
	}
	return nil
}

func (s *System) resolve(candidates []string) error {
	// Prelude shadowing may qualify a declaration internally. Select only by
	// entry-module spelling, then compare canonical identities throughout.
	p := s.Program
	owner := s.Modules[len(s.Modules)-1].Path
	data := make(map[string]*types.DataType)
	for id, d := range p.DataTypes {
		if p.Owners[id] == owner {
			data[p.ModuleNames[id]] = d
		}
	}
	event := Domain{Name: "Event"}
	for _, domain := range []*Domain{&s.Shared, &s.Worker, &event} {
		if err := domain.resolve(p, data[domain.Name]); err != nil {
			return err
		}
	}
	s.Events = event.Variants
	functions := make(map[string]*types.FuncInfo)
	for id, f := range p.Funcs {
		if p.Owners[id] == owner {
			functions[p.ModuleNames[id]] = f
		}
	}
	roots := make([]string, 0, 7+len(candidates))
	lookup := func(name string) (*types.TFunc, error) {
		f, exists := functions[name]
		if exists && f == nil {
			return nil, fmt.Errorf("duplicate population function %q", name)
		}
		if f == nil || strings.HasPrefix(name, "_") || f.Constant != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return nil, fmt.Errorf("expected public monomorphic function %q in the model package", name)
		}
		functions[name] = nil // consumed; another role cannot silently reuse it
		roots = append(roots, f.Name)
		return f.Scheme.Type, nil
	}
	matches := func(t types.Type, want string) bool {
		t = types.Unalias(t)
		if want == "Bool" {
			return t == types.Bool
		}
		con, ok := t.(*types.TCon)
		return ok && con.Name == data[want].Name
	}
	params := func(got []types.Type, want ...string) bool {
		return slices.EqualFunc(got, want, matches)
	}
	g, w := s.Shared.Name, s.Worker.Name
	for _, initial := range []struct{ name, result string }{{"initialShared", g}, {"initialWorker", w}} {
		sig, err := lookup(initial.name)
		if err != nil {
			return err
		}
		if len(sig.Params) != 0 || !matches(sig.Ret, initial.result) {
			return fmt.Errorf("wrong signature: expected %s() %s", initial.name, initial.result)
		}
	}
	step, err := lookup(s.Step)
	if err != nil {
		return err
	}
	tuple, ok := types.Unalias(step.Ret).(*types.TApp)
	if !params(step.Params, g, w, "Event") || !ok || tuple.Fun != types.Tuple(2) || !params(tuple.Args, g, w) {
		return fmt.Errorf("wrong signature: expected %s(%s, %s, Event) (%s, %s)", s.Step, g, w, g, w)
	}
	if s.Effect != "" {
		sig, err := lookup(s.Effect)
		if err != nil {
			return err
		}
		if !params(sig.Params, g, w, "Event") || types.Unalias(sig.Ret) != types.Bool {
			return fmt.Errorf("wrong signature: expected %s(%s, %s, Event) Bool", s.Effect, g, w)
		}
	}
	state := []string{g, w, w}
	for arity, name := range []string{s.Global, s.Local, s.Pair} {
		if name == "" {
			continue
		}
		sig, err := lookup(name)
		if err != nil {
			return err
		}
		want := state[:arity+1]
		if !params(sig.Params, want...) || types.Unalias(sig.Ret) != types.Bool {
			return fmt.Errorf("wrong signature: expected %s(%s) Bool", name, strings.Join(want, ", "))
		}
	}
	if len(candidates) != 0 {
		s.Extra = make([]Predicate, len(candidates))
	}
	for i, name := range candidates {
		sig, err := lookup(name)
		if err != nil {
			return err
		}
		n := len(sig.Params)
		if n < 1 || n > len(state) || !params(sig.Params, state[:n]...) || types.Unalias(sig.Ret) != types.Bool {
			return fmt.Errorf("wrong signature for candidate %s: expected (%s[, %s[, %s]]) Bool", name, g, w, w)
		}
		s.Extra[i] = Predicate{Name: name, Arity: n - 1}
	}
	return laws.CheckModelDependencies(p, roots)
}
