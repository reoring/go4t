package induction

import (
	"fmt"
	"go/token"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/types"
)

func resolveComposition(sys *System, name string) (compositionPlan, error) {
	var plan compositionPlan
	var source string
	for _, file := range sys.Modules[len(sys.Modules)-1].Files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			line, ok := strings.CutPrefix(text, "go4t:")
			if !ok {
				continue
			}
			if comment.Trailing {
				return compositionPlan{}, fmt.Errorf("%s:%s: composition directives must be standalone comments", file.Name, comment.Pos)
			}
			if source != "" && source != file.Name {
				return compositionPlan{}, fmt.Errorf("%s:%s: all composition directives must be in %s", file.Name, comment.Pos, source)
			}
			source = file.Name
			if err := plan.addDirective(line); err != nil {
				return compositionPlan{}, fmt.Errorf("%s:%s: %w", source, comment.Pos, err)
			}
		}
	}
	if plan.Name == "" {
		return compositionPlan{}, fmt.Errorf("missing //go4t:composition %s", name)
	}
	if plan.Name != name {
		return compositionPlan{}, fmt.Errorf("%s: requested composition %q, found %q", source, name, plan.Name)
	}
	if err := plan.checkBindings(sys); err != nil {
		return compositionPlan{}, fmt.Errorf("%s: composition %s: %w", source, name, err)
	}
	if err := plan.checkPredicates(sys); err != nil {
		return compositionPlan{}, fmt.Errorf("%s: composition %s: %w", source, name, err)
	}
	return plan, nil
}

func (p *compositionPlan) addDirective(line string) error {
	args := strings.Fields(line)
	if len(args) < 2 || line != strings.TrimSpace(line) {
		return fmt.Errorf("invalid composition directive //go4t:%s", line)
	}
	kind, names := args[0], args[1:]
	if kind != "composition" && p.Name == "" {
		return fmt.Errorf("expected //go4t:composition before //go4t:%s", kind)
	}
	switch kind {
	case "composition", "component":
		if len(names) != 1 || !token.IsIdentifier(names[0]) || names[0] == "_" {
			return fmt.Errorf("expected //go4t:%s NAME", kind)
		}
		if kind == "component" {
			p.Components = append(p.Components, component{Name: names[0]})
		} else if p.Name != "" {
			return fmt.Errorf("duplicate //go4t:composition")
		} else {
			p.Name = names[0]
		}
		return nil
	case "effect":
		if len(names) != 1 || p.Effect != "" || len(p.Components) != 0 {
			return fmt.Errorf("expected one //go4t:effect PREDICATE before components")
		}
		p.Effect = names[0]
		return nil
	}
	if len(p.Components) == 0 {
		return fmt.Errorf("expected //go4t:component before //go4t:%s", kind)
	}
	c := &p.Components[len(p.Components)-1]
	var list *[]string
	switch kind {
	case "owns":
		list = &c.Owns
	case "events":
		list = &c.Events
	case "guarantee":
		list = &c.Guarantees
	case "assume":
		list = &c.Assumes
	case "reads":
		list = &c.Reads
	default:
		return fmt.Errorf("unknown composition directive //go4t:%s", kind)
	}
	if *list != nil {
		return fmt.Errorf("component %s: duplicate //go4t:%s", c.Name, kind)
	}
	*list = names
	return nil
}

func (p *compositionPlan) checkBindings(sys *System) error {
	if len(p.Components) == 0 {
		return fmt.Errorf("expected at least one component")
	}
	components := make(map[string]bool, len(p.Components))
	providers := make(map[string]string)
	for i := range p.Components {
		c := &p.Components[i]
		if components[c.Name] {
			return fmt.Errorf("duplicate component %q", c.Name)
		}
		components[c.Name] = true
		if len(c.Owns) == 0 || len(c.Events) == 0 || len(c.Guarantees) == 0 {
			return fmt.Errorf("component %s requires owns, events and guarantee lists", c.Name)
		}
		for _, g := range c.Guarantees {
			if prev := providers[g]; prev != "" {
				return fmt.Errorf("duplicate providers for guarantee %q: %s and %s", g, prev, c.Name)
			}
			providers[g] = c.Name
		}
	}
	fields, err := p.partition("field", sys.Fields, func(c *component) []string { return c.Owns })
	if err != nil {
		return err
	}
	if _, err := p.partition("event", sys.Events, func(c *component) []string { return c.Events }); err != nil {
		return err
	}
	// Resolve only after collecting every provider. Mutual assumptions are
	// allowed, but a target or candidate is not an implicit guarantee.
	for i := range p.Components {
		c := &p.Components[i]
		if err := checkCompositionImports(c.Name, "assume", c.Assumes, providers); err != nil {
			return err
		}
		if err := checkCompositionImports(c.Name, "reads", c.Reads, fields); err != nil {
			return err
		}
	}
	return nil
}

func (p *compositionPlan) partition(kind string, domain []string, items func(*component) []string) (map[string]string, error) {
	owners := make(map[string]string, len(domain))
	for _, name := range domain {
		owners[name] = ""
	}
	for i := range p.Components {
		c := &p.Components[i]
		for _, name := range items(c) {
			prev, ok := owners[name]
			if !ok {
				return nil, fmt.Errorf("component %s: unknown %s %q", c.Name, kind, name)
			}
			if prev != "" {
				return nil, fmt.Errorf("duplicate owners for %s %q: %s and %s", kind, name, prev, c.Name)
			}
			owners[name] = c.Name
		}
	}
	for _, name := range domain {
		if owners[name] == "" {
			return nil, fmt.Errorf("missing owner for %s %q", kind, name)
		}
	}
	return owners, nil
}

func checkCompositionImports(component, kind string, names []string, providers map[string]string) error {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("component %s: duplicate %s name %q", component, kind, name)
		}
		seen[name] = true
		switch providers[name] {
		case "":
			return fmt.Errorf("component %s: no provider for //go4t:%s %s", component, kind, name)
		case component:
			return fmt.Errorf("component %s: //go4t:%s %s must refer to another component", component, kind, name)
		}
	}
	return nil
}

func (p *compositionPlan) checkPredicates(sys *System) error {
	prog := sys.Program
	owner := sys.Modules[len(sys.Modules)-1].Path
	functions := make(map[string]*types.FuncInfo)
	for id, f := range prog.Funcs {
		if prog.Owners[id] == owner {
			functions[prog.ModuleNames[id]] = f
		}
	}
	var roots []string
	resolve := func(name string, effect bool) error {
		f := functions[name]
		first, _ := utf8.DecodeRuneInString(name)
		if !unicode.IsLower(first) || f == nil || f.Constant != nil {
			return fmt.Errorf("expected public function %q in the model package", name)
		}
		if len(f.Scheme.TParams) != 0 || len(f.Scheme.Constraints) != 0 {
			return fmt.Errorf("%w: expected monomorphic function %q", ErrUnsupported, name)
		}
		sig := f.Scheme.Type
		state := prog.DataTypes["State"]
		if effect {
			if len(sig.Params) != 2 || !dataType(sig.Params[0], state) || !dataType(sig.Params[1], prog.DataTypes["Event"]) || types.Unalias(sig.Ret) != types.Bool {
				return fmt.Errorf("wrong signature for effect %s: expected (State, Event) Bool", name)
			}
		} else if len(sig.Params) != 1 || !dataType(sig.Params[0], state) || types.Unalias(sig.Ret) != types.Bool {
			return fmt.Errorf("wrong signature for guarantee %s: expected (State) Bool", name)
		}
		roots = append(roots, f.Name)
		return nil
	}
	for i := range p.Components {
		for _, g := range p.Components[i].Guarantees {
			if err := resolve(g, false); err != nil {
				return err
			}
		}
	}
	if p.Effect != "" {
		if err := resolve(p.Effect, true); err != nil {
			return err
		}
	}
	if err := laws.CheckModelDependencies(prog, roots); err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return nil
}
