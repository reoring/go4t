package simulation_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

func TestSimulateGuideRegeneratesSuffix(t *testing.T) {
	ctx := context.Background()
	o := simulation.GuideOptions{Subject: "timer", Protocol: "idle", Trials: 2, CorpusLimit: 1}
	p := simulation.Policy{TimeMode: simulation.Idle, MaxSteps: 3, MaxPending: 2, MaxTime: 2}
	ids := []string{"a", "b"}
	pick, err := decision.Generate(o.Seed, nil).Choose("ready", ids)
	if err != nil {
		t.Fatal(err)
	}
	// The opposite winner enqueues a retry, changing both the ready set
	// immediately after the split and the length of the strict tape.
	deadline := ids[1-pick]
	var parent []decision.Choice
	calls := 0
	trial := func(tape *decision.Tape, record func(int)) (simulation.GuideTrial[[]int], error) {
		calls++
		var r simulation.GuideTrial[[]int]
		observe := func(state int) {
			record(state)
			r.Observed = append(r.Observed, state)
		}
		observe(0)
		var actions []simulation.Action
		for _, id := range ids {
			actions = append(actions, simulation.Action{ID: id, At: 1, Do: func(now int64) ([]simulation.Action, error) {
				if len(r.Observed) == 1 && id == deadline {
					observe(1)
					return []simulation.Action{{ID: "retry", At: now + 1, Do: func(int64) ([]simulation.Action, error) {
						observe(0)
						return nil, nil
					}}}, nil
				}
				observe(0)
				return nil, nil
			}})
		}
		var err error
		r.Ticks, err = simulation.Run(ctx, actions, tape, p)
		if calls == 1 {
			parent = tape.Entries()
		}
		return r, err
	}
	goals := []simulation.Goal[int]{{Name: "retryDue", Target: func(s int) bool { return s == 1 }}}
	r, err := simulation.Guide(ctx, o, goals, trial, slices.Equal[[]int])
	if err != nil || calls != 4 || r.Stats.Fresh != 1 || r.Stats.Branched != 1 || r.Stats.Confirmed != 2 ||
		r.Stats.Hits["retryDue"] != 1 || r.Stats.SelectedTrial != 2 || !slices.Equal(r.Selected.Observed, []int{0, 1, 0, 0}) {
		t.Fatalf("calls=%d result=%+v err=%v", calls, r, err)
	}
	choices := r.Witness.Choices
	if len(parent) != 2 || len(choices) != 3 || choices[0].Value == parent[0].Value || slices.Equal(choices[1].Options, parent[1].Options) || !slices.Equal(choices[2].Options, []string{"retry"}) {
		t.Fatalf("wrong branch: %v -> %v", parent, choices)
	}
	if _, err := r.Witness.Replay(o.Subject, "explicit"); !errors.Is(err, decision.ErrDrift) {
		t.Fatal("accepted a different clock protocol", err)
	}
	replay, err := r.Witness.Replay(o.Subject, o.Protocol)
	if err != nil {
		t.Fatal(err)
	}
	var measured []int
	got, err := trial(replay, func(s int) { measured = append(measured, s) })
	if err != nil || replay.Finish() != nil || !slices.Equal(got.Ticks, r.Selected.Ticks) || !slices.Equal(measured, r.Selected.Observed) {
		t.Fatalf("selected schedule not reproducible: %+v %v", got, err)
	}
	parent[0].Value = choices[0].Value
	if _, err := trial(decision.Strict(parent), func(int) {}); !errors.Is(err, decision.ErrDrift) {
		t.Fatal("accepted a patched winner with the stale suffix", err)
	}
}

func TestSimulateGuideRequiresIndependentConfirmation(t *testing.T) {
	ctx := context.Background()
	o := simulation.GuideOptions{Subject: "workers", Protocol: "one tie", Trials: 2, CorpusLimit: 2}
	goals := []simulation.Goal[int]{{Name: "changed", Target: func(v int) bool { return v == 1 }}}
	for _, tc := range []struct {
		name string
		call int
		want error
	}{
		{"ready set", 2, decision.ErrDrift},
		{"timing", 4, simulation.ErrNondeterministic},
		{"result", 4, simulation.ErrNondeterministic},
		{"violation", 4, simulation.ErrNondeterministic},
		{"feedback", 4, simulation.ErrNondeterministic},
		{"cutoff", 3, simulation.ErrLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			trial := func(tape *decision.Tape, record func(int)) (simulation.GuideTrial[int], error) {
				calls++
				alter := calls == tc.call
				var r simulation.GuideTrial[int]
				p := simulation.Policy{TimeMode: simulation.Idle, MaxSteps: 2, MaxPending: 2, MaxTime: 1}
				ids := []string{"a", "b"}
				var at int64
				if alter {
					switch tc.name {
					case "ready set":
						ids[1] = "replacement"
					case "timing":
						at = 1
					case "cutoff":
						p.MaxSteps = 1
					case "violation":
						r.Failed = true
					case "result":
						r.Observed++
					}
				}
				record(0)
				var actions []simulation.Action
				for _, id := range ids {
					actions = append(actions, simulation.Action{ID: id, At: at, Do: func(int64) ([]simulation.Action, error) {
						if alter && (tc.name == "feedback" || tc.name == "cutoff") {
							record(1)
						} else {
							record(0)
						}
						return nil, nil
					}})
				}
				var err error
				r.Ticks, err = simulation.Run(ctx, actions, tape, p)
				return r, err
			}
			r, err := simulation.Guide(ctx, o, goals, trial, func(a, b int) bool { return a == b })
			if !errors.Is(err, tc.want) || calls != tc.call || r.Stats.Confirmed != (tc.call-1)/2 || r.Stats.Hits["changed"] != 0 || r.Selected.Failed {
				t.Fatalf("calls=%d result=%+v err=%v", calls, r, err)
			}
		})
	}
}

func TestSimulateGuideRecordsAndFreshDraws(t *testing.T) {
	ctx := context.Background()
	o := simulation.GuideOptions{Subject: "two actions", Protocol: "idle", Trials: 9, CorpusLimit: 1}
	goals := []simulation.Goal[int64]{
		{Name: "visited", Target: func(int64) bool { return true }},
		{Name: "peak", Maximize: func(v int64) int64 { return v }},
		{Name: "peak", Minimize: func(v int64) int64 { return v }},
	}
	trial := func(tape *decision.Tape, record func(int64)) (simulation.GuideTrial[int64], error) {
		var r simulation.GuideTrial[int64]
		record(math.MinInt64)
		var actions []simulation.Action
		for _, id := range []string{"a", "b"} {
			actions = append(actions, simulation.Action{ID: id, Do: func(int64) ([]simulation.Action, error) {
				r.Observed = math.MinInt64 + 1
				record(r.Observed)
				return nil, nil
			}})
		}
		var err error
		r.Ticks, err = simulation.Run(ctx, actions, tape, simulation.Policy{TimeMode: simulation.Idle, MaxPending: 2, MaxSteps: 2})
		return r, err
	}
	r, err := simulation.Guide(ctx, o, goals, trial, func(a, b int64) bool { return a == b })
	if err != nil || r.Stats.Confirmed != 9 || r.Stats.Hits["visited"] != 9 || r.Stats.Branched != 6 || r.Stats.Fresh != 3 ||
		r.Stats.Min["peak"] != math.MinInt64 || r.Stats.Max["peak"] != math.MinInt64+1 {
		t.Fatalf("%+v: %v", r, err)
	}
}
