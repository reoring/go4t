package simulation

import (
	"context"
	"errors"
	"slices"

	"github.com/reoring/go4t/verify/decision"
)

// Enumerate visits ready-set choices depth first. Reset must create fresh
// deterministic actors, not reuse state from the previous schedule. Visit may
// inspect the completed run and return an error to stop. Only the explicit
// action boundaries (including clock choices) are varied. This does not
// explore goroutine interleavings or arbitrary input values.
//
// A nil error means the choice tree was exhausted. ErrLimit reports either
// an unfinished schedule or an unfinished enumeration. The count includes
// completed schedules handed to visit, never a truncated execution.
func Enumerate(ctx context.Context, policy Policy, limit int, reset func() ([]Action, error), visit func([]Tick, []decision.Choice) error) (int, error) {
	if ctx == nil || reset == nil || visit == nil || limit < 1 {
		return 0, errors.New("simulation: expected context, reset, visit and positive schedule limit")
	}
	var prefix []decision.Choice
	for n := range limit {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		actions, err := reset()
		if err != nil {
			return n, err
		}
		pos := 0
		tape := decision.Generate(0, func(site string, opts []string) int {
			if pos == len(prefix) {
				return 0
			}
			d := prefix[pos]
			pos++
			if d.Site != site || !slices.Equal(d.Options, opts) {
				return -1
			}
			return int(d.Value)
		})
		ticks, err := Run(ctx, actions, tape, policy)
		if err != nil {
			return n, err
		}
		if pos != len(prefix) {
			return n, decision.ErrDrift
		}
		if err = tape.Finish(); err != nil {
			return n, err
		}
		// Increment the rightmost non-final alternative. Regenerate its
		// suffix because the new action can change future ready sets.
		prefix = tape.Entries()
		for len(prefix) > 0 {
			last := &prefix[len(prefix)-1]
			last.Value++
			if last.Value < uint64(len(last.Options)) {
				break
			}
			prefix = prefix[:len(prefix)-1]
		}
		if err := visit(ticks, tape.Entries()); err != nil {
			return n + 1, err
		}
		if err := ctx.Err(); err != nil {
			return n + 1, err
		}
		if len(prefix) == 0 {
			return n + 1, nil
		}
	}
	return limit, ErrLimit
}
