package verification

import (
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/verify/reach"
)

type reachSite struct {
	name, when, check, event string
	kind                     reach.Kind
}

type reachPlan struct {
	name      string
	model     progressPlan
	sites     []reachSite
	invariant string
	axes      []observationField
	size      int
}

func resolveReach(req ReachRequest, invariant string) (reachPlan, error) {
	p := reachPlan{invariant: invariant}
	if len(req.Modules) == 0 || req.Program == nil || len(req.Program.Modules) == 0 {
		return p, errors.New("expected a checked reach model")
	}
	entry := req.Modules[len(req.Modules)-1]
	if entry.Path != req.Program.Modules[len(req.Program.Modules)-1].Path {
		return p, errors.New("reach directives and checked model must have the same entry module")
	}
	// The shared reader validates directive placement and owns the transition
	// selectors. A co-located response property does not gate any state.
	var shared progressPlan
	if err := readModelPlans(entry, "reach", "", &shared, &conformancePlan{}, &abstractionPlan{}); err != nil {
		return p, err
	}
	p.model = progressPlan{Allowed: shared.Allowed, Enabled: shared.Enabled, Taken: shared.Taken}
	if err := p.readSites(entry, req.Name); err != nil {
		return p, err
	}
	roles := []modelRole{{p.model.Enabled, 2, "Bool", nil}, {p.model.Taken, 3, "Bool", nil}}
	if invariant != "" {
		roles = append(roles, modelRole{invariant, 1, "Bool", nil})
	}
	for _, site := range p.sites {
		for _, name := range []string{site.when, site.check} {
			if name != "" {
				roles = append(roles, modelRole{name, 1, "Bool", nil})
			}
		}
	}
	events, err := bindFiniteModel(req.Program, entry.Path, p.model.Allowed, roles...)
	if err != nil {
		return p, fmt.Errorf("reach %s: %w", p.name, err)
	}
	for _, site := range p.sites {
		if site.kind == reach.Occurs && !slices.Contains(events, site.event) {
			return p, fmt.Errorf("unknown event %q in //go4t:occurs", site.event)
		}
	}
	p.model.Events = events
	if invariant != "" {
		p.axes, p.size, err = reachDomain(req.Program, entry.Path)
	}
	return p, err
}

// The entire declaration is the public label. The same predicate can be a
// required target and an antecedent without one site replacing the other.
func (p *reachPlan) readSites(entry *ast.Module, requested string) error {
	seen := make(map[string]bool)
	for _, file := range entry.Files {
		for _, comment := range file.Comments {
			text := strings.TrimSpace(strings.TrimPrefix(comment.Text, "//"))
			line, ok := strings.CutPrefix(text, "go4t:")
			if !ok {
				continue
			}
			args := strings.Fields(line) // common reader checked at least two fields
			if args[0] == "reach" {
				if p.name != "" {
					return fmt.Errorf("%s:%s: duplicate //go4t:reach", file.Name, comment.Pos)
				}
				if len(args) != 2 || !token.IsIdentifier(args[1]) || args[1] == "_" {
					return fmt.Errorf("%s:%s: invalid reach directive //go4t:%s", file.Name, comment.Pos, line)
				}
				p.name = args[1]
				continue
			}
			site := reachSite{kind: reach.Kind(args[0])}
			switch site.kind {
			case reach.Reachable, reach.Unreachable:
				site.when = args[1]
			case reach.Always, reach.AlwaysOrUnreachable, reach.Sometimes:
				if len(args) != 3 {
					return fmt.Errorf("%s:%s: expected //go4t:%s WHEN CHECK", file.Name, comment.Pos, site.kind)
				}
				site.when, site.check = args[1], args[2]
			case reach.Occurs:
				site.event = args[1]
			default:
				continue
			}
			if site.check == "" && len(args) != 2 {
				return fmt.Errorf("%s:%s: invalid reach directive //go4t:%s", file.Name, comment.Pos, line)
			}
			site.name = strings.Join(args, " ")
			if seen[site.name] {
				return fmt.Errorf("%s:%s: duplicate reach site %q", file.Name, comment.Pos, site.name)
			}
			seen[site.name] = true
			p.sites = append(p.sites, site)
		}
	}
	if p.name == "" {
		return errors.New("missing //go4t:reach in reach plan")
	}
	if p.name != requested {
		return fmt.Errorf("requested reach %q, found %q", requested, p.name)
	}
	if len(p.sites) == 0 {
		return errors.New("reach plan requires at least one site")
	}
	return nil
}
