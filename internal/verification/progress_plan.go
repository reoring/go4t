package verification

import (
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
)

func resolveProgress(req ProgressRequest) (progressPlan, error) {
	if len(req.Modules) == 0 || req.Program == nil || len(req.Program.Modules) == 0 {
		return progressPlan{}, fmt.Errorf("expected a checked progress model")
	}
	entry := req.Modules[len(req.Modules)-1]
	if entry.Path != req.Program.Modules[len(req.Program.Modules)-1].Path {
		return progressPlan{}, fmt.Errorf("progress directives and checked model must have the same entry module")
	}
	var plan progressPlan
	if err := plan.readDirectives(entry, req.Name); err != nil {
		return progressPlan{}, err
	}
	if err := plan.bindModel(req.Program, entry.Path); err != nil {
		return progressPlan{}, fmt.Errorf("progress %s: %w", plan.Name, err)
	}
	return plan, nil
}

func (p *progressPlan) readDirectives(entry *ast.Module, requested string) error {
	selectors := map[string]*string{
		"progress": &p.Name, "when": &p.Trigger, "eventually": &p.Goal,
		"allowed": &p.Allowed, "enabled": &p.Enabled, "taken": &p.Taken,
	}
	lists := map[string]*[]string{"weak": &p.Declared.Weak, "strong": &p.Declared.Strong, "candidates": &p.Candidates}
	var source *ast.File
	for _, file := range entry.Files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			line, ok := strings.CutPrefix(text, "go4t:")
			if !ok {
				continue
			}
			if comment.Trailing {
				return fmt.Errorf("%s:%s: progress directives must be standalone comments", file.Name, comment.Pos)
			}
			if source != nil && source != file {
				return fmt.Errorf("%s:%s: all progress directives must be in %s", file.Name, comment.Pos, source.Name)
			}
			source = file
			args := strings.Fields(line)
			if len(args) < 2 || line != strings.TrimSpace(line) {
				return fmt.Errorf("%s:%s: invalid progress directive //go4t:%s", file.Name, comment.Pos, line)
			}
			kind, names := args[0], args[1:]
			sel, list := selectors[kind], lists[kind]
			switch {
			case sel == nil && list == nil:
				return fmt.Errorf("%s:%s: unknown progress directive //go4t:%s", file.Name, comment.Pos, kind)
			case kind != "progress" && p.Name == "":
				return fmt.Errorf("%s:%s: expected //go4t:progress before //go4t:%s", file.Name, comment.Pos, kind)
			case sel != nil && *sel != "" || list != nil && *list != nil:
				return fmt.Errorf("%s:%s: duplicate //go4t:%s", file.Name, comment.Pos, kind)
			case list != nil:
				*list = names
			// Only the plan name is free-standing. Selectors must resolve to
			// actual source declarations, which can use Go keywords.
			case len(names) != 1 || kind == "progress" && (!token.IsIdentifier(names[0]) || names[0] == "_"):
				return fmt.Errorf("%s:%s: invalid progress directive //go4t:%s", file.Name, comment.Pos, line)
			default:
				*sel = names[0]
			}
		}
	}
	for _, kind := range []string{"progress", "when", "eventually"} {
		if *selectors[kind] == "" {
			return fmt.Errorf("missing //go4t:%s in progress plan", kind)
		}
	}
	if p.Name != requested {
		return fmt.Errorf("%s: requested progress %q, found %q", source.Name, requested, p.Name)
	}
	return nil
}

func (p *progressPlan) bindModel(prog *types.Program, owner string) error {
	// Shadowing a prelude declaration can qualify its internal name. Resolve
	// entry spellings first, then use only canonical identities for types and roots.
	var state, event *types.DataType
	for id, data := range prog.DataTypes {
		if prog.Owners[id] != owner {
			continue
		}
		switch prog.ModuleNames[id] {
		case "State":
			state = data
		case "Event":
			event = data
		}
	}
	if !finiteProgressData(prog, state, make(map[*types.DataType]bool)) {
		return fmt.Errorf("expected a finite comparable State: a nullary enum or named record of Bool, enums and records")
	}
	if event == nil || len(event.TParams) != 0 || len(event.Ctors) == 0 {
		return fmt.Errorf("expected a nonempty monomorphic Event enum")
	}
	if _, handle := prog.ForeignHandleKeys[event.Name]; handle {
		return fmt.Errorf("expected an Event enum, not a foreign handle")
	}
	p.Events = make([]string, len(event.Ctors))
	for i, ctor := range event.Ctors {
		p.Events[i] = prog.ModuleNames[ctor.Name]
		if len(ctor.Fields) != 0 {
			return fmt.Errorf("expected nullary Event constructor %s", p.Events[i])
		}
	}
	if err := p.orderActions(); err != nil {
		return err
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
		return ok && (want == "State" && con.Name == state.Name || want == "Event" && con.Name == event.Name)
	}
	params := []string{"State", "Event", "State"}
	roles := []struct {
		name   string
		arity  int
		result string
	}{
		{"initial", 0, "State"}, {"step", 2, "State"},
		{p.Trigger, 1, "Bool"}, {p.Goal, 1, "Bool"},
		{p.Allowed, 2, "Bool"}, {p.Enabled, 2, "Bool"}, {p.Taken, 3, "Bool"},
	}
	roots := make([]string, 0, len(roles))
	for _, role := range roles {
		if role.name == "" {
			continue
		}
		f := functions[role.name]
		if f == nil || strings.HasPrefix(role.name, "_") || f.Constant != nil || f.Decl.Extern != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return fmt.Errorf("expected public monomorphic function %q in the model package", role.name)
		}
		sig, want := f.Scheme.Type, params[:role.arity]
		if !slices.EqualFunc(sig.Params, want, matches) || !matches(sig.Ret, role.result) {
			return fmt.Errorf("wrong signature: expected %s(%s) %s", role.name, strings.Join(want, ", "), role.result)
		}
		roots = append(roots, f.Name)
	}
	return laws.CheckModelDependencies(prog, roots)
}

// Only value mirrors with finite structural equality can be graph keys. Mark
// unfinished records false to reject cycles and memoize shared subrecords.
func finiteProgressData(prog *types.Program, data *types.DataType, checked map[*types.DataType]bool) bool {
	if data == nil || len(data.TParams) != 0 || len(data.Ctors) == 0 {
		return false
	}
	if _, handle := prog.ForeignHandleKeys[data.Name]; handle {
		return false
	}
	if valid, seen := checked[data]; seen {
		return valid
	}
	checked[data] = false
	for _, ctor := range data.Ctors {
		if len(ctor.Fields) == 0 {
			continue
		}
		if len(data.Ctors) != 1 || len(ctor.FieldNames) != len(ctor.Fields) {
			return false
		}
		for _, field := range ctor.Fields {
			con, ok := types.Unalias(field).(*types.TCon)
			if !ok || con != types.Bool && !finiteProgressData(prog, prog.DataTypes[con.Name], checked) {
				return false
			}
		}
	}
	checked[data] = true
	return true
}

func (p *progressPlan) orderActions() error {
	const (
		weak = 1 << iota
		strong
		candidate
	)
	selected := make(map[string]uint8, len(p.Events))
	for _, name := range p.Events {
		selected[name] = 0
	}
	implicit := p.Candidates == nil
	all := implicit && p.Declared.Weak == nil && p.Declared.Strong == nil
	for _, list := range []struct {
		kind  string
		bit   uint8
		names *[]string
	}{
		{"weak", weak, &p.Declared.Weak}, {"strong", strong, &p.Declared.Strong}, {"candidates", candidate, &p.Candidates},
	} {
		for _, name := range *list.names {
			bits, ok := selected[name]
			switch {
			case !ok:
				return fmt.Errorf("unknown event %q in //go4t:%s", name, list.kind)
			case bits&list.bit != 0:
				return fmt.Errorf("duplicate event %q in //go4t:%s", name, list.kind)
			case list.bit == strong && bits&weak != 0:
				return fmt.Errorf("event %q appears in both //go4t:weak and //go4t:strong", name)
			}
			selected[name] = bits | list.bit
		}
		*list.names = (*list.names)[:0]
	}
	// Bound the union, not the alphabet. Explicit candidates need not include
	// the declared actions; implicit candidates include every tracked action.
	tracked := 0
	for _, name := range p.Events {
		bits := selected[name]
		if bits == 0 && !all {
			continue
		}
		tracked++
		if tracked > 64 {
			return fmt.Errorf("expected at most 64 distinct tracked actions")
		}
		if bits&weak != 0 {
			p.Declared.Weak = append(p.Declared.Weak, name)
		}
		if bits&strong != 0 {
			p.Declared.Strong = append(p.Declared.Strong, name)
		}
		if implicit || bits&candidate != 0 {
			p.Candidates = append(p.Candidates, name)
		}
	}
	return nil
}
