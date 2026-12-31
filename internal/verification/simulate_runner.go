package verification

// This file is also compiled in the private model module. Only the checked
// model supplies Go identifiers; the driver receives data, never expressions.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
	"github.com/reoring/go4t/verify/simulation"
)

type scheduledAction struct {
	ID    string
	At    int64
	Event string
	Index int
	Fault bool
}

type simulationInput struct {
	Seed    uint64
	Policy  simulation.Policy
	Actions []scheduledAction
	Replay  *decision.Witness   `json:",omitempty"`
	Guide   *simulationGuidance `json:",omitempty"`
}

type simulationGuidance struct {
	Options simulation.GuideOptions
	Names   []string
}

// The initial observation has no action. At is the actual entry time, not
// necessarily the declared release time. Do not publish raw model state.
type SimulationObservation struct {
	At    int64  `json:"at"`
	ID    string `json:"id,omitempty"`
	Event string `json:"event,omitempty"`
	Fault bool   `json:"fault,omitempty"`
	State string `json:"state_sha256"`
	Safe  bool   `json:"safe"`
}

type SimulationResult struct {
	Verdict      verify.Verdict          `json:"verdict"`
	Reason       string                  `json:"reason,omitempty"`
	Observations []SimulationObservation `json:"observations"`
}

type simulationResponse struct {
	SimulationResult
	Choices          []decision.Choice     `json:"choices,omitempty"`
	Drift            string                `json:"drift,omitempty"`
	Nondeterministic bool                  `json:"nondeterministic,omitempty"`
	Stats            simulation.GuideStats `json:"stats"`
	Feedback         guidance.Feedback     `json:"feedback"`
}

// RunSimulation is the entry point of the private binary. The invoking
// process owns cancellation and the execution deadline, including model code.
func RunSimulation[S, E any](state S, events []E, step func(S, E) S, safe func(S) bool) {
	RunGuidedSimulation(func() S { return state }, events, step, safe)
}

// RunGuidedSimulation binds checked model functions once. The plan's names
// arrive as data; every execution initializes independent model state.
func RunGuidedSimulation[S, E any](initial func() S, events []E, step func(S, E) S, safe func(S) bool, goals ...simulation.Goal[S]) {
	var input simulationInput
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		panic(err)
	}
	trial := func(tape *decision.Tape, record func(S)) (simulation.GuideTrial[SimulationResult], error) {
		return runSchedule(input, tape, initial(), events, step, safe, record)
	}
	var out simulationResponse
	var err error
	if g := input.Guide; g != nil {
		for i := range goals {
			goals[i].Name = g.Names[i]
		}
		equal := func(a, b SimulationResult) bool {
			return a.Verdict == b.Verdict && a.Reason == b.Reason && slices.Equal(a.Observations, b.Observations)
		}
		result, runErr := simulation.Guide(context.Background(), g.Options, goals, trial, equal)
		err = runErr
		out.Stats = result.Stats
		if err == nil {
			out.Feedback = result.Feedback
			out.SimulationResult, out.Choices = result.Selected.Observed, result.Witness.Choices
		}
	} else {
		var tape *decision.Tape
		if input.Replay != nil {
			tape = decision.Strict(input.Replay.Choices)
		} else {
			tape = decision.Generate(input.Seed, nil)
		}
		result, runErr := trial(tape, nil)
		out.SimulationResult, err = result.Observed, runErr
		// Even an unsafe initial state consumes a complete (empty) tape.
		if drift := tape.Finish(); drift != nil {
			err = drift
		}
		if input.Replay == nil {
			out.Choices = tape.Entries()
		}
	}
	switch {
	case errors.Is(err, decision.ErrDrift):
		out.Drift = err.Error()
	case errors.Is(err, simulation.ErrNondeterministic):
		out.Nondeterministic = true
	case errors.Is(err, simulation.ErrLimit):
		out.Verdict, out.Reason = verify.Bounded, err.Error()
	case err != nil:
		panic(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}

func runSchedule[S, E any](input simulationInput, tape *decision.Tape, state S, events []E, step func(S, E) S, safe func(S) bool, record func(S)) (simulation.GuideTrial[SimulationResult], error) {
	var trial simulation.GuideTrial[SimulationResult]
	out := &trial.Observed
	unsafe := errors.New("invariant violated")
	observe := func(now int64, a scheduledAction) error {
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		h := sha256.Sum256(data)
		ok := safe(state)
		if record != nil {
			record(state)
		}
		out.Observations = append(out.Observations, SimulationObservation{
			At: now, ID: a.ID, Event: a.Event, Fault: a.Fault, State: hex.EncodeToString(h[:]), Safe: ok,
		})
		if !ok {
			return unsafe
		}
		return nil
	}
	err := observe(0, scheduledAction{})
	if err == nil {
		actions := make([]simulation.Action, len(input.Actions))
		for i, a := range input.Actions {
			actions[i] = simulation.Action{ID: a.ID, At: a.At, Fault: a.Fault, Do: func(now int64) ([]simulation.Action, error) {
				state = step(state, events[a.Index])
				return nil, observe(now, a)
			}}
		}
		trial.Ticks, err = simulation.Run(context.Background(), actions, tape, input.Policy)
	}
	switch err {
	case nil:
		out.Verdict = verify.Tested
	case unsafe:
		out.Verdict, out.Reason = verify.Counterexample, err.Error()
		trial.Failed, err = true, nil
	}
	return trial, err
}
