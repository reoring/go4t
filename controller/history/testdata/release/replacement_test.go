package release_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.org/consumer/model"
	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
	"github.com/reoring/go4t/verify/temporal"
)

// One independent permission bit per v5 phase. Names are the input domain,
// not examples of desired outputs. No Lock catalogue entry participates.
var phases = [...]model.CoreState{model.CoreStateWaiting, model.CoreStateApproved, model.CoreStateLive}

const allPermissions = 1<<len(phases) - 1

// Keep slices of rejected table IDs as JSON arrays, not encoded bytes.
type permissions uint

func (p permissions) allows(s model.CoreState) bool {
	return p&(1<<slices.Index(phases[:], s)) != 0
}

// The grammar {true, false, phase == k, phase != k} covers every Boolean
// function on three constructors. Prefer constants, then one comparison.
func (p permissions) expression() string {
	switch p {
	case 0:
		return "false"
	case allPermissions:
		return "true"
	}
	for i, phase := range phases {
		bit := permissions(1 << i)
		if p == bit {
			return "s == core." + phase.String()
		}
		if p == allPermissions^bit {
			return "s != core." + phase.String()
		}
	}
	panic("not a three-phase permission table")
}

type refinement struct {
	Table    permissions   `json:"table"`
	Report   reach.Report  `json:"graph"`
	Witness  string        `json:"failed_site,omitempty"`
	Rejected []permissions `json:"rejected,omitempty"`
}

// Replay against every remaining function. No assumption that changing one
// particular bit fixes a trace, or that safety is monotone under edits.
func synthesizeReplacement(ctx context.Context, limits verify.Limits) ([]refinement, error) {
	contract := model.Contract{Reserve: true, Guard: model.GuardSameGrant}
	return synthesizePermissions(ctx, limits, allPermissions, func(p permissions) transition {
		return func(s model.State, e model.Event) model.State {
			return model.ApplyEvent(s, e, contract, p.allows(s.Phase))
		}
	}, nil)
}

type transition func(model.State, model.Event) model.State

// Some properties (such as whether a withdrawal is possible) depend on
// the candidate transition as well as the observed state. Rebind on replay.
func synthesizePermissions(ctx context.Context, limits verify.Limits, maximum int, step func(permissions) transition, bind func(transition) func(model.State) bool) ([]refinement, error) {
	events, names, sites, plan, err := releasePlan()
	if err != nil {
		return nil, err
	}
	const withdrawal = "unreachable stranded"
	slot := slices.IndexFunc(sites, func(site reach.Site[model.State]) bool { return site.Name == withdrawal })
	var remaining []permissions
	for i := 0; i <= maximum; i++ {
		remaining = append(remaining, permissions(i))
	}
	var rounds []refinement
	for len(remaining) > 0 {
		// If the union survives its own full check, it contains every
		// possible solution. Never resolve incomparable maxima by order.
		var p permissions
		for _, v := range remaining {
			p |= v
		}
		if !slices.Contains(remaining, p) {
			return nil, fmt.Errorf("inconclusive: remaining candidates have no single greatest element: %v", remaining)
		}
		advance := step(p)
		if bind != nil {
			sites[slot].When = bind(advance)
			plan, err = reach.NewPlan("Release", sites...)
			if err != nil {
				return nil, err
			}
		}
		graph := temporal.Model[model.State]{Initial: model.Initial(), Names: names, Step: func(s model.State, i int) model.State { return advance(s, events[i]) }}
		r := reach.Search(ctx, plan, graph, limits)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.Traversal != verify.Exhaustive {
			return nil, fmt.Errorf("table %d: %s %s", p, r.Traversal, r.Reason)
		}
		round := refinement{Table: p, Report: r}
		if r.Success() {
			return append(rounds, round), nil
		}
		for _, site := range sites {
			result := r.Sites[site.Name]
			if site.Kind != reach.Unreachable || result.Status != reach.Violated {
				continue
			}
			round.Witness = site.Name
			kept := remaining[:0]
			for _, q := range remaining {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				next, violates := step(q), site.When
				if bind != nil && site.Name == withdrawal {
					violates = bind(next)
				}
				replay := explore.Replay(graph.Initial, events, next, func(s model.State) bool { return !violates(s) }, result.Witness.Events)
				switch replay.Verdict {
				case verify.Counterexample:
					round.Rejected = append(round.Rejected, q)
				case verify.Tested:
					kept = append(kept, q)
				default:
					return nil, fmt.Errorf("replay: %s %s", replay.Verdict, replay.Reason)
				}
			}
			remaining = kept
			break
		}
		// Absence of a required positive witness excludes only this table.
		if round.Witness == "" {
			round.Rejected = []permissions{p}
			remaining = slices.DeleteFunc(remaining, func(q permissions) bool { return q == p })
		}
		if !slices.Contains(round.Rejected, p) {
			return nil, fmt.Errorf("witness did not refute table %d", p)
		}
		rounds = append(rounds, round)
	}
	return nil, fmt.Errorf("no admissible permission table")
}

// The reference path compiles a concrete match for each table. The selected
// formula instead gets one equality proof per constructor, then the very
// same reach plan and v5 source as the reference path.
func replacementWorld(t *testing.T, name string, p permissions, formula bool) reach.Report {
	t.Helper()
	dir := "replacement/" + name
	must(t, os.CopyFS(dir, os.DirFS("system")))
	must(t, os.WriteFile(dir+"/contract.gt", []byte("package system\n\nfunc contract() Contract {\n  Contract(Mutable, true, SameGrant)\n}\n"), 0600))
	must(t, os.WriteFile(dir+"/policy.gt", []byte(replacementSource(p, formula)), 0600))
	return checkWorld(t, dir, "evidence/replacement/"+name)
}

func replacementSource(p permissions, formula bool) string {
	var src strings.Builder
	src.WriteString("package system\n\nimport \"core\"\n\nfunc allowReplacement(s core.State) Bool {\n")
	if formula {
		fmt.Fprintf(&src, "  %s\n", p.expression())
	} else {
		src.WriteString("  match s {\n")
		for i, phase := range phases {
			fmt.Fprintf(&src, "    core.%s => %t\n", phase, p&(1<<i) != 0)
		}
		src.WriteString("  }\n")
	}
	src.WriteString("}\n\nfunc advance(before State, e Event, c Contract) State {\n  applyEvent(before, e, c, allowReplacement(before.phase))\n}\n")
	if formula {
		for i, phase := range phases {
			fmt.Fprintf(&src, "\nlaw replacement%d() {\n  allowReplacement(core.%s) == %t\n} proof {\n  refl\n}\n", i, phase, p&(1<<i) != 0)
		}
	}
	return src.String()
}

func TestReplacementSynthesis(t *testing.T) {
	rounds, err := synthesizeReplacement(t.Context(), verify.Limits{States: 100000, Depth: -1})
	must(t, err)
	winner := rounds[len(rounds)-1].Table
	compiled := replacementWorld(t, "derived", winner, true)
	var valid []permissions
	for i := 0; i <= allPermissions; i++ {
		p := permissions(i)
		ref := replacementWorld(t, fmt.Sprintf("table%d", p), p, false)
		if ref.Success() {
			valid = append(valid, p)
			if p&^winner != 0 {
				t.Fatalf("valid table %d not contained in %d", p, winner)
			}
		}
		for _, r := range rounds {
			if r.Table == p && !reflect.DeepEqual(r.Report, ref) {
				t.Fatalf("table %d differs from CLI: %+v / %+v", p, r.Report, ref)
			}
			if slices.Contains(r.Rejected, p) && (ref.Success() || r.Witness != "" && ref.Sites[r.Witness].Status != reach.Violated) {
				t.Fatalf("incorrect exclusion: %d", p)
			}
		}
		if p == winner && (!ref.Success() || !reflect.DeepEqual(compiled, ref)) {
			t.Fatalf("formula differs from table %d", p)
		}
		t.Logf("table %03b: states=%d valid=%t", p, ref.States, ref.Success())
	}
	// Independent regression expectations, checked after synthesis and all
	// eight fixed models; none are constraints on the search.
	if !slices.Equal(valid, []permissions{0, 1}) || winner != 1 {
		t.Fatalf("valid=%v greatest=%d", valid, winner)
	}
	for _, r := range rounds {
		if r.Witness != "" {
			t.Logf("%s: %v eliminates %v", r.Table.expression(), r.Report.Sites[r.Witness].Witness.Events, r.Rejected)
		}
	}
	t.Logf("derived %s; states=%d edges=%d", winner.expression(), compiled.States, compiled.Edges)
	data, err := json.MarshalIndent(rounds, "", "  ")
	must(t, err)
	must(t, os.WriteFile("replacement/search.json", append(data, '\n'), 0600))
}
