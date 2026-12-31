package verification

import (
	"errors"
	"fmt"
	"go/token"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/verify/guidance"
)

type simulationPlan struct {
	Invariant string
	Events    []string
	Actions   []scheduledAction
	// Guidance controls exploration, not replay of an individual schedule.
	Goals []guidance.Goal `json:"-"`
}

// A guide is local to an entry file, whether it scores a property input
// or a scheduled state. The caller binds functions to that specific domain.
func guideGoals(entry *ast.Module, name string) ([]guidance.Goal, error) {
	var selected []guidance.Goal
	for _, file := range entry.Files {
		var comments []string
		for _, c := range file.Comments {
			fields := strings.Fields(strings.TrimPrefix(c.Text, "//"))
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case "go4t:guide", "go4t:target", "go4t:maximize", "go4t:minimize":
				if c.Trailing {
					return nil, fmt.Errorf("%s:%s: guide directives must be standalone comments", file.Name, c.Pos)
				}
				comments = append(comments, c.Text)
			}
		}
		goals, err := guidance.Parse(comments, name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		if len(goals) != 0 {
			if selected != nil {
				return nil, fmt.Errorf("duplicate guide %s", name)
			}
			selected = goals
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("missing //go4t:guide %s", name)
	}
	return selected, nil
}

func resolveSimulation(req SimulationRequest, guide string) (simulationPlan, error) {
	var shared progressPlan
	var selected simulationPlan
	entry := req.Modules[len(req.Modules)-1]
	if err := readModelPlans(entry, "scenario", "", &shared, &conformancePlan{}, &abstractionPlan{}); err != nil {
		return selected, err
	}
	if shared.Allowed != "" || shared.Taken != "" || shared.Enabled != "" {
		return selected, errors.New("simulation does not support //go4t:allowed, //go4t:taken or //go4t:enabled")
	}
	// readModelPlans has checked standalone comments and same-file headers.
	// Each scenario is a flat set of one-shot releases on a single clock.
	seen := make(map[string]bool)
	for _, file := range entry.Files {
		var name string
		var ids map[string]bool
		for _, c := range file.Comments {
			line, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(c.Text, "//")), "go4t:")
			if !ok {
				continue
			}
			args := strings.Fields(line)
			switch args[0] {
			case "scenario":
				if len(args) > 3 || !token.IsIdentifier(args[1]) || args[1] == "_" {
					return selected, fmt.Errorf("%s:%s: expected //go4t:scenario NAME [INVARIANT]", file.Name, c.Pos)
				}
				name = args[1]
				if seen[name] {
					return selected, fmt.Errorf("duplicate scenario %q", name)
				}
				seen[name] = true
				ids = make(map[string]bool)
				if name == req.Options.Scenario {
					selected.Invariant = "safe"
					if len(args) == 3 {
						selected.Invariant = args[2]
					}
				}
			case "at":
				at, err := strconv.ParseInt(args[1], 10, 64)
				if err != nil || at < 0 || len(args) != 4 && (len(args) != 5 || args[4] != "fault") || !token.IsIdentifier(args[2]) || args[2] == "_" {
					return selected, fmt.Errorf("%s:%s: expected //go4t:at TICK ID EVENT [fault] with nonnegative time", file.Name, c.Pos)
				}
				if ids[args[2]] {
					return selected, fmt.Errorf("duplicate action %q in scenario %q", args[2], name)
				}
				ids[args[2]] = true
				if name == req.Options.Scenario {
					selected.Actions = append(selected.Actions, scheduledAction{At: at, ID: args[2], Event: args[3], Fault: len(args) == 5})
				}
			}
		}
	}
	if selected.Invariant == "" {
		return selected, fmt.Errorf("missing //go4t:scenario %s", req.Options.Scenario)
	}
	if len(selected.Actions) == 0 {
		return selected, errors.New("expected at least one //go4t:at action")
	}
	roles := []modelRole{{selected.Invariant, 1, "Bool", nil}}
	if guide != "" {
		goals, err := guideGoals(entry, guide)
		if err != nil {
			return selected, err
		}
		selected.Goals = goals
		for _, goal := range goals {
			result := "Int"
			if goal.Kind == "target" {
				result = "Bool"
			}
			roles = append(roles, modelRole{goal.Name, 1, result, nil})
		}
	}
	events, err := bindModel(req.Program, entry.Path, "", false, roles...)
	if err != nil {
		return selected, err
	}
	selected.Events = events
	indices := make(map[string]int, len(events))
	for i, event := range events {
		indices[event] = i
	}
	for i, a := range selected.Actions {
		index, ok := indices[a.Event]
		if !ok {
			return selected, fmt.Errorf("unknown event %q for action %q", a.Event, a.ID)
		}
		selected.Actions[i].Index = index
	}
	return selected, nil
}
