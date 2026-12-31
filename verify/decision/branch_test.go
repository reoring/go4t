package decision_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/simulation"
)

const races = 4

type raceResult [races]string

// A winning deadline adds a retry between two ties. Neither the ready set
// after a split nor the offset of the next tie can be copied from the parent.
func runRaces(tape *decision.Tape) ([]simulation.Tick, raceResult, error) {
	var result raceResult
	var actions []simulation.Action
	for i := range races {
		id := strconv.Itoa(i)
		for _, event := range []string{"deadline", "reply"} {
			actions = append(actions, simulation.Action{ID: event + id, At: int64(2*i + 1), Do: func(now int64) ([]simulation.Action, error) {
				if result[i] != "" {
					return nil, nil
				}
				result[i] = event
				if event == "reply" {
					return nil, nil
				}
				return []simulation.Action{{ID: "retry" + id, At: now + 1, Do: func(int64) ([]simulation.Action, error) {
					result[i] = "retried"
					return nil, nil
				}}}, nil
			}})
		}
	}
	p := simulation.Policy{TimeMode: simulation.Idle, MaxTime: 2 * races, MaxPending: 2 * races, MaxSteps: 3 * races}
	ticks, err := simulation.Run(context.Background(), actions, tape, p)
	return ticks, result, err
}

type raceTrial struct {
	choices []decision.Choice
	ticks   []simulation.Tick
	result  raceResult
}

func (r raceTrial) replay(choices []decision.Choice) error {
	w := decision.Witness{Subject: "timer", Protocol: "tied/v1", Choices: choices}
	return simulation.CheckReplay(w, w.Subject, w.Protocol, r.ticks, r.result, runRaces, func(a, b raceResult) bool { return a == b })
}

func TestBranchTiedRaces(t *testing.T) {
	tape := decision.Generate(0, nil)
	ticks, result, err := runRaces(tape)
	if end := tape.Finish(); err != nil || end != nil {
		t.Fatal(err, end)
	}
	parents := []raceTrial{{tape.Entries(), ticks, result}}
	for depth := range races {
		// Keep each existing outcome and split its next observed tie.
		for _, parent := range parents {
			at, ties := -1, 0
			for i, d := range parent.choices {
				if len(d.Options) == 2 {
					if ties == depth {
						at = i
						break
					}
					ties++
				}
			}
			if at < 0 {
				t.Fatalf("missing tie %d in %v", depth, parent.choices)
			}
			alt := 1 - int(parent.choices[at].Value)
			var child raceTrial
			calls := 0
			choices, err := decision.Branch(uint64(len(parents)), parent.choices, at, alt, func(tape *decision.Tape) error {
				ticks, result, err := runRaces(tape)
				if err != nil {
					return err
				}
				calls++
				if calls == 1 {
					child.ticks, child.result = ticks, result
				} else if !slices.Equal(child.ticks, ticks) || child.result != result {
					return simulation.ErrNondeterministic
				}
				return nil
			})
			if err != nil || calls != 2 {
				t.Fatalf("branch at %d ran %d times: %v", at, calls, err)
			}
			child.choices = choices
			if !reflect.DeepEqual(choices[:at], parent.choices[:at]) || choices[at].Value != uint64(alt) || slices.Equal(choices[at+1].Options, parent.choices[at+1].Options) {
				t.Fatalf("changed prefix or stale suffix: %v -> %v", parent.choices, choices)
			}
			if depth == races-1 && len(choices) == len(parent.choices) {
				t.Fatal("last tie did not change the number of retries")
			}
			parents = append(parents, child)
		}
	}
	seen := make(map[raceResult]bool)
	for _, trial := range parents {
		if err := trial.replay(trial.choices); err != nil {
			t.Fatalf("could not independently replay %v: %v", trial.result, err)
		}
		seen[trial.result] = true
	}
	if len(seen) != 1<<races {
		t.Fatalf("missing race outcomes: %v", seen)
	}
	original, branch := parents[0], parents[1]
	if err := original.replay(branch.choices); !errors.Is(err, simulation.ErrNondeterministic) {
		t.Fatalf("new trial passed as the original result: %v", err)
	}
	stale := slices.Clone(original.choices)
	stale[0].Value = branch.choices[0].Value
	if err := original.replay(stale); !errors.Is(err, decision.ErrDrift) {
		t.Fatalf("patched value with stale suffix: %v", err)
	}
}

func TestBranchRejectsDrift(t *testing.T) {
	prefix := []decision.Choice{
		{Site: "start", Kind: "choice", Options: []string{"a", "b"}, Value: 1},
		{Site: "ready", Kind: "choice", Options: []string{"x", "y"}},
	}
	run := func(tape *decision.Tape) error {
		for _, d := range prefix {
			if _, err := tape.Choose(d.Site, d.Options); err != nil {
				return err
			}
		}
		return nil
	}
	reject := func(p []decision.Choice, at, alt int, f func(*decision.Tape) error) {
		t.Helper()
		if choices, err := decision.Branch(0, p, at, alt, f); !errors.Is(err, decision.ErrDrift) || choices != nil {
			t.Fatalf("branch %v at %d to %d: choices=%v err=%v", p, at, alt, choices, err)
		}
	}
	for _, pair := range [][2]int{{-1, 1}, {2, 1}, {1, -1}, {1, 2}, {1, 0}} {
		reject(prefix, pair[0], pair[1], run)
	}
	for i := range prefix {
		for _, change := range []func(*decision.Choice){
			func(d *decision.Choice) { d.Site = "other" },
			func(d *decision.Choice) { d.Value = 2 },
			func(d *decision.Choice) { d.Options[1] = d.Options[0] },
			func(d *decision.Choice) { slices.Reverse(d.Options) },
		} {
			p := decision.Strict(prefix).Entries()
			change(&p[i])
			reject(p, 1, 1, run)
		}
	}
	reject(prefix, 1, 1, func(tape *decision.Tape) error {
		_, err := tape.Choose(prefix[0].Site, prefix[0].Options)
		return err
	})
	reject(prefix, 1, 1, func(tape *decision.Tape) error {
		if _, err := tape.Bits("extra", 1); err != nil {
			return err
		}
		return run(tape)
	})
	for _, extraOn := range []int{1, 2} {
		calls := 0
		reject(prefix, 1, 1, func(tape *decision.Tape) error {
			calls++
			if err := run(tape); err != nil {
				return err
			}
			if calls == extraOn {
				_, _ = tape.Choose("extra", []string{"tail"}) // Finish must catch ignored errors too.
			}
			return nil
		})
	}
}
