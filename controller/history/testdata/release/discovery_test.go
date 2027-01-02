package release_test

import (
	"context"
	"fmt"
	"slices"

	"example.org/consumer/model"
	"github.com/reoring/go4t/explore"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
	"github.com/reoring/go4t/verify/temporal"
)

// The catalogue specifies what the environment can enforce, not which
// property it helps. Start at the unrestricted point in both searches.
type candidate model.Contract

func (c candidate) String() string {
	return fmt.Sprintf("Contract(%s, %t, %s)", c.Lock, c.Reserve, c.Guard)
}

func catalogue(extended bool) []candidate {
	locks := []model.Lock{model.LockMutable, model.LockImmutable}
	guards := []model.Guard{model.GuardBlind, model.GuardLiveOnly, model.GuardSameGrant}
	if extended {
		locks = append(locks, model.LockWhileApproved)
		guards = append(guards, model.GuardDenyAll)
	}
	var choices []candidate
	for _, lock := range locks {
		for _, reserve := range []bool{false, true} {
			for _, guard := range guards {
				choices = append(choices, candidate{Lock: lock, Reserve: reserve, Guard: guard})
			}
		}
	}
	return choices
}

// The enum declarations run from permissive to restrictive. Compare
// admission for the same facts, not graph sizes or counts of clauses.
// Do not use this order to infer that safety or reachability is monotone.
func (c candidate) weakerThan(d candidate) bool {
	return c != d && c.Lock <= d.Lock && (!c.Reserve || d.Reserve) && c.Guard <= d.Guard
}

func minima(valid []candidate) []string {
	var out []string
	for _, c := range valid {
		if !slices.ContainsFunc(valid, func(d candidate) bool { return d.weakerThan(c) }) {
			out = append(out, c.String())
		}
	}
	return out
}

type failure struct {
	Source   string   `json:"source"`
	Site     string   `json:"site"`
	Events   []string `json:"events"`
	violates func(model.State) bool
}

type trial struct {
	Contract   string        `json:"contract"`
	RejectedBy *failure      `json:"rejected_by,omitempty"`
	Closure    *reach.Report `json:"closure,omitempty"`
}

type discovery struct {
	Trials   []trial   `json:"trials"`
	Learned  []failure `json:"learned"`
	Replays  int       `json:"replays"`
	Closures int       `json:"closures"`
	Valid    []string  `json:"valid"`
	Minimal  []string  `json:"minimal"`
}

func releasePlan() ([]model.Event, []string, []reach.Site[model.State], *reach.Plan[model.State], error) {
	events := []model.Event{model.EventApprove, model.EventReplace, model.EventPublish, model.EventRevoke, model.EventObserve, model.EventSend, model.EventWithdraw, model.EventCommit, model.EventRemove, model.EventRestart}
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = e.String()
	}
	sites := []reach.Site[model.State]{
		{Name: "unreachable wrongArtifact", Kind: reach.Unreachable, When: model.WrongArtifact},
		{Name: "unreachable stranded", Kind: reach.Unreachable, When: model.Stranded},
		{Name: "unreachable staleCommit", Kind: reach.Unreachable, When: model.StaleCommit},
		{Name: "reachable published", Kind: reach.Reachable, When: model.Published},
		{Name: "reachable republished", Kind: reach.Reachable, When: model.Republished},
	}
	plan, err := reach.NewPlan("Release", sites...)
	return events, names, sites, plan, err
}

// The generated transition takes an explicit contract. A witness is only
// a reason to reject a different candidate if its own replay still fails.
// A missing positive witness rules out just the graph already closed.
func discover(ctx context.Context, choices []candidate, limits verify.Limits) (*discovery, error) {
	events, names, sites, plan, err := releasePlan()
	if err != nil {
		return nil, err
	}
	var result discovery
	var valid []candidate
	initial := model.Initial()
nextCandidate:
	for _, c := range choices {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		step := func(s model.State, e model.Event) model.State { return model.Advance(s, e, model.Contract(c)) }
		row := trial{Contract: c.String()}
		for _, f := range result.Learned {
			result.Replays++
			r := explore.Replay(initial, events, step, func(s model.State) bool { return !f.violates(s) }, f.Events)
			switch r.Verdict {
			case verify.Tested:
				continue
			case verify.Counterexample:
				row.RejectedBy = &failure{Source: f.Source, Site: f.Site, Events: r.Events}
				result.Trials = append(result.Trials, row)
				continue nextCandidate
			default:
				return nil, fmt.Errorf("%s replay: %s %s", c, r.Verdict, r.Reason)
			}
		}
		graph := temporal.Model[model.State]{Initial: initial, Names: names, Step: func(s model.State, i int) model.State { return step(s, events[i]) }}
		r := reach.Search(ctx, plan, graph, limits)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.Traversal != verify.Exhaustive {
			return nil, fmt.Errorf("%s: %s %s", c, r.Traversal, r.Reason)
		}
		result.Closures++
		row.Closure = &r
		result.Trials = append(result.Trials, row)
		if r.Success() {
			valid = append(valid, c)
			result.Valid = append(result.Valid, c.String())
			continue
		}
		for _, site := range sites {
			v := r.Sites[site.Name]
			if site.Kind == reach.Unreachable && v.Status == reach.Violated {
				result.Learned = append(result.Learned, failure{Source: c.String(), Site: site.Name, Events: v.Witness.Events, violates: site.When})
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result.Minimal = minima(valid)
	return &result, nil
}
