package verification

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/reoring/go4t/types"
	a "github.com/reoring/go4t/verify/abstraction"
	c "github.com/reoring/go4t/verify/conformance"
)

// Only Plan crosses the private driver boundary. Function bindings and the
// concrete state schema always come from the checked entry module.
type abstractionPlan struct {
	a.Plan
	Events      []string
	progress    progressPlan
	conformance conformancePlan
	facts       *types.Program
}

func (p *abstractionPlan) selected() bool {
	return len(p.Invariants) != 0 || p.Conformance != "" || p.Progress != ""
}

func (p *abstractionPlan) addSelector(kind string, names []string) error {
	if kind == "explain" {
		if len(names) != 3 || names[1] == names[2] {
			return errors.New("invalid //go4t:explain: expected EVENT ATTEMPT REJECTION with distinct marks")
		}
		x := a.ExplanationRequest{Event: names[0], Attempt: names[1], Reject: names[2]}
		if slices.Contains(p.Explain, x) {
			return fmt.Errorf("duplicate //go4t:explain %s", strings.Join(names, " "))
		}
		p.Explain = append(p.Explain, x)
		return nil
	}
	if len(names) != 1 || names[0] == "" {
		return fmt.Errorf("invalid //go4t:%s: expected one name", kind)
	}
	list := &p.Invariants
	if kind == "predicate" {
		list = &p.Predicates
	}
	if slices.Contains(*list, names[0]) {
		return fmt.Errorf("duplicate //go4t:%s %s", kind, names[0])
	}
	*list = append(*list, names[0])
	return nil
}

// ResolveAbstraction binds only the independently requested selectors. It
// never takes a schema, predicate, fairness assumption or selector from Check.
func ResolveAbstraction(req AbstractionRequest) (a.Plan, error) {
	plan, err := resolveAbstraction(req)
	return plan.Plan, err
}

func resolveAbstraction(req AbstractionRequest) (abstractionPlan, error) {
	prog := req.Program
	if len(req.Modules) == 0 || prog == nil || len(prog.Modules) == 0 {
		return abstractionPlan{}, errors.New("expected a checked abstraction model")
	}
	entry := req.Modules[len(req.Modules)-1]
	if entry.Path != prog.Modules[len(prog.Modules)-1].Path {
		return abstractionPlan{}, errors.New("abstraction directives and checked model must have the same entry module")
	}
	for _, mod := range prog.Modules {
		if strings.HasPrefix(mod.ImportPath, "go:") {
			return abstractionPlan{}, errors.New("abstraction cannot attribute external Go imports")
		}
	}
	want := req.Request.Plan
	var p abstractionPlan
	if err := readModelPlans(entry, "abstraction", want.Name, &p.progress, &p.conformance, &p); err != nil {
		return abstractionPlan{}, err
	}
	if want.Name == "" {
		// An explicit selection does not inherit a named plan's diagnostics.
		p.Plan = a.Plan{Progress: want.Progress, Conformance: want.Conformance}
		for _, name := range want.Invariants {
			if err := p.addSelector("preserve-invariant", []string{name}); err != nil {
				return abstractionPlan{}, err
			}
		}
	} else if len(want.Invariants) != 0 || want.Progress != "" || want.Conformance != "" {
		return abstractionPlan{}, errors.New("cannot combine --plan with --preserve-* selectors")
	}
	p.Auto = want.Auto
	if !p.selected() {
		return abstractionPlan{}, errors.New("expected at least one abstraction preservation selector")
	}
	if err := p.bind(prog, entry.Path); err != nil {
		return abstractionPlan{}, fmt.Errorf("abstraction: %w", err)
	}
	if check := req.Request.Check; check != nil && !reflect.DeepEqual(check.Plan, p.Plan) {
		return abstractionPlan{}, errors.New("artifact preservation plan differs from the requested plan")
	}
	if req.Request.Progress != nil && p.Progress == "" {
		return abstractionPlan{}, errors.New("abstraction does not preserve progress")
	}
	return p, nil
}

func (p *abstractionPlan) bind(prog *types.Program, owner string) error {
	// Validate the selected roots together, including the guard even when it
	// was declared in a plan whose observations were not selected.
	var roles []modelRole
	for _, names := range [][]string{p.Invariants, p.Predicates} {
		for _, name := range names {
			roles = append(roles, modelRole{name, 1, "Bool", nil})
		}
	}
	pr, cf := &p.progress, &p.conformance
	if p.Progress == "" {
		*pr = progressPlan{Allowed: pr.Allowed}
	} else {
		if pr.Name != p.Progress {
			return fmt.Errorf("requested progress %q, found %q", p.Progress, pr.Name)
		}
		roles = append(roles, modelRole{pr.Trigger, 1, "Bool", nil}, modelRole{pr.Goal, 1, "Bool", nil},
			modelRole{pr.Enabled, 2, "Bool", nil}, modelRole{pr.Taken, 3, "Bool", nil})
	}
	if p.Conformance == "" {
		*cf = conformancePlan{}
	} else {
		if cf.Name != p.Conformance {
			return fmt.Errorf("requested conformance %q, found %q", p.Conformance, cf.Name)
		}
		if cf.Reads != nil && cf.Effects == "" {
			return errors.New("//go4t:reads requires //go4t:effects")
		}
		roles = append(roles,
			modelRole{cf.Observe, 1, "Observation", func(t types.Type) error { return cf.bindObservation(prog, t) }},
			modelRole{cf.Effects, 3, "List[Effect]", func(t types.Type) error {
				if err := cf.bindEffects(prog, t); err != nil {
					return err
				}
				// The schema includes even constructors absent on reachable edges.
				p.Effects = conformanceEnum(prog, t.(*types.TApp).Args[0])
				for _, name := range p.Effects {
					if cf.marks[name] == c.Read {
						p.Reads = append(p.Reads, name)
					}
				}
				return nil
			}}, modelRole{cf.Cost, 3, "Int", nil})
	}
	events, err := bindFiniteModel(prog, owner, pr.Allowed, roles...)
	if err != nil {
		return err
	}
	p.Events = events
	if p.Progress != "" {
		pr.Events = events
		if err := pr.orderActions(); err != nil {
			return err
		}
		p.Fairness, p.Candidates = pr.Declared, pr.Candidates
	}
	p.Cost = cf.Cost != ""
	for _, field := range cf.fields {
		p.Fields = append(p.Fields, a.Field{Name: field.name, Values: field.labels})
	}
	for _, x := range p.Explain {
		if !slices.Contains(events, x.Event) {
			return fmt.Errorf("unknown event %q in //go4t:explain", x.Event)
		}
		if cf.Effects == "" {
			return errors.New("//go4t:explain requires preserved conformance with //go4t:effects")
		}
		for _, mark := range []string{x.Attempt, x.Reject} {
			if cf.marks[mark] == "" {
				return fmt.Errorf("unknown effect %q in //go4t:explain", mark)
			}
		}
	}
	if p.Auto || len(p.Explain) != 0 || len(p.Predicates) != 0 {
		p.facts = prog
	}
	return nil
}
