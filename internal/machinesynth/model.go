package machinesynth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func loadOracle(ctx context.Context, source string) (*oracle, error) {
	m, err := checkMachine(ctx, source, nil)
	if err != nil {
		return nil, err
	}
	if err := m.domains.validateNames(); err != nil {
		return nil, err
	}
	r, err := m.execute(ctx)
	if err != nil {
		return nil, err
	}
	return &oracle{
		domains: m.domains, Initial: r.Initial, Goal: r.Goal, Retain: r.Retain,
		Safe: r.Safe, Receipt: r.Receipt, transitions: m.transitions,
	}, nil
}

func runImplementation(ctx context.Context, d domains, source []byte) (implementation, error) {
	m, err := checkMachine(ctx, string(source), &d)
	if err != nil {
		return implementation{}, err
	}
	r, err := m.execute(ctx)
	if err != nil {
		return implementation{}, err
	}
	return implementation{Initial: r.Initial, Next: r.Next}, nil
}

type machineModel struct {
	domains
	program     *types.Program
	emitted     bool
	transitions []int
}

type machineRole struct {
	name, result string
	params       []string
}

// These source spellings select both the checked dependency roots and the
// Go wrappers. In particular, a similarly named export is not a substitute.
func (m machineModel) roles() []machineRole {
	initial := machineRole{"initial", "State", nil}
	if m.emitted {
		return []machineRole{initial, {"step", "State", []string{"State", "Event"}}}
	}
	edge := []string{"Bool", "State", "Event", "State"}
	return []machineRole{initial, {"goal", "Bool", []string{"State"}},
		{"safe", "Bool", edge}, {"receipt", "Bool", edge}, {"retain", "Bool", []string{"State", "State"}}}
}

// Only the emitted program may supply step, and it must keep the original
// alphabet, including the order and any unreachable states.
func checkMachine(ctx context.Context, source string, want *domains) (*machineModel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := parser.Parse(source)
	if err != nil {
		return nil, err
	}
	file.Name = "machine.gt"
	directives, err := transitionDirectives(file.Comments, want != nil)
	if err != nil {
		return nil, err
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.TypeDecl, *ast.AliasDecl, *ast.ConstDecl:
		case *ast.FuncDecl:
			if d.Extern != nil {
				return nil, fmt.Errorf("%s: unexpected extern %s", d.Pos, d.Name)
			}
		case *ast.LawDecl, *ast.ProofDecl:
			if want == nil {
				return nil, fmt.Errorf("%s: unexpected law or proof in machine requirements", d.GetPos())
			}
		default:
			return nil, fmt.Errorf("%s: unsupported machine declaration", d.GetPos())
		}
	}
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return nil, err
	}
	p, err := types.Check(mods)
	if err != nil {
		return nil, err
	}
	m := &machineModel{program: p, emitted: want != nil}
	if err := m.bind(mods[len(mods)-1].Path); err != nil {
		return nil, err
	}
	if err := m.bindTransitions(directives); err != nil {
		return nil, err
	}
	if want != nil {
		if !slices.Equal(m.States, want.States) || !slices.Equal(m.Events, want.Events) {
			return nil, errors.New("emitted State or Event domain differs from the requirements")
		}
		if err := m.checkRowProofs(); err != nil {
			return nil, err
		}
	}
	if failures := laws.CheckProgram(p); len(failures) != 0 {
		return nil, failures[0]
	}
	return m, ctx.Err()
}

func (m *machineModel) bind(owner string) error {
	p := m.program
	// A declaration shadowing the prelude can have a qualified identity.
	data := make(map[string]*types.DataType)
	for id, t := range p.DataTypes {
		if p.Owners[id] == owner {
			data[p.ModuleNames[id]] = t
		}
	}
	for _, domain := range []struct {
		name string
		out  *[]string
	}{{"State", &m.States}, {"Event", &m.Events}} {
		t := data[domain.name]
		if t == nil || len(t.TParams) != 0 || len(t.Ctors) == 0 {
			return fmt.Errorf("expected a nonempty monomorphic %s enum", domain.name)
		}
		names := make([]string, len(t.Ctors))
		for i, c := range t.Ctors {
			names[i] = p.ModuleNames[c.Name]
			if len(c.Fields) != 0 || c.FieldNames != nil {
				return fmt.Errorf("expected nullary %s constructor %s", domain.name, names[i])
			}
		}
		*domain.out = names
	}
	if _, err := tableCount(len(m.States), len(m.Events)); err != nil {
		return err
	}
	functions := make(map[string]*types.FuncInfo)
	for id, f := range p.Funcs {
		if p.Owners[id] == owner {
			functions[p.ModuleNames[id]] = f
		}
	}
	if !m.emitted && functions["step"] != nil {
		return errors.New("requirements must not supply step")
	}
	matches := func(t types.Type, want string) bool {
		t = types.Unalias(t)
		if want == "Bool" {
			return t == types.Bool
		}
		con, ok := t.(*types.TCon)
		return ok && con.Name == data[want].Name
	}
	var roots []string
	for _, role := range m.roles() {
		f := functions[role.name]
		if f == nil || f.Constant != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return fmt.Errorf("expected public monomorphic function %q in the machine package", role.name)
		}
		sig := f.Scheme.Type
		if !slices.EqualFunc(sig.Params, role.params, matches) || !matches(sig.Ret, role.result) {
			return fmt.Errorf("wrong signature: expected %s(%s) %s", role.name, strings.Join(role.params, ", "), role.result)
		}
		roots = append(roots, f.Name)
	}
	return laws.CheckModelDependencies(p, roots)
}

type transitionDirective struct {
	pos ast.Pos
	Answer
}

// Reject unrelated recipe directives before trying to bind history roles.
func transitionDirectives(comments []ast.Comment, emitted bool) ([]transitionDirective, error) {
	var rows []transitionDirective
	for _, c := range comments {
		text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if !strings.HasPrefix(text, "go4t:") {
			continue
		}
		fields := strings.Fields(text)
		if emitted || fields[0] != "go4t:transition" {
			return nil, fmt.Errorf("%s: unsupported machine directives: //%s", c.Pos, fields[0])
		}
		if c.Trailing {
			return nil, fmt.Errorf("%s: //go4t:transition directives must be standalone comments", c.Pos)
		}
		if len(fields) != 4 {
			return nil, fmt.Errorf("%s: expected //go4t:transition STATE EVENT NEXT", c.Pos)
		}
		rows = append(rows, transitionDirective{c.Pos, Answer{fields[1], fields[2], fields[3]}})
	}
	return rows, nil
}

// Bind source spellings against the checked enums, never compiler ordinals.
func (m *machineModel) bindTransitions(rows []transitionDirective) error {
	for _, d := range rows {
		state := slices.Index(m.States, d.State)
		event := slices.Index(m.Events, d.Event)
		next := slices.Index(m.States, d.Next)
		switch {
		case state < 0:
			return fmt.Errorf("%s: //go4t:transition: unknown State %q", d.pos, d.State)
		case event < 0:
			return fmt.Errorf("%s: //go4t:transition: unknown Event %q", d.pos, d.Event)
		case next < 0:
			return fmt.Errorf("%s: //go4t:transition: unknown next State %q", d.pos, d.Next)
		}
		if m.transitions == nil {
			m.transitions = make([]int, len(m.States)*len(m.Events))
			for i := range m.transitions {
				m.transitions[i] = -1
			}
		}
		row := state*len(m.Events) + event
		if prev := m.transitions[row]; prev >= 0 {
			kind := "duplicate"
			if prev != next {
				kind = "conflicting"
			}
			return fmt.Errorf("%s: %s //go4t:transition for (%s, %s)", d.pos, kind, d.State, d.Event)
		}
		m.transitions[row] = next
	}
	return nil
}

// CheckProgram proves the statements it is given. Also require one actual,
// unconditional step equation for every input, rather than counting laws.
func (m *machineModel) checkRowProofs() error {
	p := m.program
	seen := make([]bool, len(m.States)*len(m.Events))
	for _, decl := range p.Files[len(p.Files)-1].Decls {
		law, ok := decl.(*ast.LawDecl)
		if !ok {
			continue
		}
		proof := p.Proofs[law.Name].Decl
		if _, sample := proof.Body.(*ast.TSample); sample || proof.Implicit {
			return fmt.Errorf("expected an explicit proof for %s", law.Name)
		}
		call, ok := law.LHS.(*ast.Call)
		if !ok || len(call.Args) != 2 || law.Requires != nil || len(law.Params) != 0 || len(law.TParams) != 0 {
			return fmt.Errorf("expected an unconditional step equation for %s", law.Name)
		}
		fn, ok := call.Fn.(*ast.Ident)
		s, e := types.AnnOf(call.Args[0]), types.AnnOf(call.Args[1])
		if !ok || types.AnnOf(fn).Ref != types.RefFunc || p.ModuleNames[fn.Name] != "step" ||
			s.Ref != types.RefCtor || e.Ref != types.RefCtor || types.AnnOf(law.RHS).Ref != types.RefCtor {
			return fmt.Errorf("expected a concrete step equation for %s", law.Name)
		}
		index := s.Ctor.Index*len(m.Events) + e.Ctor.Index
		if seen[index] {
			return fmt.Errorf("duplicate step equation for row %d", index)
		}
		seen[index] = true
	}
	if i := slices.Index(seen, false); i >= 0 {
		return fmt.Errorf("missing step equation for row %d", i)
	}
	return nil
}
