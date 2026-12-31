package verification

import (
	"errors"
	"fmt"
	"go/token"
	"strings"

	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/guidance"
)

type campaignPlan struct {
	propertyPlan // the first check supplies the parameter tuple and draw sites
	checks       []string
	goals        []guidance.Goal
	coverage     bool
}

func resolveCampaign(p *types.Program, opts CampaignOptions) (campaignPlan, error) {
	var plan campaignPlan
	if p == nil || len(p.Modules) == 0 {
		return plan, errors.New("expected a checked campaign model")
	}
	if opts.Property != "" {
		property, err := resolveProperty(p, opts.Property)
		if err != nil {
			return plan, err
		}
		plan.propertyPlan, plan.checks = property, []string{property.name}
	} else if err := plan.readChecks(p, opts.Campaign); err != nil {
		return plan, err
	}
	switch opts.Guide {
	case "":
	case "coverage":
		plan.coverage = true
	default:
		if err := plan.readGoals(p, opts.Guide); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func campaignName(name string) bool { return token.IsIdentifier(name) && name != "_" }

// A header never crosses a file boundary. Checks are attached in declaration
// order; a predicate may also be a property or belong to another campaign.
func (plan *campaignPlan) readChecks(p *types.Program, name string) error {
	seen := make(map[string]bool)
	for _, file := range p.Modules[len(p.Modules)-1].Files {
		var current string
		var checks map[string]bool
		for _, comment := range file.Comments {
			fields := strings.Fields(strings.TrimPrefix(comment.Text, "//"))
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case "go4t:campaign":
				if comment.Trailing || len(fields) != 2 && (len(fields) != 4 || fields[2] != "requires" || !campaignName(fields[3])) || !campaignName(fields[1]) {
					return fmt.Errorf("%s:%s: expected standalone //go4t:campaign NAME [requires PREDICATE]", file.Name, comment.Pos)
				}
				current = fields[1]
				if seen[current] {
					return fmt.Errorf("duplicate //go4t:campaign %s", current)
				}
				seen[current] = true
				checks = make(map[string]bool)
				if current == name && len(fields) == 4 {
					plan.guard = fields[3]
				}
			case "go4t:check":
				if comment.Trailing || len(fields) != 2 || !campaignName(fields[1]) || current == "" {
					return fmt.Errorf("%s:%s: expected standalone //go4t:check PREDICATE after //go4t:campaign", file.Name, comment.Pos)
				}
				if checks[fields[1]] {
					return fmt.Errorf("duplicate //go4t:check %s in campaign %s", fields[1], current)
				}
				checks[fields[1]] = true
				if current == name {
					plan.checks = append(plan.checks, fields[1])
				}
			}
		}
	}
	if !seen[name] {
		return fmt.Errorf("missing //go4t:campaign %s in the model package", name)
	}
	if len(plan.checks) == 0 {
		return errors.New("campaign requires at least one //go4t:check")
	}
	if plan.guard != "" && propertyFunction(p, plan.guard, types.Bool) == nil {
		return fmt.Errorf("expected public monomorphic Bool precondition %q", plan.guard)
	}
	for i, check := range plan.checks {
		fn := propertyFunction(p, check, types.Bool)
		if fn == nil {
			return fmt.Errorf("expected public monomorphic Bool predicate %q", check)
		}
		if i == 0 {
			plan.name, plan.predicate = check, fn
		}
	}
	return nil
}

func (plan *campaignPlan) readGoals(p *types.Program, name string) error {
	goals, err := guideGoals(p.Modules[len(p.Modules)-1], name)
	if err != nil {
		return err
	}
	plan.goals = goals
	for _, goal := range plan.goals {
		var result types.Type = types.Int
		if goal.Kind == "target" {
			result = types.Bool
		}
		if propertyFunction(p, goal.Name, result) == nil {
			return fmt.Errorf("%s: expected public monomorphic %s metric %q", goal.Kind, types.TypeString(result), goal.Name)
		}
	}
	return nil
}
