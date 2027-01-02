package machinesynth

import (
	"context"
	"fmt"
	"slices"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/reach"
	"github.com/reoring/go4t/verify/temporal"
)

type machineCheck struct {
	model   temporal.Model[int]
	goal    *reach.Plan[int]
	monitor reach.Monitor[int, bool]
}

// Bind once. The search changes the contents of table.Next only between checks.
func newMachineCheck(o *oracle, table implementation) (machineCheck, error) {
	goal, err := reach.NewPlan("Machine", reach.Site[int]{
		Name: "goal", Kind: reach.Reachable, When: func(s int) bool { return o.Goal[s] },
	})
	if err != nil {
		return machineCheck{}, err
	}
	states, width := len(o.States), len(o.Events)
	edge := func(prior bool, s, event, next int) int {
		if prior {
			s += states
		}
		return (s*width+event)*states + next
	}
	return machineCheck{
		model: temporal.Model[int]{
			Initial: table.Initial, Names: o.Events,
			Step: func(s, event int) int { return table.Next[s*width+event] },
		},
		goal: goal,
		monitor: reach.Monitor[int, bool]{
			Scope: "History", Initial: func() bool { return false },
			Valid: func(prior bool, s, event, next int) bool {
				return o.Safe[edge(prior, s, event, next)] && o.Retain[s*states+next]
			},
			Update: func(prior bool, s, event, next int) bool {
				return o.Receipt[edge(prior, s, event, next)]
			},
		},
	}, nil
}

// Only a closed graph can reject a table. A nil goal witness means the goal
// is unreachable; otherwise Search has replayed it, even for the empty path.
func (c *machineCheck) check(ctx context.Context) (*reach.Witness, reach.HistoryReport, error) {
	limits := verify.Limits{Depth: -1}
	r := reach.Search(ctx, c.goal, c.model, limits)
	if err := ctx.Err(); err != nil {
		return nil, reach.HistoryReport{}, err
	}
	if r.Traversal != verify.Exhaustive {
		return nil, reach.HistoryReport{}, fmt.Errorf("reach: %s %s", r.Traversal, r.Reason)
	}
	if !r.Success() {
		return nil, reach.HistoryReport{}, nil
	}
	h := reach.SearchHistory(ctx, c.model, c.monitor, limits)
	if err := ctx.Err(); err != nil {
		return nil, reach.HistoryReport{}, err
	}
	if h.Traversal != verify.Exhaustive || !h.Success() && h.Status != reach.Violated {
		return nil, reach.HistoryReport{}, fmt.Errorf("history: %s %s %s", h.Traversal, h.Status, h.Reason)
	}
	return r.Sites["goal"].Witness, h, nil
}

// Unlike the history monitor, directives also bind unreachable rows.
func (o *oracle) transitionMismatch(table []int) int {
	for row, next := range o.transitions {
		if next >= 0 && table[row] != next {
			return row
		}
	}
	return -1
}

func checkHistory(ctx context.Context, o *oracle, got implementation) (Coverage, error) {
	check, err := newMachineCheck(o, got)
	if err != nil {
		return Coverage{}, err
	}
	// Only the final replay collects evidence. Every state has an outgoing
	// edge; multiple events or witness replays must not duplicate a pair.
	var pairs []ProductState
	seen := make(map[ProductState]bool)
	valid := check.monitor.Valid
	check.monitor.Valid = func(prior bool, s, event, next int) bool {
		p := ProductState{State: o.States[s], Prior: prior}
		if !seen[p] {
			seen[p] = true
			pairs = append(pairs, p)
		}
		return valid(prior, s, event, next)
	}
	goal, history, err := check.check(ctx)
	if err != nil {
		return Coverage{}, err
	}
	if goal == nil {
		return Coverage{}, fmt.Errorf("goal is unreachable")
	}
	if !history.Success() {
		return Coverage{}, fmt.Errorf("history: %s on %v", history.Status, history.Witness.Events)
	}
	if row := o.transitionMismatch(got.Next); row >= 0 {
		width := len(o.Events)
		return Coverage{}, fmt.Errorf("step(%s, %s) violates //go4t:transition: got %s, want %s",
			o.States[row/width], o.Events[row%width], o.States[got.Next[row]], o.States[o.transitions[row]])
	}
	if uint64(len(pairs)) != history.States {
		return Coverage{}, fmt.Errorf("incomplete product coverage")
	}
	return Coverage{States: history.States, Edges: history.Edges, Goal: goal.Events, Pairs: pairs}, nil
}

// enumerate lends each solution to visit until it returns. IDs and reach
// counts refer to the original table space, before applying directives.
func enumerate(ctx context.Context, o *oracle, visit func(id int, table []int)) (Counts, error) {
	states, width := len(o.States), len(o.Events)
	total, err := tableCount(states, width)
	if err != nil {
		return Counts{}, err
	}
	candidate := implementation{Initial: o.Initial, Next: make([]int, states*width)}
	check, err := newMachineCheck(o, candidate)
	if err != nil {
		return Counts{}, err
	}
	var counts Counts
	for id := range total {
		if id != 0 {
			advanceTable(candidate.Next, states)
		}
		goal, history, err := check.check(ctx)
		if err != nil {
			return counts, err
		}
		counts.Tables++
		if goal == nil {
			continue
		}
		counts.ReachPass++
		if !history.Success() || o.transitionMismatch(candidate.Next) >= 0 {
			continue
		}
		counts.Solutions++
		visit(id, candidate.Next)
	}
	if err := ctx.Err(); err != nil {
		return counts, err
	}
	if counts.Solutions == 0 {
		return counts, fmt.Errorf("CONFLICT: no %d-state machine satisfies the requirements", states)
	}
	return counts, nil
}

func solve(ctx context.Context, o *oracle) (implementation, Counts, error) {
	var first []int
	row, alternative := -1, 0
	counts, err := enumerate(ctx, o, func(_ int, table []int) {
		if first == nil {
			first = slices.Clone(table)
		} else if row < 0 {
			for i, next := range table {
				if next != first[i] {
					row, alternative = i, next
					break
				}
			}
		}
	})
	if err != nil {
		return implementation{}, counts, err
	}
	if row >= 0 {
		width := len(o.Events)
		return implementation{}, counts, fmt.Errorf("UNDERSPECIFIED: (%s, %s) permits %s or %s",
			o.States[row/width], o.Events[row%width], o.States[first[row]], o.States[alternative])
	}
	return implementation{Initial: o.Initial, Next: first}, counts, nil
}

// One base-states digit per row, including rows unreachable from Initial.
func advanceTable(next []int, states int) {
	for i := range next {
		next[i]++
		if next[i] < states {
			return
		}
		next[i] = 0
	}
}
