package verification

import (
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/types"
	c "github.com/reoring/go4t/verify/conformance"
)

type conformancePlan struct {
	Name, Observe, Allowed, Effects, Cost string
	Events, Reads                         []string
	record                                string
	fields                                []observationField
	marks                                 map[string]string // source constructor -> Read or Effect
}

type observationField struct {
	name   string
	labels []string // nil for Bool
}

func resolveConformance(req ConformanceRequest) (conformancePlan, error) {
	var plan conformancePlan
	prog := req.Program
	if len(req.Modules) == 0 || prog == nil || len(prog.Modules) == 0 {
		return plan, errors.New("expected a checked conformance model")
	}
	entry := req.Modules[len(req.Modules)-1]
	if entry.Path != prog.Modules[len(prog.Modules)-1].Path {
		return plan, errors.New("conformance directives and checked model must have the same entry module")
	}
	for _, mod := range prog.Modules {
		if strings.HasPrefix(mod.ImportPath, "go:") {
			return plan, errors.New("conformance cannot attribute external Go imports")
		}
	}
	if err := readModelDirectives(entry, "conformance", req.Name, &progressPlan{}, &plan); err != nil {
		return conformancePlan{}, err
	}
	if plan.Reads != nil && plan.Effects == "" {
		return conformancePlan{}, errors.New("//go4t:reads requires //go4t:effects")
	}
	events, err := bindFiniteModel(prog, entry.Path, plan.Allowed,
		modelRole{plan.Observe, 1, "Observation", func(t types.Type) error { return plan.bindObservation(prog, t) }},
		modelRole{plan.Effects, 3, "List[Effect]", func(t types.Type) error { return plan.bindEffects(prog, t) }},
		modelRole{plan.Cost, 3, "Int", nil})
	if err != nil {
		return conformancePlan{}, fmt.Errorf("conformance %s: %w", plan.Name, err)
	}
	plan.Events = events
	return plan, nil
}

func conformanceData(prog *types.Program, t types.Type) *types.DataType {
	con, ok := types.Unalias(t).(*types.TCon)
	if !ok {
		return nil
	}
	data := prog.DataTypes[con.Name]
	if _, handle := prog.ForeignHandleKeys[con.Name]; handle || data == nil || len(data.TParams) != 0 || len(data.Ctors) == 0 {
		return nil
	}
	return data
}

// Use canonical identities to follow imported types, but only constructor
// spellings from the source language may appear in a trace.
func conformanceEnum(prog *types.Program, t types.Type) []string {
	data := conformanceData(prog, t)
	if data == nil {
		return nil
	}
	labels := make([]string, len(data.Ctors))
	for i, ctor := range data.Ctors {
		labels[i] = prog.ModuleNames[ctor.Name]
		if len(ctor.Fields) != 0 || ctor.FieldNames != nil || labels[i] == "" {
			return nil
		}
	}
	return labels
}

func (p *conformancePlan) bindObservation(prog *types.Program, t types.Type) error {
	data := conformanceData(prog, t)
	if data == nil || len(data.Ctors) != 1 || len(data.Ctors[0].Fields) == 0 || len(data.Ctors[0].FieldNames) != len(data.Ctors[0].Fields) {
		return errors.New("expected a nonempty flat named record")
	}
	// Only entry types have an unqualified key in the export table.
	if prog.Owners[data.Name] == prog.Modules[len(prog.Modules)-1].Path {
		p.record = prog.ModuleNames[data.Name]
	}
	ctor := data.Ctors[0]
	p.fields = make([]observationField, len(ctor.Fields))
	for i, field := range ctor.Fields {
		name := ctor.FieldNames[i]
		if strings.HasPrefix(name, "_") {
			return fmt.Errorf("expected public observation field %s", name)
		}
		p.fields[i].name = name
		if types.Unalias(field) != types.Bool {
			labels := conformanceEnum(prog, field)
			if labels == nil {
				return fmt.Errorf("expected Bool or a nullary enum for observation field %s", name)
			}
			p.fields[i].labels = labels
		}
	}
	return nil
}

func (p *conformancePlan) bindEffects(prog *types.Program, t types.Type) error {
	app, ok := t.(*types.TApp)
	if !ok || len(app.Args) != 1 {
		return errors.New("expected a list of nullary enum values")
	}
	head, _ := types.Unalias(app.Fun).(*types.TCon)
	if head == nil || head.Name != "List" {
		return errors.New("expected a list of nullary enum values")
	}
	labels := conformanceEnum(prog, app.Args[0])
	if labels == nil {
		return errors.New("expected a nullary Effect enum")
	}
	p.marks = make(map[string]string, len(labels))
	for _, label := range labels {
		p.marks[label] = c.Effect
	}
	for _, label := range p.Reads {
		switch p.marks[label] {
		case "":
			return fmt.Errorf("unknown effect %q in //go4t:reads", label)
		case c.Read:
			return fmt.Errorf("duplicate effect %q in //go4t:reads", label)
		}
		p.marks[label] = c.Read
	}
	return nil
}
