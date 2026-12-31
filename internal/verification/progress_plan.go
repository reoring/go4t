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
	if err := readModelDirectives(entry, "progress", req.Name, &plan, &conformancePlan{}); err != nil {
		return progressPlan{}, err
	}
	events, err := bindFiniteModel(req.Program, entry.Path, plan.Allowed,
		modelRole{plan.Trigger, 1, "Bool", nil}, modelRole{plan.Goal, 1, "Bool", nil},
		modelRole{plan.Enabled, 2, "Bool", nil}, modelRole{plan.Taken, 3, "Bool", nil})
	if err == nil {
		plan.Events = events
		err = plan.orderActions()
	}
	if err != nil {
		return progressPlan{}, fmt.Errorf("progress %s: %w", plan.Name, err)
	}
	return plan, nil
}

func readModelDirectives(entry *ast.Module, mode, requested string, p *progressPlan, c *conformancePlan) error {
	return readModelPlans(entry, mode, requested, p, c, &abstractionPlan{})
}

// Each plan lives in one entry file. All use the very same edge guard,
// regardless of which plan declares it or which plan is being executed.
func readModelPlans(entry *ast.Module, mode, requested string, p *progressPlan, c *conformancePlan, ab *abstractionPlan) error {
	selectors := map[string]*string{
		"progress": &p.Name, "when": &p.Trigger, "eventually": &p.Goal,
		"allowed": &p.Allowed, "enabled": &p.Enabled, "taken": &p.Taken,
		"conformance": &c.Name, "observe": &c.Observe, "effects": &c.Effects, "cost": &c.Cost,
		"abstraction": &ab.Name, "preserve-conformance": &ab.Conformance, "preserve-progress": &ab.Progress,
	}
	lists := map[string]*[]string{
		"weak": &p.Declared.Weak, "strong": &p.Declared.Strong, "candidates": &p.Candidates, "reads": &c.Reads,
	}
	source := make(map[string]*ast.File)
	for _, file := range entry.Files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			line, ok := strings.CutPrefix(text, "go4t:")
			if !ok {
				continue
			}
			if comment.Trailing {
				return fmt.Errorf("%s:%s: %s directives must be standalone comments", file.Name, comment.Pos, mode)
			}
			args := strings.Fields(line)
			if len(args) < 2 || line != strings.TrimSpace(line) {
				return fmt.Errorf("%s:%s: invalid %s directive //go4t:%s", file.Name, comment.Pos, mode, line)
			}
			kind, names := args[0], args[1:]
			sel, list := selectors[kind], lists[kind]
			group := "progress"
			repeat := false
			switch kind {
			case "property", "campaign", "check", "guide", "target", "maximize", "minimize":
				// Test and guide declarations never change transition legality.
				continue
			case "history", "reach", "scenario":
				// The owning command binds these declarations. Track their
				// files here so a shared edge predicate is never ignored.
				source[kind] = file
				continue
			case "memory", "known", "fact":
				if source["history"] != file {
					return fmt.Errorf("%s:%s: expected //go4t:history before //go4t:%s", file.Name, comment.Pos, kind)
				}
				continue
			case "reachable", "unreachable", "always", "alwaysOrUnreachable", "sometimes", "occurs", "at":
				header := "reach"
				if kind == "at" {
					header = "scenario"
				}
				if source[header] != file {
					return fmt.Errorf("%s:%s: expected //go4t:%s before //go4t:%s", file.Name, comment.Pos, header, kind)
				}
				continue
			case "taken", "enabled":
				if source["progress"] != file {
					switch {
					case source["reach"] == file:
						group = "reach"
					case source["history"] == file:
						group = "history"
					}
				}
			case "conformance", "observe", "effects", "reads", "cost":
				group = "conformance"
			case "preserve-invariant", "predicate", "explain":
				repeat = true
				fallthrough
			case "abstraction", "preserve-conformance", "preserve-progress":
				group = "abstraction"
			case "allowed":
				switch {
				case source["conformance"] == file:
					group = "conformance"
				case source["progress"] == file:
					group = "progress"
				case source["abstraction"] == file:
					group = "abstraction"
				case source["reach"] == file:
					group = "reach"
				case source["history"] == file:
					group = "history"
				case source["scenario"] == file:
					group = "scenario"
				case mode == "abstraction" && requested == "":
					// An inline invariant-only profile has no plan header.
					group = "allowed"
				case source["progress"] == nil && mode == "conformance":
					group = "conformance"
				}
			}
			switch {
			case sel == nil && list == nil && !repeat:
				return fmt.Errorf("%s:%s: unknown %s directive //go4t:%s", file.Name, comment.Pos, mode, kind)
			case source[group] != nil && source[group] != file:
				return fmt.Errorf("%s:%s: all %s directives must be in %s", file.Name, comment.Pos, group, source[group].Name)
			case kind != group && source[group] == nil:
				return fmt.Errorf("%s:%s: expected //go4t:%s before //go4t:%s", file.Name, comment.Pos, group, kind)
			case repeat:
				if err := ab.addSelector(kind, names); err != nil {
					return fmt.Errorf("%s:%s: %w", file.Name, comment.Pos, err)
				}
			case sel != nil && *sel != "" || list != nil && *list != nil:
				return fmt.Errorf("%s:%s: duplicate //go4t:%s", file.Name, comment.Pos, kind)
			case list != nil:
				*list = names
			// Only the plan name is free-standing. Selectors must resolve to
			// actual source declarations, which can use Go keywords.
			case len(names) != 1 || kind == group && kind != "allowed" && (!token.IsIdentifier(names[0]) || names[0] == "_"):
				return fmt.Errorf("%s:%s: invalid %s directive //go4t:%s", file.Name, comment.Pos, group, line)
			default:
				*sel = names[0]
			}
			source[group] = file
		}
	}
	for _, required := range [][]string{{"progress", "when", "eventually"}, {"conformance", "observe"}} {
		group := required[0]
		if group != mode && source[group] == nil {
			continue
		}
		for _, kind := range required {
			if *selectors[kind] == "" {
				return fmt.Errorf("missing //go4t:%s in %s plan", kind, group)
			}
		}
	}
	if ab.Name != "" && !ab.selected() {
		return fmt.Errorf("missing //go4t:preserve-* in abstraction plan")
	}
	c.Allowed = p.Allowed
	if requested == "" && (mode == "abstraction" || mode == "reach" || mode == "scenario" || mode == "history") {
		return nil
	}
	if source[mode] == nil {
		return fmt.Errorf("missing //go4t:%s in %s plan", mode, mode)
	}
	if name := *selectors[mode]; name != requested {
		return fmt.Errorf("%s: requested %s %q, found %q", source[mode].Name, mode, requested, name)
	}
	return nil
}

type modelRole struct {
	name   string
	arity  int
	result string
	bind   func(types.Type) error // plan-specific result shape, if any
}

func bindFiniteModel(prog *types.Program, owner, allowed string, extra ...modelRole) ([]string, error) {
	return bindModel(prog, owner, allowed, true, extra...)
}

// A bounded execution can carry Int or String even though exhaustively
// exploring such a model is outside the finite progress profile.
func bindModel(prog *types.Program, owner, allowed string, finite bool, extra ...modelRole) ([]string, error) {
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
	if finite && !finiteProgressData(prog, state, make(map[*types.DataType]bool)) {
		return nil, fmt.Errorf("expected a finite comparable State: a nullary enum or named record of Bool, enums and records")
	}
	if state == nil || len(state.TParams) != 0 || len(state.Ctors) == 0 {
		return nil, fmt.Errorf("expected a concrete State type")
	}
	if event == nil || len(event.TParams) != 0 || len(event.Ctors) == 0 {
		return nil, fmt.Errorf("expected a nonempty monomorphic Event enum")
	}
	if _, handle := prog.ForeignHandleKeys[event.Name]; handle {
		return nil, fmt.Errorf("expected an Event enum, not a foreign handle")
	}
	events := make([]string, len(event.Ctors))
	for i, ctor := range event.Ctors {
		events[i] = prog.ModuleNames[ctor.Name]
		if len(ctor.Fields) != 0 || ctor.FieldNames != nil {
			return nil, fmt.Errorf("expected nullary Event constructor %s", events[i])
		}
	}

	functions := make(map[string]*types.FuncInfo)
	for id, f := range prog.Funcs {
		if prog.Owners[id] == owner {
			functions[prog.ModuleNames[id]] = f
		}
	}
	matches := func(t types.Type, want string) bool {
		t = types.Unalias(t)
		switch want {
		case "Bool":
			return t == types.Bool
		case "Int":
			return t == types.Int
		}
		con, ok := t.(*types.TCon)
		return ok && (want == "State" && con.Name == state.Name || want == "Event" && con.Name == event.Name)
	}
	params := []string{"State", "Event", "State"}
	roles := append([]modelRole{
		{"initial", 0, "State", nil}, {"step", 2, "State", nil}, {allowed, 2, "Bool", nil},
	}, extra...)
	roots := make([]string, 0, len(roles))
	for _, role := range roles {
		if role.name == "" {
			continue
		}
		f := functions[role.name]
		if f == nil || strings.HasPrefix(role.name, "_") || f.Constant != nil || f.Decl.Extern != nil || len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return nil, fmt.Errorf("expected public monomorphic function %q in the model package", role.name)
		}
		sig, want := f.Scheme.Type, params[:role.arity]
		if !finite && role.name == "initial" && !linearState(prog, sig.Ret, make(map[*types.DataType]bool)) {
			return nil, fmt.Errorf("expected a comparable State of Bool, Int, String, enums and nonrecursive records")
		}
		if !slices.EqualFunc(sig.Params, want, matches) || role.bind == nil && !matches(sig.Ret, role.result) {
			return nil, fmt.Errorf("wrong signature: expected %s(%s) %s", role.name, strings.Join(want, ", "), role.result)
		}
		if role.bind != nil {
			if err := role.bind(types.Unalias(sig.Ret)); err != nil {
				return nil, fmt.Errorf("expected %s(%s) %s: %w", role.name, strings.Join(want, ", "), role.result, err)
			}
		}
		roots = append(roots, f.Name)
	}
	return events, laws.CheckModelDependencies(prog, roots)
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
