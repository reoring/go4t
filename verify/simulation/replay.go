package simulation

import (
	"errors"
	"slices"

	"github.com/reoring/go4t/verify/decision"
)

// ErrNondeterministic means the same decisions on the same subject and
// protocol produced different timing or observations, not decision drift.
var ErrNondeterministic = errors.New("NONDETERMINISTIC_EXECUTION")

// CheckReplay runs trial once on a strict tape. The trial must create fresh
// actors, run the schedule and measure its own observations. Only decisions
// are replay inputs. A changed identity, ready set or unused decision is
// decision.ErrDrift. Use Witness.Retest instead for a different build.
func CheckReplay[T any](w decision.Witness, subject, protocol string, ticks []Tick, observed T,
	trial func(*decision.Tape) ([]Tick, T, error), equal func(T, T) bool) error {
	tape, err := w.Replay(subject, protocol)
	if err != nil {
		return err
	}
	if trial == nil || equal == nil {
		return errors.New("simulation: replay requires a trial and observation equality")
	}
	again, got, err := trial(tape)
	finish := tape.Finish()
	if err != nil {
		return err
	}
	if finish != nil {
		return finish
	}
	if !slices.Equal(again, ticks) || !equal(observed, got) {
		return ErrNondeterministic
	}
	return nil
}
