package verification

import (
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
)

type historyField struct {
	name string
	cost uint64
}

type historyPlan struct {
	name, initial, update, valid, known string
	model                               progressPlan
	facts                               []historyField
}

func resolveHistory(req ReachRequest) (historyPlan, error) {
	var p historyPlan
	if len(req.Modules) == 0 || req.Program == nil || len(req.Program.Modules) == 0 {
		return p, errors.New("expected a checked history model")
	}
	entry := req.Modules[len(req.Modules)-1]
	if entry.Path != req.Program.Modules[len(req.Program.Modules)-1].Path {
		return p, errors.New("history directives and checked model must have the same entry module")
	}
	var shared progressPlan
	if err := readModelPlans(entry, "history", "", &shared, &conformancePlan{}, &abstractionPlan{}); err != nil {
		return p, err
	}
	if err := p.read(entry, req.Name); err != nil {
		return p, err
	}
	events, err := bindFiniteModel(req.Program, entry.Path, shared.Allowed,
		modelRole{shared.Enabled, 2, "Bool", nil}, modelRole{shared.Taken, 3, "Bool", nil})
	if err == nil {
		err = p.bind(req.Program, entry.Path)
	}
	if err != nil {
		return p, fmt.Errorf("history %s: %w", p.name, err)
	}
	p.model = progressPlan{Events: events, Allowed: shared.Allowed, Enabled: shared.Enabled, Taken: shared.Taken}
	return p, nil
}

// The shared reader owns standalone placement, file ownership and the
// common transition selectors. Bind only the history declaration here.
func (p *historyPlan) read(entry *ast.Module, requested string) error {
	seen := make(map[string]bool)
	for _, file := range entry.Files {
		for _, c := range file.Comments {
			line, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(c.Text, "//")), "go4t:")
			if !ok {
				continue
			}
			args := strings.Fields(line)
			switch args[0] {
			case "history":
				if p.name != "" {
					return fmt.Errorf("%s:%s: duplicate //go4t:history", file.Name, c.Pos)
				}
				if len(args) != 2 || !token.IsIdentifier(args[1]) || args[1] == "_" {
					return fmt.Errorf("%s:%s: expected //go4t:history NAME", file.Name, c.Pos)
				}
				p.name = args[1]
			case "memory":
				if p.initial != "" || len(args) != 4 {
					return fmt.Errorf("%s:%s: expected one //go4t:memory INITIAL UPDATE VALID", file.Name, c.Pos)
				}
				p.initial, p.update, p.valid = args[1], args[2], args[3]
			case "known":
				if p.known != "" || len(args) != 2 {
					return fmt.Errorf("%s:%s: expected one //go4t:known PREDICATE", file.Name, c.Pos)
				}
				p.known = args[1]
			case "fact":
				if len(args) != 3 {
					return fmt.Errorf("%s:%s: expected //go4t:fact FIELD COST", file.Name, c.Pos)
				}
				cost, err := strconv.ParseUint(args[2], 10, 64)
				if err != nil || cost == 0 {
					return fmt.Errorf("%s:%s: expected positive history fact cost", file.Name, c.Pos)
				}
				if seen[args[1]] {
					return fmt.Errorf("%s:%s: duplicate history fact %q", file.Name, c.Pos, args[1])
				}
				seen[args[1]] = true
				p.facts = append(p.facts, historyField{name: args[1], cost: cost})
			}
		}
	}
	if p.name == "" || p.initial == "" {
		return errors.New("history requires //go4t:history and //go4t:memory")
	}
	if p.name != requested {
		return fmt.Errorf("requested history %q, found %q", requested, p.name)
	}
	return nil
}

type historyRole struct {
	name, result string
	params       []string
}

func (p historyPlan) roles() []historyRole {
	edge := []string{"History", "State", "Event", "State"}
	roles := []historyRole{{p.initial, "History", nil}, {p.update, "History", edge}, {p.valid, "Bool", edge}}
	if p.known != "" {
		roles = append(roles, historyRole{p.known, "Bool", []string{"History"}})
	}
	for _, f := range p.facts {
		roles = append(roles, historyRole{f.name, "Bool", []string{"History", "State"}})
	}
	return roles
}

// History has a distinct canonical identity. Neither a same-shaped State nor
// an imported type with the same spelling may stand in for it.
func (p historyPlan) bind(prog *types.Program, owner string) error {
	data := make(map[string]*types.DataType)
	for id, typ := range prog.DataTypes {
		if prog.Owners[id] == owner {
			data[prog.ModuleNames[id]] = typ
		}
	}
	if !finiteProgressData(prog, data["History"], make(map[*types.DataType]bool)) {
		return errors.New("expected a finite comparable History: a nullary enum or named record of Bool, enums and records")
	}
	functions := make(map[string]*types.FuncInfo)
	for id, f := range prog.Funcs {
		if prog.Owners[id] == owner {
			functions[prog.ModuleNames[id]] = f
		}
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
	for _, role := range p.roles() {
		f := functions[role.name]
		if f == nil || strings.HasPrefix(role.name, "_") || f.Constant != nil || f.Decl.Extern != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return fmt.Errorf("expected public monomorphic function %q in the model package", role.name)
		}
		sig := f.Scheme.Type
		if !slices.EqualFunc(sig.Params, role.params, matches) || !matches(sig.Ret, role.result) {
			return fmt.Errorf("wrong signature: expected %s(%s) %s", role.name, strings.Join(role.params, ", "), role.result)
		}
		roots = append(roots, f.Name)
	}
	return laws.CheckModelDependencies(prog, roots)
}
