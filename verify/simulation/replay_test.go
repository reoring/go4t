package simulation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

func TestSimulationCheckReplay(t *testing.T) {
	p := simulation.Policy{TimeMode: simulation.Idle, MaxSteps: 1, MaxPending: 1, MaxTime: 10}
	reads := 0
	trial := func(id string, at int64, value int) func(*decision.Tape) ([]simulation.Tick, int, error) {
		return func(tape *decision.Tape) ([]simulation.Tick, int, error) {
			var observed int
			a := simulation.Action{ID: id, At: at, Do: func(int64) ([]simulation.Action, error) {
				reads++
				observed = value
				return nil, nil
			}}
			ticks, err := simulation.Run(context.Background(), []simulation.Action{a}, tape, p)
			return ticks, observed, err
		}
	}
	fresh := decision.Generate(10, nil)
	ticks, first, err := trial("read", 1, 7)(fresh)
	if err != nil || fresh.Finish() != nil || first != 7 || reads != 1 {
		t.Fatalf("initial read: %v, %d, %v", ticks, first, err)
	}
	w := decision.Witness{Subject: "reader", Protocol: "idle", Choices: fresh.Entries()}
	equal := func(a, b int) bool { return a == b }
	for _, tc := range []struct {
		name, subject, protocol, id string
		at                          int64
		value, calls                int
		want                        error
	}{
		{"same", "reader", "idle", "read", 1, 7, 1, nil},
		{"measurement", "reader", "idle", "read", 1, 8, 1, simulation.ErrNondeterministic},
		{"timing", "reader", "idle", "read", 2, 7, 1, simulation.ErrNondeterministic},
		{"replacement", "reader", "idle", "other", 1, 7, 0, decision.ErrDrift},
		{"new-build", "reader-v2", "idle", "read", 1, 7, 0, decision.ErrDrift},
		{"new-clock", "reader", "explicit", "read", 1, 7, 0, decision.ErrDrift},
		{"time-limit", "reader", "idle", "read", 11, 7, 0, simulation.ErrLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := reads
			err := simulation.CheckReplay(w, tc.subject, tc.protocol, ticks, first, trial(tc.id, tc.at, tc.value), equal)
			if !errors.Is(err, tc.want) || reads-before != tc.calls {
				t.Fatalf("reads=%d, err=%v, want %d and %v", reads-before, err, tc.calls, tc.want)
			}
		})
	}
	// A changed trial that consumes nothing must not pass by returning the
	// same observation, or be classified as just a timing difference.
	none := func(*decision.Tape) ([]simulation.Tick, int, error) { return nil, first, nil }
	if err := simulation.CheckReplay(w, "reader", "idle", ticks, first, none, equal); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("unused decisions: %v", err)
	}
	canceled := func(tape *decision.Tape) ([]simulation.Tick, int, error) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		trace, err := simulation.Run(ctx, nil, tape, p)
		return trace, 0, err
	}
	if err := simulation.CheckReplay(w, "reader", "idle", ticks, first, canceled, equal); !errors.Is(err, context.Canceled) {
		t.Fatalf("masked cancellation: %v", err)
	}
}
