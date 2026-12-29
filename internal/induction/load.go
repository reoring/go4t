package induction

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// ErrUnsupported distinguishes an ineligible, well-formed model from a
// malformed input package. Neither is a failed safety predicate.
var ErrUnsupported = errors.New("unsupported transition model")

// Load accepts one isolated package. Keep original unqualified syntax for
// certificate generation: types.Check qualifies a private copy of the tree.
func Load(files map[string][]byte, target string, candidates []string, tool string) (*System, error) {
	if len(files) == 0 {
		return nil, errors.New("no .gt files in transition model")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		if filepath.Base(name) != name || !filepath.IsLocal(name) || filepath.Ext(name) != ".gt" {
			return nil, fmt.Errorf("invalid model file name %q", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	entry := make([]*ast.File, 0, len(names))
	parts := []string{"go4t-induction-v1", tool, target}
	for _, name := range names {
		source := string(files[name])
		f, err := parser.Parse(source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		f.Name = name
		if len(entry) > 0 && entry[0].Package != f.Package {
			return nil, fmt.Errorf("%s: expected package %s, found %s", name, entry[0].Package, f.Package)
		}
		if len(f.Imports) != 0 {
			return nil, fmt.Errorf("%w: %s imports %q", ErrUnsupported, name, f.Imports[0].Path)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Extern != nil {
					return nil, fmt.Errorf("%w: extern %s", ErrUnsupported, d.Name)
				}
			case *ast.ProofDecl:
				if _, sampled := d.Body.(*ast.TSample); sampled {
					return nil, fmt.Errorf("%w: sample is not a proof of %s", ErrUnsupported, d.Name)
				}
			}
		}
		entry = append(entry, f)
		parts = append(parts, name, source)
	}
	mods, err := modules.LoadStandalone(entry[0])
	if err != nil {
		return nil, err
	}
	mods[len(mods)-1].Files = entry
	program, err := types.Check(mods)
	if err != nil {
		return nil, err
	}
	if failures := laws.CheckProgram(program); len(failures) > 0 {
		return nil, fmt.Errorf("original law failed: %w", failures[0])
	}
	// Appending a suffix puts the generated file after every authored file
	// in the same order used by an independent check of the directory.
	s := &System{Modules: mods, Program: program, Package: entry[0].Package, Target: target,
		ProofFile: names[len(names)-1] + ".proof.gt", Subject: contract.Fingerprint(parts...)}
	if err := s.resolve(candidates); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return s, nil
}

func (s *System) resolve(candidates []string) error {
	p := s.Program
	owner := s.Modules[len(s.Modules)-1].Path
	state, events := p.DataTypes["State"], p.DataTypes["Event"]
	if state == nil || p.Owners[state.Name] != owner || len(state.TParams) != 0 || len(state.Ctors) != 1 || len(state.Ctors[0].FieldNames) == 0 {
		return errors.New("expected State to be a nonempty monomorphic record")
	}
	ctor := state.Ctors[0]
	s.Constructor, s.Fields = p.ModuleNames[ctor.Name], ctor.FieldNames
	for i, t := range ctor.Fields {
		if types.Unalias(t) != types.Bool {
			return fmt.Errorf("expected Bool field State.%s", s.Fields[i])
		}
	}
	if events == nil || p.Owners[events.Name] != owner || len(events.TParams) != 0 || len(events.Ctors) == 0 {
		return errors.New("expected a nonempty monomorphic Event enum")
	}
	for _, event := range events.Ctors {
		if len(event.Fields) != 0 {
			return fmt.Errorf("expected nullary Event constructor %s", event.Name)
		}
		s.Events = append(s.Events, p.ModuleNames[event.Name])
	}
	// Prelude shadowing can give public declarations qualified internal
	// names. Lookup by source spelling, then follow only typed identities.
	functions := make(map[string]*types.FuncInfo)
	for id, f := range p.Funcs {
		if p.Owners[id] == owner {
			functions[p.ModuleNames[id]] = f
		}
	}
	roots := append([]string{"initial", "step", s.Target}, candidates...)
	seen := make(map[string]bool, len(roots))
	for i, name := range roots {
		if seen[name] {
			return fmt.Errorf("duplicate transition function %q", name)
		}
		seen[name] = true
		f := functions[name]
		first, _ := utf8.DecodeRuneInString(name)
		if !unicode.IsLower(first) || f == nil || f.Constant != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return fmt.Errorf("expected public monomorphic function %q", name)
		}
		roots[i] = f.Name
		sig := f.Scheme.Type
		var valid bool
		switch name {
		case "initial":
			valid = len(sig.Params) == 0 && dataType(sig.Ret, state)
		case "step":
			valid = len(sig.Params) == 2 && dataType(sig.Params[0], state) && dataType(sig.Params[1], events) && dataType(sig.Ret, state)
		default:
			valid = len(sig.Params) == 1 && dataType(sig.Params[0], state) && types.Unalias(sig.Ret) == types.Bool
		}
		if !valid {
			return fmt.Errorf("wrong signature for %s: expected initial() State, step(State, Event) State and predicates (State) Bool", name)
		}
	}
	return laws.CheckModelDependencies(p, roots)
}

func dataType(t types.Type, want *types.DataType) bool {
	con, ok := types.Unalias(t).(*types.TCon)
	return ok && con.Name == want.Name
}

// regionID binds a certificate to the exact conjunction, in source order.
func regionID(subject string, ids []string) string {
	return contract.Fingerprint("go4t-region-v1", subject, strings.Join(ids, "\x00"))
}
